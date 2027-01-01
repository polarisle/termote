// Package server 提供 HTTP/WS 接口与静态资源服务。
// 路由：
//
//	GET  /api/sessions        会话列表（缓存快照）
//	GET  /api/view            一次性读取某会话视图（调试用）
//	GET  /api/buffer          滚动回看（带样式行 + 之上剩余行数，只读）
//	GET  /api/fs              目录浏览（任意绝对路径）
//	POST /api/action          动作执行（工具条按钮 / 输入框发送）
//	POST /api/line-op         行编辑代理（Tab 补全 / ↑↓ 历史）
//	GET  /api/input-options   "/" 输入建议（按会话 cwd）
//	GET  /api/git-branch      会话 cwd 的 git 分支
//	GET  /api/task-output     后台任务输出（限 claude 任务目录，末尾 32KB）
//	GET  /api/custom-commands 自定义指令列表（全设备共享）
//	PUT  /api/custom-commands 自定义指令全量覆写
//	GET  /api/update          检查更新（GitHub Release，服务端缓存 10 分钟）
//	POST /api/update/apply    手动更新：下载校验替换二进制并重启
//	POST /api/upload          附件上传（~/.termote/attachments，一周自动清理）
//	GET  /ws                  live 订阅（subscribe/unsubscribe + view 推送）
//	GET  /                    静态资源（内嵌 web/dist，--web-dist 可换磁盘目录），SPA 回退到 index.html
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"

	"termote/internal/contract"
	"termote/internal/itermapi"
	"termote/internal/jxa"
	"termote/internal/live"
	"termote/internal/plugin"
	"termote/internal/termstyle"
	"termote/internal/update"
)

type Server struct {
	api       *itermapi.Client
	plugins   *plugin.Registry
	sessions  *SessionCache
	hub       *live.Hub
	attention *Attention
	commands  *CustomCommands
	// updates 检查 GitHub Release 的新版本（缓存），手动更新接口用。
	updates *update.Checker
	log     *slog.Logger
	static  fs.FS
	// version 是构建时 ldflags 注入的版本串（git describe / 发版 tag）。
	version string
	// updating 防止两个 apply 并发（下载替换不可重入）。
	updating atomic.Bool
}

func New(api *itermapi.Client, plugins *plugin.Registry, sessions *SessionCache, hub *live.Hub, attention *Attention, commands *CustomCommands, updates *update.Checker, log *slog.Logger, static fs.FS, version string) *Server {
	return &Server{api: api, plugins: plugins, sessions: sessions, hub: hub, attention: attention, commands: commands, updates: updates, log: log, static: static, version: version}
}

func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/sessions", s.handleSessions)
	mux.HandleFunc("GET /api/view", s.handleView)
	mux.HandleFunc("GET /api/buffer", s.handleBuffer)
	mux.HandleFunc("GET /api/fs", s.handleFS)
	mux.HandleFunc("POST /api/action", s.handleAction)
	mux.HandleFunc("POST /api/line-op", s.handleLineOp)
	mux.HandleFunc("GET /api/input-options", s.handleInputOptions)
	mux.HandleFunc("GET /api/git-branch", s.handleGitBranch)
	mux.HandleFunc("GET /api/task-output", s.handleTaskOutput)
	mux.HandleFunc("GET /api/custom-commands", s.handleCustomCommandsGet)
	mux.HandleFunc("PUT /api/custom-commands", s.handleCustomCommandsPut)
	mux.HandleFunc("GET /api/update", s.handleUpdateCheck)
	mux.HandleFunc("POST /api/update/apply", s.handleUpdateApply)
	mux.HandleFunc("POST /api/upload", s.handleUpload)
	mux.HandleFunc("GET /ws", s.handleWS)
	mux.HandleFunc("/", s.handleStatic)
	return mux
}

// ── 会话列表 ─────────────────────────────────────────────────────────────────

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	list := s.sessions.List()
	list.Version = s.version
	if s.attention != nil {
		s.attention.Merge(list.Sessions)
	}
	writeJSON(w, http.StatusOK, list)
}

// ── 一次性视图读取（调试与初始化用） ─────────────────────────────────────────

func (s *Server) handleView(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("session")
	if id == "" {
		writeErr(w, http.StatusBadRequest, errors.New("missing session"))
		return
	}
	info, ok := s.sessions.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, errors.New("session not found"))
		return
	}
	p := s.plugins.Resolve(info)
	if p == nil {
		writeErr(w, http.StatusNotFound, errors.New("no plugin claims this session"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	view, err := p.View(ctx, info)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

// ── 滚动回看 ─────────────────────────────────────────────────────────────────

// handleBuffer 返回会话滚动缓冲的带样式行（只读快照，供回看面板分页加载）。
func (s *Server) handleBuffer(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("session")
	if id == "" {
		writeErr(w, http.StatusBadRequest, errors.New("missing session"))
		return
	}
	lines := 1000
	if v, err := strconv.Atoi(r.URL.Query().Get("lines")); err == nil && v > 0 {
		lines = v
	}
	if lines > 5000 {
		lines = 5000
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	styled, numAbove, err := s.api.StyledScreen(ctx, id, lines)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"lines":    termstyle.Render(styled),
		"numAbove": numAbove,
	})
}

// ── 输入建议 ─────────────────────────────────────────────────────────────────

func (s *Server) handleInputOptions(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("session")
	info, ok := s.sessions.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, errors.New("session not found"))
		return
	}
	if info.CWD == "" || !strings.HasPrefix(info.CWD, "/") {
		writeJSON(w, http.StatusOK, map[string]any{"skills": []any{}, "truncated": false})
		return
	}
	skills, truncated := InputSkills(r.Context(), info.CWD)
	writeJSON(w, http.StatusOK, map[string]any{"skills": skills, "truncated": truncated})
}

// ── 会话信息（popover 按需拉取，不进 live 推送）─────────────────────────────

func (s *Server) handleGitBranch(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("session")
	info, ok := s.sessions.Get(id)
	if !ok {
		writeErr(w, http.StatusNotFound, errors.New("session not found"))
		return
	}
	branch := ""
	if strings.HasPrefix(info.CWD, "/") {
		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "git", "-C", info.CWD, "rev-parse", "--abbrev-ref", "HEAD").Output()
		if err == nil {
			branch = strings.TrimSpace(string(out))
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"branch": branch})
}

// ── 后台任务输出（Claude Code 写盘的 .output 文件，面板实时读）──────────────

func (s *Server) handleTaskOutput(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Query().Get("path")
	// 只允许 Claude Code 自己的任务输出目录，末尾 32KB。
	if !strings.HasPrefix(path, "/private/tmp/claude-") && !strings.HasPrefix(path, "/tmp/claude-") {
		writeErr(w, http.StatusForbidden, errors.New("not a claude task output file"))
		return
	}
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	f, err := os.Open(path)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	defer f.Close()
	const tail = 32 * 1024
	start := int64(0)
	if info.Size() > tail {
		start = info.Size() - tail
	}
	buf := make([]byte, info.Size()-start)
	_, _ = f.ReadAt(buf, start)
	text := string(buf)
	// 从文件中部截断时首行是半行：丢掉，并保证行边界检测正确。
	if start > 0 {
		if i := strings.IndexByte(text, '\n'); i >= 0 {
			text = text[i+1:]
		}
	}
	// agent 的输出文件是 JSONL transcript，摘要成可读文本。
	if isJSONL(text) {
		text = summarizeAgentJSONL(text)
	}
	writeJSON(w, http.StatusOK, map[string]any{"text": text, "size": info.Size()})
}

func isJSONL(text string) bool {
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return strings.HasPrefix(l, "{")
		}
	}
	return false
}

// summarizeAgentJSONL 把 subagent 的 transcript 摘要成角色流水，
// 保留末尾若干条、每条限量，供面板直接显示。
func summarizeAgentJSONL(text string) string {
	type row struct{ role, body string }
	var rows []row
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var r map[string]any
		if json.Unmarshal([]byte(line), &r) != nil {
			continue
		}
		m, _ := r["message"].(map[string]any)
		if m == nil {
			continue
		}
		role, _ := m["role"].(string)
		var parts []string
		switch c := m["content"].(type) {
		case string:
			parts = append(parts, c)
		case []any:
			for _, raw := range c {
				b, _ := raw.(map[string]any)
				if b == nil {
					continue
				}
				switch b["type"] {
				case "text":
					t, _ := b["text"].(string)
					parts = append(parts, t)
				case "tool_use":
					n, _ := b["name"].(string)
					parts = append(parts, "["+n+"]")
				case "tool_result":
					t, _ := b["content"].(string)
					parts = append(parts, "→ "+t)
				}
			}
		}
		body := strings.Join(parts, " ")
		body = strings.Join(strings.Fields(body), " ")
		if body == "" {
			continue
		}
		if len(body) > 220 {
			body = body[:220] + "…"
		}
		if role == "" {
			role = "?"
		}
		rows = append(rows, row{role, body})
	}
	if len(rows) > 40 {
		rows = rows[len(rows)-40:]
	}
	var b strings.Builder
	for _, r := range rows {
		b.WriteString(r.role)
		b.WriteString(": ")
		b.WriteString(r.body)
		b.WriteString("\n")
	}
	return b.String()
}

// ── 自定义指令（「自定义」按钮的面板数据，全设备共享）────────────────────────

func (s *Server) handleCustomCommandsGet(w http.ResponseWriter, r *http.Request) {
	cmds, err := s.commands.Load()
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"commands": cmds})
}

func (s *Server) handleCustomCommandsPut(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Commands []contract.CustomCommand `json:"commands"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, errors.New("bad request"))
		return
	}
	// Save 原地规范化（去空白），把规范化后的结果回给前端。
	if err := s.commands.Save(req.Commands); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	if req.Commands == nil {
		req.Commands = []contract.CustomCommand{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"commands": req.Commands})
}

// ── 行编辑代理（shell 会话的 Tab 补全 / 历史）───────────────────────────────

func (s *Server) handleLineOp(w http.ResponseWriter, r *http.Request) {
	var req struct {
		SessionID string `json:"sessionId"`
		Text      string `json:"text"`
		Op        string `json:"op"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.SessionID == "" {
		writeErr(w, http.StatusBadRequest, errors.New("bad request"))
		return
	}
	info, ok := s.sessions.Get(req.SessionID)
	if !ok {
		writeErr(w, http.StatusNotFound, errors.New("session not found"))
		return
	}
	lo, ok := s.plugins.Resolve(info).(plugin.LineOperator)
	if !ok {
		writeErr(w, http.StatusBadRequest, errors.New("该会话不支持行编辑"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	line, tail, err := lo.LineOp(ctx, info, req.Text, req.Op)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"line": line, "tail": tail})
}

// ── 动作执行 ─────────────────────────────────────────────────────────────────

func (s *Server) handleAction(w http.ResponseWriter, r *http.Request) {
	var a contract.Action
	if err := json.NewDecoder(r.Body).Decode(&a); err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	needsSession := a.Kind != "new-window"

	if a.Kind == "input-options" || a.Kind == "upload" {
		writeErr(w, http.StatusBadRequest, errors.New("use the dedicated endpoints"))
		return
	}
	if needsSession && a.SessionID == "" {
		writeErr(w, http.StatusBadRequest, errors.New("missing sessionId"))
		return
	}
	var info *plugin.SessionInfo
	if needsSession {
		var ok bool
		if info, ok = s.sessions.Get(a.SessionID); !ok {
			writeErr(w, http.StatusNotFound, errors.New("session not found"))
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	switch a.Kind {
	case "focus":
		if err := s.api.Activate(ctx, a.SessionID); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	case "new-window":
		id, err := jxa.NewWindow(ctx)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"sessionId": id})
		return
	case "new-tab":
		input := map[string]string{"method": a.Kind, "sessionId": a.SessionID}
		id, err := jxa.RunSessionAction(ctx, input)
		if err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"sessionId": id})
		return
	case "close-tab":
		if err := jxa.CloseTab(ctx, a.SessionID); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	case "rename":
		name := strings.TrimSpace(a.Name)
		if name == "" || len(name) > 200 {
			writeErr(w, http.StatusBadRequest, errors.New("bad name"))
			return
		}
		if err := jxa.Rename(ctx, a.SessionID, name); err != nil {
			writeErr(w, http.StatusInternalServerError, err)
			return
		}
	default:
		p := s.plugins.Resolve(info)
		if p == nil {
			writeErr(w, http.StatusNotFound, errors.New("no plugin claims this session"))
			return
		}
		if err := p.Exec(ctx, info, a); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
	}
	s.hub.Poke(a.SessionID)
	writeJSON(w, http.StatusOK, map[string]string{"sessionId": a.SessionID})
}

// ── 目录浏览 ─────────────────────────────────────────────────────────────────

const maxEntries = 500

func (s *Server) handleFS(w http.ResponseWriter, r *http.Request) {
	root := r.URL.Query().Get("path")
	if root == "" {
		writeErr(w, http.StatusBadRequest, errors.New("missing path"))
		return
	}
	if strings.HasPrefix(root, "~") {
		home, _ := os.UserHomeDir()
		root = filepath.Join(home, strings.TrimPrefix(root, "~"))
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	entries, err := os.ReadDir(abs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err)
		return
	}
	folder := contract.Folder{Path: abs, Entries: []contract.FolderEntry{}}
	if parent := filepath.Dir(abs); parent != abs {
		folder.Parent = parent
	}
	for _, e := range entries {
		if len(folder.Entries) >= maxEntries {
			break
		}
		kind := "file"
		if e.IsDir() {
			kind = "dir"
		}
		folder.Entries = append(folder.Entries, contract.FolderEntry{Name: e.Name(), Kind: kind})
	}
	sort.SliceStable(folder.Entries, func(i, j int) bool {
		if folder.Entries[i].Kind != folder.Entries[j].Kind {
			return folder.Entries[i].Kind == "dir"
		}
		return folder.Entries[i].Name < folder.Entries[j].Name
	})
	writeJSON(w, http.StatusOK, folder)
}

// ── WebSocket ────────────────────────────────────────────────────────────────

type wsClient struct {
	conn *websocket.Conn
	mu   sync.Mutex
	sub  map[string]bool
}

func (c *wsClient) SendLive(msg contract.LiveMessage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	_ = c.conn.WriteJSON(msg)
}

var upgrader = websocket.Upgrader{
	// MVP 仅监听回环地址；接入 Tailscale/配对鉴权前不校验 Origin。
	CheckOrigin: func(*http.Request) bool { return true },
}

func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	client := &wsClient{conn: conn, sub: map[string]bool{}}
	defer func() {
		for id := range client.sub {
			s.hub.Unsubscribe(id, client)
		}
		conn.Close()
	}()
	// 心跳：让前端能区分“安静的会话”与“断掉的连接”。
	go func() {
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for range t.C {
			client.mu.Lock()
			err := conn.WriteJSON(contract.LiveMessage{Type: "beat", At: time.Now().UnixMilli()})
			client.mu.Unlock()
			if err != nil {
				conn.Close()
				return
			}
		}
	}()
	for {
		typ, data, err := conn.ReadMessage()
		if err != nil {
			return
		}
		if typ != websocket.TextMessage {
			continue
		}
		var msg struct {
			Type      string `json:"type"`
			SessionID string `json:"sessionId"`
		}
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		switch msg.Type {
		case "subscribe":
			if msg.SessionID == "" {
				continue
			}
			if client.sub[msg.SessionID] {
				continue
			}
			client.sub[msg.SessionID] = true
			if s.attention != nil {
				s.attention.MarkViewed(msg.SessionID)
			}
			s.hub.Subscribe(msg.SessionID, client)
		case "unsubscribe":
			if !client.sub[msg.SessionID] {
				continue
			}
			delete(client.sub, msg.SessionID)
			s.hub.Unsubscribe(msg.SessionID, client)
		}
	}
}

// ── 静态资源 ─────────────────────────────────────────────────────────────────

// handleStatic 伺服静态资源（内嵌 dist 或 --web-dist 指定的目录），未知路径回退 index.html。
func (s *Server) handleStatic(w http.ResponseWriter, r *http.Request) {
	if s.static == nil {
		http.NotFound(w, r)
		return
	}
	name := strings.TrimPrefix(path.Clean(r.URL.Path), "/")
	if name == "" || name == "." {
		name = "index.html"
	}
	if _, err := fs.Stat(s.static, name); err != nil {
		r.URL.Path = "/" // SPA 回退
	}
	http.FileServerFS(s.static).ServeHTTP(w, r)
}
