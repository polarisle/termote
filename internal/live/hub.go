// Package live 为每个被观看的会话维持一个读取循环，共享给所有订阅的客户端。
// 变化源是 iTerm 的屏幕更新推送；读节奏自适应：活跃 400ms、安静 1500ms。
// 只有内容真的变化时才广播（按 JSON 去重）。
package live

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/fsnotify/fsnotify"

	"termote/internal/contract"
	"termote/internal/itermapi"
	"termote/internal/plugin"
)

const (
	activeInterval = 400 * time.Millisecond
	idleInterval   = 1500 * time.Millisecond
	quietAfter     = 10 * time.Second
	minGap         = 250 * time.Millisecond
	readTimeout    = 15 * time.Second
)

// Sessions 提供 sessionID → 最新 SessionInfo。
type Sessions interface {
	Get(sessionID string) (*plugin.SessionInfo, bool)
}

// Client 是一个订阅方（WS 连接）。
type Client interface {
	SendLive(msg contract.LiveMessage)
}

type Hub struct {
	api      *itermapi.Client
	plugins  *plugin.Registry
	sessions Sessions
	log      *slog.Logger

	fw       *fsnotify.Watcher
	fwEvents chan fsnotify.Event

	mu      sync.Mutex
	watches map[string]*watch
}

func NewHub(api *itermapi.Client, plugins *plugin.Registry, sessions Sessions, log *slog.Logger) *Hub {
	h := &Hub{
		api: api, plugins: plugins, sessions: sessions, log: log,
		watches: map[string]*watch{},
	}
	if fw, err := fsnotify.NewWatcher(); err == nil {
		h.fw = fw
		h.fwEvents = fw.Events
		go h.fileLoop()
	} else {
		log.Warn("fsnotify unavailable; falling back to screen notifications only", "error", err)
	}
	return h
}

// fileLoop 把文件事件路由到对应会话（transcript 变化 → 立即读）。
func (h *Hub) fileLoop() {
	debounce := map[string]*time.Timer{}
	for ev := range h.fwEvents {
		if ev.Op&(fsnotify.Write|fsnotify.Create) == 0 {
			continue
		}
		h.mu.Lock()
		var ids []string
		for id, w := range h.watches {
			if w.filePath == ev.Name {
				ids = append(ids, id)
			}
		}
		h.mu.Unlock()
		for _, id := range ids {
			// 30ms 去抖：一次保存可能产生多个事件。
			if t := debounce[id]; t != nil {
				t.Stop()
			}
			sid := id
			debounce[id] = time.AfterFunc(30*time.Millisecond, func() {
				delete(debounce, sid)
				h.changed(sid)
			})
		}
	}
}

type watch struct {
	id       string
	clients  map[Client]struct{}
	unlisten func()

	filePath string // 插件声明的 watch 目标（transcript）

	mu        sync.Mutex
	timer     *time.Timer
	running   bool
	again     bool
	changedAt time.Time
	readAt    time.Time
	lastKey   string // 上次广播的视图 JSON（不含时间戳），用于去重
	// lastMsg 是最近一次广播的消息；新订阅者立即补发一份，
	// 静止会话（视图不变、去重压制广播）才不会一直"连接中"。
	lastMsg *contract.LiveMessage
}

// Subscribe 让 client 开始接收 sessionID 的视图流。
func (h *Hub) Subscribe(sessionID string, client Client) {
	h.mu.Lock()
	w := h.watches[sessionID]
	if w == nil {
		w = &watch{id: sessionID, clients: map[Client]struct{}{}, changedAt: time.Now()}
		h.watches[sessionID] = w
	}
	w.clients[client] = struct{}{}
	first := w.unlisten == nil
	replay := w.lastMsg
	h.mu.Unlock()

	if first {
		w.unlisten = h.api.OnScreenUpdate(sessionID, func() { h.changed(sessionID) })
	}
	if replay != nil {
		go client.SendLive(*replay)
	}
	go h.tick(sessionID)
}

// Unsubscribe 移除一个订阅方；最后一个离开时停止 watch。
func (h *Hub) Unsubscribe(sessionID string, client Client) {
	h.mu.Lock()
	w := h.watches[sessionID]
	if w == nil {
		h.mu.Unlock()
		return
	}
	delete(w.clients, client)
	if len(w.clients) > 0 {
		h.mu.Unlock()
		return
	}
	delete(h.watches, sessionID)
	w.mu.Lock()
	if w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	filePath := w.filePath
	w.filePath = ""
	w.mu.Unlock()
	if filePath != "" && h.fw != nil {
		_ = h.fw.Remove(filePath)
	}
	h.mu.Unlock()
	if w.unlisten != nil {
		w.unlisten()
	}
}

// Poke 在动作发出后立即读一次，让操作者尽快看到结果。
func (h *Hub) Poke(sessionID string) {
	h.mu.Lock()
	w := h.watches[sessionID]
	h.mu.Unlock()
	if w == nil {
		return
	}
	w.mu.Lock()
	w.changedAt = time.Now()
	running := w.running
	if !running && w.timer != nil {
		w.timer.Stop()
		w.timer = nil
	}
	w.mu.Unlock()
	if !running {
		go h.tick(sessionID)
	}
}

// changed 处理一次屏幕更新推送：尽快读，但不早于 minGap。
func (h *Hub) changed(sessionID string) {
	h.mu.Lock()
	w := h.watches[sessionID]
	h.mu.Unlock()
	if w == nil {
		return
	}
	w.mu.Lock()
	w.changedAt = time.Now()
	if w.running {
		w.again = true
		w.mu.Unlock()
		return
	}
	wait := time.Duration(0)
	if !w.readAt.IsZero() {
		if gap := w.readAt.Add(minGap).Sub(time.Now()); gap > 0 {
			wait = gap
		}
	}
	w.mu.Unlock()
	h.schedule(sessionID, wait)
}

func (h *Hub) schedule(sessionID string, delay time.Duration) {
	h.mu.Lock()
	w := h.watches[sessionID]
	h.mu.Unlock()
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.timer != nil {
		w.timer.Stop()
	}
	w.timer = time.AfterFunc(delay, func() { h.tick(sessionID) })
	w.mu.Unlock()
}

func (h *Hub) tick(sessionID string) {
	h.mu.Lock()
	w := h.watches[sessionID]
	h.mu.Unlock()
	if w == nil {
		return
	}
	w.mu.Lock()
	if w.running {
		w.mu.Unlock()
		return
	}
	w.running = true
	w.timer = nil
	w.mu.Unlock()
	tick0 := time.Now()

	var (
		msg contract.LiveMessage
		key string
	)
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	info, ok := h.sessions.Get(sessionID)
	if !ok {
		msg = h.errorMsg(sessionID, "Session no longer exists.")
	} else if p := h.plugins.Resolve(info); p == nil {
		msg = h.errorMsg(sessionID, "No plugin claims this session.")
	} else if view, err := p.View(ctx, info); err != nil {
		msg = h.errorMsg(sessionID, err.Error())
	} else {
		msg = contract.LiveMessage{Type: "view", SessionID: sessionID, Data: view, At: time.Now().UnixMilli()}
		if b, err := json.Marshal(view); err == nil {
			key = string(b)
		}
	}

	h.log.Debug("tick read", "session", sessionID, "took", time.Since(tick0).Round(time.Millisecond))
	w.mu.Lock()
	w.running = false
	w.readAt = time.Now()
	again := w.again
	w.again = false
	// 去重：视图 JSON 没变就不广播（新订阅者由 Subscribe 补发 lastMsg）。
	if key != "" && key != w.lastKey {
		w.lastKey = key
		w.changedAt = time.Now()
		m := msg
		w.lastMsg = &m
		for c := range w.clients {
			go c.SendLive(msg)
		}
	} else if key == "" {
		// 错误消息始终广播。
		m := msg
		w.lastMsg = &m
		for c := range w.clients {
			go c.SendLive(msg)
		}
	}
	delay := idleInterval
	if again {
		delay = minGap
	} else if time.Since(w.changedAt) < quietAfter {
		delay = activeInterval
	}
	w.mu.Unlock()

	h.followFile(sessionID, w)
	h.schedule(sessionID, delay)
}

// followFile 让插件的 watch 目标（如 transcript）保持被监听。
func (h *Hub) followFile(sessionID string, w *watch) {
	if h.fw == nil {
		return
	}
	info, ok := h.sessions.Get(sessionID)
	if !ok {
		return
	}
	wp, ok := h.plugins.Resolve(info).(plugin.WatchTargetProvider)
	if !ok {
		return
	}
	target, hasTarget := wp.WatchTarget(info)
	h.mu.Lock()
	defer h.mu.Unlock()
	if !hasTarget {
		target = ""
	}
	if w.filePath == target {
		return
	}
	if w.filePath != "" {
		_ = h.fw.Remove(w.filePath)
	}
	w.filePath = target
	if target != "" {
		if err := h.fw.Add(target); err != nil {
			h.log.Warn("watch transcript failed", "path", target, "error", err)
			w.filePath = ""
		}
	}
}

// Watching 报告某会话是否正被至少一个客户端观看。
func (h *Hub) Watching(sessionID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	w := h.watches[sessionID]
	return w != nil && len(w.clients) > 0
}

func (h *Hub) errorMsg(sessionID, text string) contract.LiveMessage {
	return contract.LiveMessage{Type: "error", SessionID: sessionID, Message: text, At: time.Now().UnixMilli()}
}
