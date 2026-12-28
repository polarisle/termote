package itermapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"termote/internal/jxa"
)

const (
	callTimeout = 5 * time.Second
	maxMessage  = 16 * 1024 * 1024
)

// ErrSessionGone 表示 iTerm 侧会话已不存在，调用方应刷新会话列表。
var ErrSessionGone = errors.New("Session no longer exists. Refresh the session list.")

// Client 维持到 iTerm2 本地 API 的一条持久连接。
// 请求在线路上流水执行；屏幕更新通过订阅推送获得。
type Client struct {
	socketPath string
	appName    string
	// libraryVersion 出现在 x-iterm2-library-version 的第二段（"name version"）。
	libraryVersion string
	log            *slog.Logger

	mu     sync.Mutex // 保卫 conn 的建立与销毁
	conn   *websocket.Conn
	wmu    sync.Mutex // 串行化帧写入
	nextID atomic.Int64

	pending sync.Map // int64 → chan callResult

	subMu       sync.Mutex
	screenRefs  map[string]int              // sessionID → 订阅者计数
	listeners   map[string]map[int64]func() // sessionID → 回调
	listenerSeq atomic.Int64
}

type callResult struct {
	body    []byte
	errText string
}

// DefaultSocketPath 是 iTerm2 Python API 的 unix socket 路径。
func DefaultSocketPath() string {
	return filepath.Join(os.Getenv("HOME"), "Library/Application Support/iTerm2/private/socket")
}

func NewClient(appName string, log *slog.Logger) *Client {
	return &Client{
		socketPath:     DefaultSocketPath(),
		appName:        appName,
		libraryVersion: "0.1.0",
		log:            log,
		screenRefs:     map[string]int{},
		listeners:      map[string]map[int64]func(){},
	}
}

// ── 连接管理 ─────────────────────────────────────────────────────────────────

func (c *Client) connOrNil() *websocket.Conn {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.conn
}

// ensure 返回可用连接；没有则拨号（含 api-auth）并启动读取循环。
func (c *Client) ensure(ctx context.Context) (*websocket.Conn, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil {
		return c.conn, nil
	}
	if _, err := os.Stat(c.socketPath); err != nil {
		return nil, errors.New("Cannot reach iTerm's API. Enable it under iTerm Settings → General → Magic → Enable Python API.")
	}
	cookie, key, err := jxa.RequestCookie(ctx, c.appName)
	if err != nil {
		return nil, fmt.Errorf("iTerm API auth failed: %w", err)
	}
	// 直接 map 赋值避免 canonical 化，保持与 iTerm 一致的小写 header 名。
	// 约束（iTermWebSocketConnection.m）：
	//   - x-iterm2-library-version 必须是 "名字 版本" 两段格式，否则 400；
	//   - cookie 单次有效，必须来自同一次 requestCookie 且立即使用。
	header := http.Header{}
	header["origin"] = []string{"ws://localhost/"}
	header["x-iterm2-cookie"] = []string{cookie}
	header["x-iterm2-key"] = []string{key}
	header["x-iterm2-advisory-name"] = []string{c.appName}
	header["x-iterm2-library-version"] = []string{c.appName + " " + c.libraryVersion}
	dialer := websocket.Dialer{
		NetDialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", c.socketPath)
		},
		Subprotocols:      []string{"api.iterm2.com"},
		HandshakeTimeout:  5 * time.Second,
		EnableCompression: true,
	}
	conn, resp, err := dialer.DialContext(ctx, "ws://localhost/", header)
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusBadRequest {
			return nil, fmt.Errorf("iTerm rejected the API connection (400). If this is the first run, approve the “%s” dialog in iTerm2, then retry: %w", c.appName, err)
		}
		return nil, fmt.Errorf("cannot reach iTerm's API (enable it under iTerm Settings → General → Magic → Enable Python API): %w", err)
	}
	conn.SetReadLimit(maxMessage)
	c.conn = conn
	go c.readLoop(conn)
	// 屏幕订阅依附于连接，重连后需要恢复。
	c.subMu.Lock()
	sessions := make([]string, 0, len(c.screenRefs))
	for s, n := range c.screenRefs {
		if n > 0 {
			sessions = append(sessions, s)
		}
	}
	c.subMu.Unlock()
	for _, s := range sessions {
		go func(s string) { _ = c.subscribeScreen(s, true) }(s)
	}
	return conn, nil
}

func (c *Client) readLoop(conn *websocket.Conn) {
	for {
		typ, data, err := conn.ReadMessage()
		if err != nil {
			c.closed(conn, err)
			return
		}
		if typ != websocket.BinaryMessage {
			continue
		}
		c.receive(data)
	}
}

func (c *Client) closed(conn *websocket.Conn, cause error) {
	c.mu.Lock()
	if c.conn == conn {
		c.conn = nil
	}
	c.mu.Unlock()
	c.log.Warn("iTerm API connection closed", "error", cause)
	// 让所有等待中的调用失败。
	c.pending.Range(func(k, v any) bool {
		if ch, ok := v.(chan callResult); ok {
			ch <- callResult{errText: "iTerm's API connection closed."}
			c.pending.Delete(k)
		}
		return true
	})
	// 仍有屏幕订阅者时尝试重连。
	c.subMu.Lock()
	want := len(c.screenRefs) > 0
	c.subMu.Unlock()
	if want {
		go func() {
			time.Sleep(2 * time.Second)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if _, err := c.ensure(ctx); err != nil {
				c.log.Warn("iTerm API reconnect failed", "error", err)
			}
		}()
	}
}

// receive 分发服务端消息：先看通知，再按 id 关联请求。
func (c *Client) receive(data []byte) {
	d := newDecoder(data)
	var (
		id          int64
		hasID       bool
		errText     string
		respBody    []byte
		notifiedSes string
	)
	for d.more() {
		f, w, err := d.next()
		if err != nil {
			return
		}
		switch {
		case f == 1 && w == 0:
			v, err := d.varint()
			if err == nil {
				id, hasID = int64(v), true
			}
		case f == 2 && w == 2:
			errText, _ = d.str()
		case f == fieldNotifIncoming && w == 2:
			nb, err := d.bytes()
			if err == nil {
				notifiedSes = parseScreenUpdateNotification(nb)
			}
		case f >= 100 && f < 1000 && w == 2:
			// 响应体（getBuffer/listSessions/…）；只保留一个，正常消息里只会有一个。
			body, err := d.bytes()
			if err == nil {
				respBody = body
			}
		default:
			_ = d.skip(w)
		}
	}
	if notifiedSes != "" {
		c.subMu.Lock()
		fns := c.listeners[notifiedSes]
		c.subMu.Unlock()
		for _, fn := range fns {
			go fn()
		}
		return
	}
	if !hasID {
		return
	}
	v, ok := c.pending.LoadAndDelete(id)
	if !ok {
		return
	}
	ch := v.(chan callResult)
	ch <- callResult{body: respBody, errText: errText}
}

func parseScreenUpdateNotification(sub []byte) string {
	d := newDecoder(sub)
	for d.more() {
		f, w, err := d.next()
		if err != nil {
			return ""
		}
		if f == 2 && w == 2 { // ScreenUpdateNotification
			sb, err := d.bytes()
			if err != nil {
				return ""
			}
			dd := newDecoder(sb)
			for dd.more() {
				ff, ww, err := dd.next()
				if err != nil {
					return ""
				}
				if ff == 1 && ww == 2 {
					s, _ := dd.str()
					return s
				}
				_ = dd.skip(ww)
			}
			return ""
		}
		_ = d.skip(w)
	}
	return ""
}

// ── 请求 ─────────────────────────────────────────────────────────────────────

// call 发送一个 ClientOriginatedMessage 并等待同 id 的响应。
// 返回响应子消息的原始字节，由各方法自行解码。
func (c *Client) call(ctx context.Context, field int, body []byte) ([]byte, error) {
	conn, err := c.ensure(ctx)
	if err != nil {
		return nil, err
	}
	id := c.nextID.Add(1)
	var req encoder
	req.intf(1, id)
	req.msgf(field, body)
	ch := make(chan callResult, 1)
	c.pending.Store(id, ch)
	c.wmu.Lock()
	err = conn.WriteMessage(websocket.BinaryMessage, req.b)
	c.wmu.Unlock()
	if err != nil {
		c.pending.Delete(id)
		return nil, err
	}
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, callTimeout)
		defer cancel()
	}
	select {
	case r := <-ch:
		if r.errText != "" {
			return nil, fmt.Errorf("iTerm API: %s", r.errText)
		}
		return r.body, nil
	case <-ctx.Done():
		c.pending.Delete(id)
		return nil, ctx.Err()
	}
}

func errFromStatus(status int32) error {
	if status != 0 {
		return ErrSessionGone
	}
	return nil
}

// ── 公开能力 ─────────────────────────────────────────────────────────────────

// TabSessions 返回一个 tab 里的会话，按 iTerm 的顺序：分屏、最小化、浮动。
func TabSessions(t apiTab) []SessionSummary {
	var out []SessionSummary
	var walk func(n *splitNode, depth int)
	walk = func(n *splitNode, depth int) {
		if n == nil || depth > 32 {
			return
		}
		for _, l := range n.links {
			if l.session != nil {
				out = append(out, *l.session)
			} else {
				walk(l.node, depth+1)
			}
		}
	}
	walk(t.Root, 0)
	out = append(out, t.Minimized...)
	out = append(out, t.Floating...)
	return out
}

func (c *Client) ListSessions(ctx context.Context) ([]apiWindow, error) {
	body, err := c.call(ctx, fieldListSessions, encodeListSessions())
	if err != nil {
		return nil, err
	}
	return parseListSessions(body)
}

// Variables 读取会话变量；iTerm 以 JSON 字符串返回值，此处已解码。
func (c *Client) Variables(ctx context.Context, sessionID string, names []string) (map[string]any, error) {
	return c.variables(ctx, sessionID, "", names)
}

// TabVariables 读取 tab 级变量（如 title）。
func (c *Client) TabVariables(ctx context.Context, tabID string, names []string) (map[string]any, error) {
	return c.variables(ctx, "", tabID, names)
}

func (c *Client) variables(ctx context.Context, sessionScope, tabScope string, names []string) (map[string]any, error) {
	body, err := c.call(ctx, fieldVariable, encodeVariable(sessionScope, tabScope, names))
	if err != nil {
		return nil, err
	}
	values, err := parseVariable(body)
	if err != nil {
		return nil, err
	}
	if len(values) == 0 && len(names) > 0 {
		// 响应里没有任何值通常意味着作用域（会话/tab）已不存在。
		return nil, ErrSessionGone
	}
	out := make(map[string]any, len(names))
	for i, n := range names {
		var v any
		if i < len(values) {
			_ = json.Unmarshal([]byte(values[i]), &v)
		}
		out[n] = v
	}
	return out, nil
}

// Screen 返回会话的屏幕文本。trailingLines > 0 时取“屏幕 + 滚动回看”的末尾若干行，
// 否则只取当前屏幕。软换行的行会被拼回一行。
func (c *Client) Screen(ctx context.Context, sessionID string, trailingLines int) (string, error) {
	body, err := c.call(ctx, fieldGetBuffer, encodeGetBuffer(sessionID, trailingLines, trailingLines <= 0, false))
	if err != nil {
		return "", err
	}
	status, lines, _, err := parseGetBuffer(body)
	if err != nil {
		return "", err
	}
	if err := errFromStatus(status); err != nil {
		return "", err
	}
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l.text)
		if l.continuation != softEOL {
			b.WriteByte('\n')
		}
	}
	s := b.String()
	s = strings.TrimRight(s, "\n")
	// 去掉每行行尾空白（iTerm 会把屏幕补齐到固定宽度）。
	lines2 := strings.Split(s, "\n")
	for i := range lines2 {
		lines2[i] = strings.TrimRight(lines2[i], " \t")
	}
	return strings.Join(lines2, "\n"), nil
}

// StyledScreen 返回带样式分段的行（includeStyles）与视图之上的滚动缓冲行数。
func (c *Client) StyledScreen(ctx context.Context, sessionID string, trailingLines int) ([]StyledLine, int64, error) {
	body, err := c.call(ctx, fieldGetBuffer, encodeGetBuffer(sessionID, trailingLines, trailingLines <= 0, true))
	if err != nil {
		return nil, 0, err
	}
	status, lines, numAbove, err := parseGetBuffer(body)
	if err != nil {
		return nil, 0, err
	}
	if err := errFromStatus(status); err != nil {
		return nil, 0, err
	}
	out := make([]StyledLine, 0, len(lines))
	for _, l := range lines {
		out = append(out, StyledLine{
			Runs: BuildRuns(l.text, l.cpp, l.styles),
			Soft: l.continuation == softEOL,
		})
	}
	return out, numAbove, nil
}

func (c *Client) SendText(ctx context.Context, sessionID, text string) error {
	body, err := c.call(ctx, fieldSendText, encodeSendText(sessionID, text))
	if err != nil {
		return err
	}
	d := newDecoder(body)
	for d.more() {
		f, w, e := d.next()
		if e != nil {
			break
		}
		if f == 1 && w == 0 {
			v, _ := d.varint()
			return errFromStatus(int32(v))
		}
		_ = d.skip(w)
	}
	return nil
}

// Activate 把窗口带到前台并选中该会话。
func (c *Client) Activate(ctx context.Context, sessionID string) error {
	_, err := c.call(ctx, fieldActivate, encodeActivate(sessionID))
	return err
}

// ── 屏幕更新订阅 ─────────────────────────────────────────────────────────────

// OnScreenUpdate 在会话屏幕变化时回调 listener。返回取消函数。
func (c *Client) OnScreenUpdate(sessionID string, listener func()) func() {
	c.subMu.Lock()
	if c.listeners[sessionID] == nil {
		c.listeners[sessionID] = map[int64]func(){}
	}
	key := c.listenerSeq.Add(1)
	c.listeners[sessionID][key] = listener
	first := false
	if c.screenRefs[sessionID] == 0 {
		c.screenRefs[sessionID] = 1
		first = true
	} else {
		c.screenRefs[sessionID]++
	}
	c.subMu.Unlock()
	if first {
		go func() {
			if err := c.subscribeScreen(sessionID, true); err != nil {
				c.log.Warn("screen subscribe failed", "session", sessionID, "error", err)
			}
		}()
	}
	return func() {
		c.subMu.Lock()
		delete(c.listeners[sessionID], key)
		keep := len(c.listeners[sessionID]) > 0
		if !keep {
			delete(c.listeners, sessionID)
			delete(c.screenRefs, sessionID)
		}
		c.subMu.Unlock()
		if !keep {
			go func() { _ = c.subscribeScreen(sessionID, false) }()
		}
	}
}

func (c *Client) subscribeScreen(sessionID string, subscribe bool) error {
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	_, err := c.call(ctx, fieldNotification, encodeNotification(sessionID, subscribe, screenUpdateNotificationType))
	return err
}
