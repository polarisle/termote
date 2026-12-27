package server

import (
	"log/slog"
	"strings"
	"testing"

	"termote/internal/contract"
)

type fakeWatcher struct{ watching map[string]bool }

func (f *fakeWatcher) Watching(id string) bool { return f.watching[id] }

func newTestAttention(t *testing.T) (*Attention, *fakeWatcher) {
	t.Helper()
	w := &fakeWatcher{watching: map[string]bool{}}
	return NewAttention(nil, nil, w, slog.New(slog.DiscardHandler)), w
}

const workingScreen = `
> npm test

✻ Thinking… (12s · esc to interrupt)
`

const idleScreen = `
build ok

❯
`

const blockedScreen = `
  Cottoning…

╭─ Do you want to proceed? ──────────────╮
│ ❯ 1. Yes                                │
│   2. Yes, and don't ask again           │
│   3. No                                 │
╰─────────────────────────────────────────╯
`

func TestAttentionDoneTransition(t *testing.T) {
	a, w := newTestAttention(t)
	a.update("s1", workingScreen)
	if st := a.states["s1"]; st.attention != "" || !st.working {
		t.Fatalf("after working: %+v", st)
	}
	a.update("s1", idleScreen)
	if st := a.states["s1"]; st.attention != "done" {
		t.Fatalf("after idle: %+v", st)
	}
	// 观看中的会话不标 done。
	a.update("s2", workingScreen)
	w.watching["s2"] = true
	a.update("s2", idleScreen)
	if st := a.states["s2"]; st.attention != "" {
		t.Fatalf("watched session should not be done: %+v", st)
	}
	// 查看清除 done。
	a.MarkViewed("s1")
	if st := a.states["s1"]; st.attention != "" {
		t.Fatalf("viewed session should clear: %+v", st)
	}
}

func TestAttentionBlocked(t *testing.T) {
	a, _ := newTestAttention(t)
	a.update("s1", blockedScreen)
	st := a.states["s1"]
	if st.attention != "blocked" {
		t.Fatalf("attention = %q", st.attention)
	}
	if !strings.Contains(st.ask, "Do you want to proceed?") {
		t.Fatalf("ask = %q", st.ask)
	}
	// 回答后恢复工作 → blocked 清除。
	a.update("s1", workingScreen)
	if st := a.states["s1"]; st.attention != "" {
		t.Fatalf("after resume working: %+v", st)
	}
}

func TestAttentionMerge(t *testing.T) {
	a, _ := newTestAttention(t)
	a.update("s1", workingScreen)
	a.update("s1", idleScreen)
	rows := []contract.Session{{ID: "s1"}, {ID: "s2"}}
	a.Merge(rows)
	if rows[0].Attention != "done" || rows[1].Attention != "" {
		t.Fatalf("merge: %+v", rows)
	}
}
