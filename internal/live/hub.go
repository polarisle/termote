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

	mu      sync.Mutex
	watches map[string]*watch
}

func NewHub(api *itermapi.Client, plugins *plugin.Registry, sessions Sessions, log *slog.Logger) *Hub {
	return &Hub{
		api: api, plugins: plugins, sessions: sessions, log: log,
		watches: map[string]*watch{},
	}
}

type watch struct {
	id       string
	clients  map[Client]struct{}
	unlisten func()

	mu        sync.Mutex
	timer     *time.Timer
	running   bool
	again     bool
	changedAt time.Time
	readAt    time.Time
	lastKey   string // 上次广播的视图 JSON（不含时间戳），用于去重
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
	h.mu.Unlock()

	if first {
		w.unlisten = h.api.OnScreenUpdate(sessionID, func() { h.changed(sessionID) })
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
	w.mu.Unlock()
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

	w.mu.Lock()
	w.running = false
	w.readAt = time.Now()
	again := w.again
	w.again = false
	// 去重：视图 JSON 没变就不广播。
	if key != "" && key != w.lastKey {
		w.lastKey = key
		w.changedAt = time.Now()
		for c := range w.clients {
			go c.SendLive(msg)
		}
	} else if key == "" {
		// 错误消息始终广播。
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

	h.schedule(sessionID, delay)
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
