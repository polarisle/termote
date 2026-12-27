// attention.go：后台跟踪 claude 会话的屏幕状态，把"需要你/完成"聚合进会话列表。
// blocked = 屏幕上有权限菜单或方向键菜单；done = 一次工作回合刚结束（查看后清除）。
package server

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"time"

	"termote/internal/contract"
	"termote/internal/itermapi"
	"termote/internal/plugin/claude"
)

const (
	attentionInterval = 3 * time.Second
	attentionLines    = 60
	askMax            = 200
)

type attState struct {
	attention string // "blocked" | "done" | ""
	ask       string
	working   bool
}

// Watcher 告诉 Attention 某会话是否正被观看（观看中的不标 done）。
type Watcher interface {
	Watching(sessionID string) bool
}

type Attention struct {
	api      *itermapi.Client
	sessions *SessionCache
	watcher  Watcher
	log      *slog.Logger

	mu     sync.RWMutex
	states map[string]*attState
}

func NewAttention(api *itermapi.Client, sessions *SessionCache, watcher Watcher, log *slog.Logger) *Attention {
	return &Attention{
		api: api, sessions: sessions, watcher: watcher, log: log,
		states: map[string]*attState{},
	}
}

func (a *Attention) Start(ctx context.Context) {
	go a.loop(ctx)
}

func (a *Attention) loop(ctx context.Context) {
	t := time.NewTicker(attentionInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			a.poll(ctx)
		}
	}
}

func (a *Attention) poll(ctx context.Context) {
	list := a.sessions.List()
	if !list.Running {
		return
	}
	live := map[string]bool{}
	for _, s := range list.Sessions {
		if s.Plugin != "claude-code" {
			continue
		}
		live[s.ID] = true
		screen, err := a.api.Screen(ctx, s.ID, attentionLines)
		if err != nil {
			continue // 会话可能刚关闭
		}
		a.update(s.ID, claude.ScreenText(screen))
	}
	a.mu.Lock()
	for id := range a.states {
		if !live[id] {
			delete(a.states, id)
		}
	}
	a.mu.Unlock()
}

func (a *Attention) update(sessionID, screen string) {
	question := claude.ParseQuestion(screen)
	prompt := claude.LivePrompt(screen)
	working := claude.Working(screen)
	menu := claude.Menu(screen)

	a.mu.Lock()
	st, ok := a.states[sessionID]
	if !ok {
		st = &attState{}
		a.states[sessionID] = st
	}
	switch {
	case question != nil || prompt != nil || menu:
		ask := "屏幕上有菜单"
		if question != nil && question.Prompt != "" {
			ask = firstLine(question.Prompt)
		} else if prompt != nil && prompt.Question != "" {
			ask = firstLine(prompt.Question)
		}
		if len(ask) > askMax {
			ask = ask[:askMax]
		}
		st.attention = "blocked"
		st.ask = ask
	case working:
		st.attention = ""
		st.ask = ""
		st.working = true
	default: // 空闲
		if st.working {
			// 观看中的会话不标 done（用户正看着它结束）。
			if !a.watcher.Watching(sessionID) {
				st.attention = "done"
				st.ask = ""
			}
		} else if st.attention != "done" {
			st.attention = ""
			st.ask = ""
		}
		st.working = false
	}
	a.mu.Unlock()
}

// MarkViewed 在用户打开会话时调用：清除 done。
func (a *Attention) MarkViewed(sessionID string) {
	a.mu.Lock()
	if st, ok := a.states[sessionID]; ok && st.attention == "done" {
		st.attention = ""
		st.ask = ""
	}
	a.mu.Unlock()
}

// Merge 把状态写进会话列表。
func (a *Attention) Merge(list []contract.Session) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for i := range list {
		if st, ok := a.states[list[i].ID]; ok && st.attention != "" {
			list[i].Attention = st.attention
			list[i].Ask = st.ask
		}
	}
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
