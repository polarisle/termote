// sessions.go 维护会话列表缓存：后台定期从 iTerm 拉取，
// HTTP 接口与 live hub 都从这里取最新快照。
package server

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"termote/internal/contract"
	"termote/internal/itermapi"
	"termote/internal/plugin"
	"termote/internal/plugin/claude"
)

// shells 是“前台是 shell 本身”的 jobName 集合（与 afkterm 一致）。
var shells = map[string]bool{
	"zsh": true, "bash": true, "fish": true, "sh": true, "tcsh": true,
	"csh": true, "ksh": true, "nu": true, "login": true,
	"-zsh": true, "-bash": true, "-fish": true,
}

const (
	refreshInterval = 3 * time.Second
	variableWorkers = 16
	maxSessions     = 500
)

type SessionCache struct {
	api     *itermapi.Client
	plugins *plugin.Registry
	log     *slog.Logger

	mu      sync.RWMutex
	list    contract.SessionList
	byID    map[string]*plugin.SessionInfo
	lastOK  time.Time
	lastTry time.Time
}

func NewSessionCache(api *itermapi.Client, plugins *plugin.Registry, log *slog.Logger) *SessionCache {
	return &SessionCache{api: api, plugins: plugins, log: log, byID: map[string]*plugin.SessionInfo{}}
}

// Start 首次同步加载，然后后台刷新。
func (c *SessionCache) Start(ctx context.Context) {
	ctx2, cancel := context.WithTimeout(ctx, 20*time.Second)
	if err := c.Refresh(ctx2); err != nil {
		c.log.Warn("initial session list failed", "error", err)
	}
	cancel()
	go c.loop(ctx)
}

func (c *SessionCache) loop(ctx context.Context) {
	t := time.NewTicker(refreshInterval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			ctx2, cancel := context.WithTimeout(ctx, 10*time.Second)
			if err := c.Refresh(ctx2); err != nil {
				c.log.Warn("session refresh failed", "error", err)
			}
			cancel()
		}
	}
}

// List 返回当前快照。
func (c *SessionCache) List() contract.SessionList {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.list
}

// Get 实现 live.Sessions。未命中时触发一次后台刷新（新开的会话
// 要等下一个刷新周期才会进缓存，这里让它更快自愈）。
func (c *SessionCache) Get(sessionID string) (*plugin.SessionInfo, bool) {
	c.mu.RLock()
	s, ok := c.byID[sessionID]
	lastTry := c.lastTry
	c.mu.RUnlock()
	if ok {
		return s, true
	}
	if time.Since(lastTry) > time.Second {
		c.mu.Lock()
		c.lastTry = time.Now()
		c.mu.Unlock()
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			_ = c.Refresh(ctx)
		}()
	}
	return nil, false
}

func str(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

// Refresh 从 iTerm 拉取窗口/tab/会话树，批量补齐变量，更新缓存。
// 失败时保留旧数据。
func (c *SessionCache) Refresh(ctx context.Context) error {
	windows, err := c.api.ListSessions(ctx)
	if err != nil {
		c.mu.Lock()
		c.list.Running = false
		c.mu.Unlock()
		return err
	}

	type row struct {
		info plugin.SessionInfo
		tab  apiTabInfo
	}
	var rows []row
	tabIDs := map[string]bool{}
	for wi, w := range windows {
		for ti, t := range w.Tabs {
			for si, s := range itermapi.TabSessions(t) {
				if s.ID == "" || len(rows) >= maxSessions {
					continue
				}
				rows = append(rows, row{
					info: plugin.SessionInfo{
						ID: s.ID, WindowID: wi + 1, WindowName: windowName(wi + 1),
						TabIndex: ti + 1, PaneIndex: si + 1,
						Selected: w.SelectedTab == t.TabID && t.ActiveSession == s.ID,
					},
					tab: apiTabInfo{tabID: t.TabID},
				})
				tabIDs[t.TabID] = true
			}
		}
	}

	// 变量请求在线路上流水执行，用少量 worker 并发发出。
	type vars struct {
		name, tty, path, job, profile string
	}
	results := make([]vars, len(rows))
	sem := make(chan struct{}, variableWorkers)
	var wg sync.WaitGroup
	for i := range rows {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			id := rows[i].info.ID
			v, err := c.api.Variables(ctx, id, []string{"name", "tty", "path", "jobName", "profileName"})
			if err != nil {
				return
			}
			results[i] = vars{
				name: str(v["name"]), tty: str(v["tty"]), path: str(v["path"]),
				job: str(v["jobName"]), profile: str(v["profileName"]),
			}
		}(i)
	}
	// tab 标题（同 tab 只取一次）。并发 goroutine 各写各的切片下标，
	// 事后汇总成 map——共享 map 并发写会 fatal。
	tabList := make([]string, 0, len(tabIDs))
	for tabID := range tabIDs {
		tabList = append(tabList, tabID)
	}
	titles := make([]string, len(tabList))
	for i, tabID := range tabList {
		wg.Add(1)
		go func(i int, tabID string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			v, err := c.api.TabVariables(ctx, tabID, []string{"title"})
			if err == nil {
				titles[i] = str(v["title"])
			}
		}(i, tabID)
	}
	wg.Wait()
	tabTitles := make(map[string]string, len(tabList))
	for i, tabID := range tabList {
		tabTitles[tabID] = titles[i]
	}

	sessions := make([]contract.Session, 0, len(rows))
	byID := make(map[string]*plugin.SessionInfo, len(rows))

	// jobName 看不出 claude 的会话（如 caffeinate 包装），用一次批量 ps 兜底。
	var candidates []string
	for i := range rows {
		if results[i].job != "claude" && !rows[i].info.AtPrompt {
			if tty := results[i].tty; strings.HasPrefix(tty, "/dev/ttys") {
				candidates = append(candidates, tty)
			}
		}
	}
	psClaude := claude.PsForeground(ctx, candidates)

	for i, r := range rows {
		v := results[i]
		job := v.job
		if job != "claude" {
			if _, ok := psClaude[v.tty]; ok {
				job = "claude"
			}
		}
		info := r.info
		info.Name, info.TTY, info.CWD, info.Profile, info.JobName = v.name, v.tty, v.path, v.profile, job
		info.AtPrompt = job == "" || shells[job]
		info.Processing = job != "" && !shells[job]
		info.TabName = tabTitles[r.tab.tabID]

		p := c.plugins.Resolve(&info)
		pluginID := ""
		if p != nil {
			pluginID = p.ID()
		}
		sessions = append(sessions, contract.Session{
			ID: info.ID, Name: info.Name, TabName: info.TabName,
			WindowID: info.WindowID, WindowName: info.WindowName,
			TabIndex: info.TabIndex, PaneIndex: info.PaneIndex,
			TTY: info.TTY, Profile: info.Profile, CWD: info.CWD,
			Processing: info.Processing, AtPrompt: info.AtPrompt,
			Selected: info.Selected, Plugin: pluginID,
		})
		stored := info
		byID[info.ID] = &stored
	}

	c.mu.Lock()
	c.list = contract.SessionList{Running: true, Sessions: sessions}
	c.byID = byID
	c.lastOK = time.Now()
	c.mu.Unlock()
	return nil
}

type apiTabInfo struct{ tabID string }

func windowName(n int) string { return fmt.Sprintf("Window %d", n) }
