// Package contract 定义服务端与前端之间的 JSON 契约。
// 它同时是插件的 API：插件产出 LiveViewData，动作（工具条按钮、输入框发送）
// 统一走 Action，前端零逻辑渲染。
package contract

// Session 是会话列表里的一行。
type Session struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	TabName    string `json:"tabName"`
	WindowID   int    `json:"windowId"`
	WindowName string `json:"windowName"`
	TabIndex   int    `json:"tabIndex"`
	PaneIndex  int    `json:"paneIndex"`
	TTY        string `json:"tty"`
	Profile    string `json:"profile"`
	CWD        string `json:"cwd"`
	Processing bool   `json:"processing"`
	AtPrompt   bool   `json:"atPrompt"`
	Selected   bool   `json:"selected"`
	// Plugin 是认领该会话的插件 ID（如 "shell"）。
	Plugin string `json:"plugin"`
	// Attention："blocked"（agent 在等确认）或 "done"（回合结束待查看）。
	Attention string `json:"attention,omitempty"`
	// Ask 是 blocked 时屏幕上的问题。
	Ask string `json:"ask,omitempty"`
}

type SessionList struct {
	Running  bool      `json:"running"`
	Sessions []Session `json:"sessions"`
	// Version 是服务端构建版本（ldflags 注入），前端展示用。
	Version string `json:"version,omitempty"`
}

// Action 是前端发回服务端的操作。工具条按钮内嵌一个 Action，
// 与输入框发送共用同一条执行管线。
type Action struct {
	Kind      string `json:"kind"` // send | key | cd | focus | question | new-window | new-tab | close-tab | rename | paste
	SessionID string `json:"sessionId,omitempty"`
	Text      string `json:"text,omitempty"`
	Key       string `json:"key,omitempty"`
	Path      string `json:"path,omitempty"`
	// Enter 仅 send 使用：nil 视为 true。
	Enter *bool `json:"enter,omitempty"`
	// Question 相关：prompt 防止点击时问题已经换了一个。
	Prompt string          `json:"prompt,omitempty"`
	Answer *QuestionAnswer `json:"answer,omitempty"`
	// Files 是附件（send 时由 claude 插件转成路径贴进消息）。
	Files []Upload `json:"files,omitempty"`
	// Direction 用于 tab 导航（-1/1）；Name 用于 rename；Mode 用于 rewind（code|chat）。
	Direction int    `json:"direction,omitempty"`
	Name      string `json:"name,omitempty"`
	Mode      string `json:"mode,omitempty"`
}

// QuestionAnswer 是对 AskUserQuestion 对话框的一次应答。
type QuestionAnswer struct {
	Op        string `json:"op"` // select | focus | toggle | other | next | tab | chat | submit | cancel
	Index     int    `json:"index,omitempty"`
	Notes     string `json:"notes,omitempty"`
	Text      string `json:"text,omitempty"`
	Other     string `json:"other,omitempty"`
	Direction int    `json:"direction,omitempty"`
}

// Upload 是已上传附件的引用。
type Upload struct {
	UploadID string `json:"uploadId"`
	Name     string `json:"name"`
}

// ToolbarItem 是工具条/composer 的一个按钮。可见性由服务端插件算好，
// 前端只渲染收到的条目。按钮要么触发一个服务端 Action，要么打开一个
// 前端 UI 钩子（Opens，如目录浏览面板），要么弹出子菜单（Menu），三者互斥。
type ToolbarItem struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	// Icon 是图标名（"up"/"down"），前端渲染对应 SVG，替代文字。
	Icon string `json:"icon,omitempty"`
	// Detail 是菜单项的副文案（主副两行显示时用）。
	Detail string `json:"detail,omitempty"`
	// Action 是发回服务端执行的动作。
	Action *Action `json:"action,omitempty"`
	// Opens 是前端 UI 钩子（"dir-browser" = 打开目录浏览面板）。
	Opens string `json:"opens,omitempty"`
	// Menu 是点击后弹出 popover 的子菜单项。
	Menu []ToolbarItem `json:"menu,omitempty"`
	// KeepOpen：菜单项点击后保持 popover 打开（切换类项可即时看到状态更新）。
	KeepOpen bool `json:"keepOpen,omitempty"`
	// Placement："composer" = 渲染在输入框行内（发送按钮旁），
	// 空 = 输入框上方的工具条。
	Placement string `json:"placement,omitempty"`
	// Destructive 标记需要二次确认的按钮（预留）。
	Destructive bool `json:"destructive,omitempty"`
}

// CustomCommand 是「自定义」面板里的一条用户指令，与会话无关、
// 全设备共享（存 ~/.termote/commands.json）。点击后写入当前会话的
// 命令行（不回车，等用户确认）。
type CustomCommand struct {
	ID      string `json:"id"`
	Label   string `json:"label,omitempty"` // 显示名，空时回退到指令内容
	Command string `json:"command"`
}

// DirLink 是屏幕文本里可点击跳转的目录。
type DirLink struct {
	Text string `json:"text"` // 屏幕上出现的词
	Path string `json:"path"` // 解析后的绝对路径
}

// TerminalView 是 kind=terminal 的视图数据。
type TerminalView struct {
	Text      string    `json:"text"`
	Truncated bool      `json:"truncated"`
	Links     []DirLink `json:"links,omitempty"`
	// Lines 是带样式的行（includeStyles）；空则前端退回 Text 渲染。
	Lines []TermLine `json:"lines,omitempty"`
	// NumAbove 是视图之上还有的滚动缓冲行数（回看分页用）。
	NumAbove int64 `json:"numAbove,omitempty"`
}

// TermLine 是终端视图的一行：按样式分段的文本。
type TermLine struct {
	Spans []TermSpan `json:"spans"`
	// Soft 为真表示软换行，与下一行同属一个逻辑行。
	Soft bool `json:"soft,omitempty"`
}

// TermSpan 是一段相同样式的文本；颜色为 CSS 值，空则继承主题。
type TermSpan struct {
	Text      string `json:"text"`
	Fg        string `json:"fg,omitempty"`
	Bg        string `json:"bg,omitempty"`
	Bold      bool   `json:"bold,omitempty"`
	Faint     bool   `json:"faint,omitempty"`
	Italic    bool   `json:"italic,omitempty"`
	Underline bool   `json:"underline,omitempty"`
	Strike    bool   `json:"strike,omitempty"`
}

// ChatMessage 是聊天视图里的一条消息（对 claude/codex 等通用）。
type ChatMessage struct {
	ID     string `json:"id"`
	Role   string `json:"role"` // user | assistant | tool
	Text   string `json:"text"`
	Name   string `json:"name,omitempty"`   // 工具名
	Status string `json:"status,omitempty"` // pending | completed | error
	Result string `json:"result,omitempty"` // 工具结果
}

// PromptOption 是 Claude 屏幕上编号菜单的一个选项。
type PromptOption struct {
	Key      string `json:"key"`
	Label    string `json:"label"`
	Detail   string `json:"detail,omitempty"`
	Selected bool   `json:"selected"`
}

// ChatPrompt 是从屏幕解析出的 Claude 权限/确认菜单。
type ChatPrompt struct {
	Question string         `json:"question"`
	Options  []PromptOption `json:"options"`
	Text     string         `json:"text"` // 上下文（菜单上方的完整框）
}

// BackgroundTask 是一个后台任务（shell 或 agent），来自 transcript。
type BackgroundTask struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`   // shell | agent
	Name   string `json:"name"`   // shell: 命令；agent: description
	Status string `json:"status"` // running | completed | error
	Result string `json:"result,omitempty"`
	// OutputPath 是后台 shell 的输出文件（Claude Code 写盘），面板实时读。
	OutputPath string `json:"outputPath,omitempty"`
}

// WorkStatus 是 CC 工作中 spinner 行括号里的可显示数据：
//
//	● Unfurling… (3m 3s · ↓ 12.6k tokens · deep in thought)
type WorkStatus struct {
	Duration string `json:"duration,omitempty"` // 时长段，如 "3m 3s"
	Tokens   string `json:"tokens,omitempty"`   // token 消耗段，如 "↓ 12.6k tokens"
}

// ChatView 是 kind=chat 的视图数据。
type ChatView struct {
	Source   string        `json:"source"` // transcript | screen
	Messages []ChatMessage `json:"messages"`
	Working  bool          `json:"working"`
	// Work 是工作中状态行的时长与 token 消耗。
	Work   *WorkStatus `json:"work,omitempty"`
	Mode   string      `json:"mode,omitempty"`
	Prompt *ChatPrompt `json:"prompt,omitempty"`
	// Question 是 AskUserQuestion 对话框（比 Prompt 完整：tabs/多选/自由输入）。
	Question *Question `json:"question,omitempty"`
	// Menu 表示屏幕上有方向键菜单（未能解析为按钮）。
	Menu bool `json:"menu,omitempty"`
	// Shells / Agents 是后台任务计数（来自状态行），点击可打开管理面板。
	Shells int `json:"shells,omitempty"`
	Agents int `json:"agents,omitempty"`
	// Tasks 是后台任务列表（来自 transcript：后台 Bash 与 Task 调用）。
	Tasks []BackgroundTask `json:"tasks,omitempty"`
	// Context 是当前上下文窗口占用。
	Context *ContextUse `json:"context,omitempty"`
	// Model 是当前使用的模型（来自 transcript 最新 assistant 记录）。
	Model  string `json:"model,omitempty"`
	Notice string `json:"notice,omitempty"`
	// Queued 是忙时发送、仍在 CC 输入区排队等下一轮的消息（transcript 里还没有）。
	Queued []string `json:"queued,omitempty"`
}

// ── AskUserQuestion 对话框（从屏幕解析）──────────────────────────────────────

type QuestionTab struct {
	Label    string `json:"label"`
	Answered bool   `json:"answered"`
}

type QuestionOption struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
	// Checked 仅多选：勾选状态。
	Checked bool `json:"checked"`
}

type QuestionOther struct {
	Key     string `json:"key"`
	Text    string `json:"text"`
	Checked bool   `json:"checked"`
}

type QuestionNotes struct {
	Text    string `json:"text"`
	Editing bool   `json:"editing"`
}

type QuestionReviewAnswer struct {
	Question string `json:"question"`
	Answer   string `json:"answer"`
}

type QuestionReview struct {
	Answers []QuestionReviewAnswer `json:"answers"`
	Message string                 `json:"message"`
}

type QuestionChatRow struct {
	Key string `json:"key,omitempty"`
}

// Question 是 Claude Code 的 AskUserQuestion 对话框完整状态。
type Question struct {
	Tabs        []QuestionTab    `json:"tabs"`
	SubmitTab   bool             `json:"submitTab"`
	Prompt      string           `json:"prompt"`
	MultiSelect bool             `json:"multiSelect"`
	Options     []QuestionOption `json:"options"`
	Other       *QuestionOther   `json:"other,omitempty"`
	// Submit 是多选问题的动作行："Submit" 或 "Next"。
	Submit string           `json:"submit,omitempty"`
	Chat   *QuestionChatRow `json:"chat,omitempty"`
	// Cursor："option:<i>" / "other" / "submit" / "chat" / ""。
	Cursor  string          `json:"cursor"`
	Preview string          `json:"preview,omitempty"`
	Notes   *QuestionNotes  `json:"notes,omitempty"`
	Review  *QuestionReview `json:"review,omitempty"`
}

// InputSkill 是输入框 "/" 建议的一项。
type InputSkill struct {
	Command     string `json:"command"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Hint        string `json:"hint,omitempty"`
	Source      string `json:"source"`
}

type ContextUse struct {
	Used  int64 `json:"used"`
	Limit int64 `json:"limit"`
}

// LiveViewData 是 live 推送的核心载荷：插件声明可用呈现 + 各视图数据 + 工具条。
type LiveViewData struct {
	Plugin string   `json:"plugin"`
	Views  []string `json:"views"` // 可用呈现，如 ["terminal"] 或 ["chat","terminal"]
	View   string   `json:"view"`  // 默认呈现

	Terminal *TerminalView `json:"terminal,omitempty"`
	// Chat 是 kind=chat 的数据（claude 插件）。
	Chat    *ChatView     `json:"chat,omitempty"`
	Toolbar []ToolbarItem `json:"toolbar"`
}

// LiveMessage 是 WS 推送给前端的消息。
type LiveMessage struct {
	Type      string        `json:"type"` // view | error | beat
	SessionID string        `json:"sessionId,omitempty"`
	Data      *LiveViewData `json:"data,omitempty"`
	Message   string        `json:"message,omitempty"`
	At        int64         `json:"at"`
}

// SendInput 是输入框发送的内容。
type SendInput struct {
	Text string `json:"text"`
}

// FolderEntry 是目录浏览接口的一行。
type FolderEntry struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // dir | file
}

// Folder 是目录浏览接口的响应。
type Folder struct {
	Path    string        `json:"path"`
	Parent  string        `json:"parent,omitempty"`
	Entries []FolderEntry `json:"entries"`
}

// 键位集合（与 afkterm 对齐的转义序列在 shell 插件里定义）。
var Keys = []string{"enter", "tab", "shift-tab", "escape", "ctrl-c", "ctrl-d", "up", "down", "left", "right"}
