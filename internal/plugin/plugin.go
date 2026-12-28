// Package plugin 定义会话插件的接口与注册表。
//
// 插件 = 对某一类终端会话的交互增强。它决定两件事（恰好对应前端的两个扩展点）：
//  1. 呈现方式（views：terminal / chat / …）
//  2. 按钮（ToolbarItem：工具条行或输入框行内，placement 区分渲染位置）
//
// 检测链按注册顺序匹配，第一个 Claim 的插件接管该会话；shell 永远兜底。
package plugin

import (
	"context"

	"termote/internal/contract"
)

// SessionInfo 是插件的输入快照。
type SessionInfo struct {
	ID         string
	Name       string
	TabName    string
	WindowName string
	WindowID   int
	TabIndex   int
	PaneIndex  int
	TTY        string
	Profile    string
	CWD        string
	// JobName 是 iTerm 报告的前台进程名（如 "claude"、shell 名）。
	JobName    string
	Processing bool
	AtPrompt   bool
	Selected   bool
}

// SessionPlugin 是会话插件的完整接口。
type SessionPlugin interface {
	// ID 是插件标识，如 "shell"、"claude-code"。
	ID() string
	// Claim 判断该会话是否由本插件接管。
	Claim(s *SessionInfo) bool
	// View 产出该会话的 live 视图（views + 数据 + 工具条）。
	View(ctx context.Context, s *SessionInfo) (*contract.LiveViewData, error)
	// Exec 执行一个动作（工具条按钮 / 输入框发送 / 快捷键）。
	Exec(ctx context.Context, s *SessionInfo, a contract.Action) error
}

// WatchTargetProvider 由能提供"额外变化源"的插件实现（可选）：
// 例如 claude 插件的 transcript 文件，变化时触发 live 重新读取。
type WatchTargetProvider interface {
	WatchTarget(s *SessionInfo) (path string, ok bool)
}

// LineOperator 由支持"行编辑代理"的插件实现（可选）：
// 把 web 输入框内容同步到真实输入框，执行 Tab/↑/↓，读回当前行。
type LineOperator interface {
	LineOp(ctx context.Context, s *SessionInfo, text, op string) (line string, tail []string, err error)
}

// Registry 按顺序保存插件；Resolve 返回第一个认领者。
type Registry struct {
	plugins []SessionPlugin
}

func NewRegistry(plugins ...SessionPlugin) *Registry {
	return &Registry{plugins: plugins}
}

func (r *Registry) Plugins() []SessionPlugin { return r.plugins }

// Resolve 返回认领该会话的插件；无人认领时返回 nil。
func (r *Registry) Resolve(s *SessionInfo) SessionPlugin {
	for _, p := range r.plugins {
		if p.Claim(s) {
			return p
		}
	}
	return nil
}
