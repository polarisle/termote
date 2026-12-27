// Package claude 是 Claude Code 会话的插件：transcript 聊天视图 + 权限菜单按钮。
package claude

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"termote/internal/attach"
	"termote/internal/contract"
	"termote/internal/itermapi"
	"termote/internal/plugin"
)

const (
	screenLines = 600
	// pasteSettle：Claude 的输入框会把同一批到达的 Enter 当作粘贴的一部分，
	// 所以 Enter 必须在粘贴之后单独发送（afkterm paste.ts）。
	pasteSettle = 150 * time.Millisecond
	// optionSettle：发数字键后等屏幕刷新再确认。
	optionSettle = 300 * time.Millisecond
)

var keySeqs = map[string]string{
	"enter": "\r", "tab": "\t", "shift-tab": "\x1b[Z", "escape": "\x1b",
	"ctrl-c": "\x03", "ctrl-d": "\x04",
	"up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D",
	"1": "1", "2": "2", "3": "3", "4": "4", "5": "5",
	"6": "6", "7": "7", "8": "8", "9": "9",
}

// sendNowSeq 是 kitty 键盘协议的 ctrl+enter（Claude 的“立即发送”）。
const sendNowSeq = "\x1b[13;5u"

type parsedCache struct {
	version string
	msgs    []contract.ChatMessage
	ctx     *contract.ContextUse
	model   string
}

type Plugin struct {
	API *itermapi.Client

	cacheMu sync.Mutex
	cache   map[string]parsedCache // transcript 路径 → 解析缓存
}

func New(api *itermapi.Client) *Plugin {
	return &Plugin{API: api, cache: map[string]parsedCache{}}
}

func (p *Plugin) ID() string { return "claude-code" }

// WatchTarget 返回该会话的 transcript 路径（live hub 用 fsnotify 监听它，
// 文件一变就刷新聊天视图，比等屏幕重绘更快）。
func (p *Plugin) WatchTarget(s *plugin.SessionInfo) (string, bool) {
	proc, err := ForegroundClaude(context.Background(), s.TTY)
	if err != nil || proc == nil {
		return "", false
	}
	path, _, ok := Locate(proc)
	return path, ok
}

// Claim 认领前台进程是 claude 的会话。
func (p *Plugin) Claim(s *plugin.SessionInfo) bool {
	return s.JobName == "claude" || strings.HasSuffix(s.Name, "(claude)")
}

func (p *Plugin) View(ctx context.Context, s *plugin.SessionInfo) (*contract.LiveViewData, error) {
	raw, err := p.API.Screen(ctx, s.ID, screenLines)
	if err != nil {
		return nil, err
	}
	screen := ScreenText(raw)
	question := ParseQuestion(screen)
	var prompt *contract.ChatPrompt
	if question == nil {
		prompt = LivePrompt(screen)
	}
	working := Working(screen)
	mode := Mode(screen)
	menu := Menu(screen)

	chat := &contract.ChatView{
		Source:   "screen",
		Working:  working,
		Mode:     mode,
		Prompt:   prompt,
		Question: question,
		Menu:     menu,
		Messages: []contract.ChatMessage{},
		Notice:   "未找到该会话的 Claude 记录，仅显示终端状态。",
	}

	if proc, err := ForegroundClaude(ctx, s.TTY); err == nil && proc != nil {
		if path, sessionID, ok := Locate(proc); ok {
			text, version, partial, err := TailTranscript(path)
			if err == nil {
				chat.Source = "transcript"
				chat.Notice = ""
				if partial {
					chat.Notice = "仅显示最近的对话历史。"
				}
				p.cacheMu.Lock()
				cached, hit := p.cache[path]
				if !hit || cached.version != version {
					ctx, model := ParseContext(text, sessionID)
					cached = parsedCache{version: version, msgs: ParseMessages(text, sessionID), ctx: ctx, model: model}
					delete(p.cache, path)
					p.cache[path] = cached
					if len(p.cache) > 32 {
						for k := range p.cache {
							delete(p.cache, k)
							break
						}
					}
				}
				p.cacheMu.Unlock()
				chat.Messages = cached.msgs
				chat.Context = cached.ctx
				chat.Model = cached.model
				if len(cached.msgs) >= maxMessages {
					chat.Notice = "仅显示最近的对话历史。"
				}
			}
		}
	}

	view := &contract.LiveViewData{
		Plugin:   p.ID(),
		Views:    []string{"chat", "terminal"},
		View:     "chat",
		Chat:     chat,
		Terminal: &contract.TerminalView{Text: screen},
	}
	view.Toolbar = p.toolbar(s, mode, working, question, prompt, menu)
	return view, nil
}

func (p *Plugin) toolbar(s *plugin.SessionInfo, mode string, working bool, question *contract.Question, prompt *contract.ChatPrompt, menu bool) []contract.ToolbarItem {
	key := func(id, label, k string) contract.ToolbarItem {
		return contract.ToolbarItem{ID: id, Label: label, Action: &contract.Action{Kind: "key", SessionID: s.ID, Key: k}}
	}
	var items []contract.ToolbarItem
	if mode != "" {
		items = append(items, contract.ToolbarItem{
			ID: "mode", Label: modeLabel(mode),
			Action: &contract.Action{Kind: "key", SessionID: s.ID, Key: "shift-tab"},
		})
	}
	if working {
		items = append(items, contract.ToolbarItem{
			ID: "stop", Label: "⏹ 停止",
			Action: &contract.Action{Kind: "key", SessionID: s.ID, Key: "escape"},
		})
	}
	items = append(items, key("esc", "esc", "escape"))
	if menu && question == nil && prompt == nil {
		items = append(items, key("up", "↑", "up"), key("down", "↓", "down"), key("enter", "⏎", "enter"))
	}
	return items
}

func modeLabel(mode string) string {
	switch mode {
	case "default":
		return "默认模式"
	case "accept edits", "accept edits on":
		return "接受编辑"
	case "plan mode", "plan":
		return "计划模式"
	case "bypass permissions", "bypass permissions on":
		return "跳过确认"
	}
	return mode
}

// answering 序列化每个会话的问答（每步都要读屏幕定位光标，不能并发）。
var answering sync.Map // sessionID → *sync.Mutex

func (p *Plugin) Exec(ctx context.Context, s *plugin.SessionInfo, a contract.Action) error {
	switch a.Kind {
	case "send":
		text := a.Text
		// 附件转成本地路径贴进消息（Claude 按路径读取）。
		var parts []string
		if text != "" {
			parts = append(parts, text)
		}
		for _, f := range a.Files {
			parts = append(parts, "Attached file: "+attach.Path(s.ID, attach.Upload{UploadID: f.UploadID, Name: f.Name}))
		}
		full := strings.Join(parts, "\n")
		if full == "" || len(full) > 16000 || strings.ContainsAny(full, "\x00\x1b") {
			return fmt.Errorf("消息内容不合法")
		}
		// 括号粘贴，Enter 稍后单独发送（同一批到达会被当作粘贴的一部分）。
		if err := p.API.SendText(ctx, s.ID, "\x1b[200~"+full+"\x1b[201~"); err != nil {
			return err
		}
		if a.Enter == nil || *a.Enter {
			time.Sleep(pasteSettle)
			return p.API.SendText(ctx, s.ID, "\r")
		}
		return nil
	case "send-now":
		full := a.Text
		for _, f := range a.Files {
			if full != "" {
				full += "\n"
			}
			full += "Attached file: " + attach.Path(s.ID, attach.Upload{UploadID: f.UploadID, Name: f.Name})
		}
		if full == "" || strings.ContainsAny(full, "\x00\x1b") {
			return fmt.Errorf("消息内容不合法")
		}
		if err := p.API.SendText(ctx, s.ID, "\x1b[200~"+full+"\x1b[201~"); err != nil {
			return err
		}
		time.Sleep(pasteSettle)
		return p.API.SendText(ctx, s.ID, sendNowSeq)
	case "key":
		seq, ok := keySeqs[a.Key]
		if !ok {
			return fmt.Errorf("unsupported key %q", a.Key)
		}
		return p.API.SendText(ctx, s.ID, seq)
	case "claude-option":
		// 发数字键选中选项；等屏幕刷新后确认已选中才补 Enter，
		// 确认不了就停在选中状态（工具条的 ⏎ 可手动确认）。
		digit := a.Key
		if len(digit) != 1 || digit < "1" || digit > "9" {
			return fmt.Errorf("bad option key")
		}
		if err := p.API.SendText(ctx, s.ID, digit); err != nil {
			return err
		}
		time.Sleep(optionSettle)
		screen := ScreenText(mustScreen(p, ctx, s.ID))
		prompt := LivePrompt(screen)
		if prompt == nil {
			return nil // 菜单已关闭：数字键直接生效
		}
		for _, o := range prompt.Options {
			if o.Key == digit && o.Selected {
				return p.API.SendText(ctx, s.ID, "\r")
			}
		}
		return nil
	case "question":
		if a.Answer == nil {
			return fmt.Errorf("question: missing answer")
		}
		mu, _ := answering.LoadOrStore(s.ID, &sync.Mutex{})
		mu.(*sync.Mutex).Lock()
		defer mu.(*sync.Mutex).Unlock()
		t := &terminal{api: p.API, sessionID: s.ID}
		return AnswerQuestion(ctx, t, a.Prompt, *a.Answer)
	default:
		return fmt.Errorf("claude plugin: unsupported action %q", a.Kind)
	}
}

func mustScreen(p *Plugin, ctx context.Context, sessionID string) string {
	text, err := p.API.Screen(ctx, sessionID, screenLines)
	if err != nil {
		return ""
	}
	return text
}
