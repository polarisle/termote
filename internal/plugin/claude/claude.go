// Package claude 是 Claude Code 会话的插件：transcript 聊天视图 + 权限菜单按钮。
package claude

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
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
	"ctrl-c": "\x03", "ctrl-d": "\x04", "ctrl-u": "\x15",
	"up": "\x1b[A", "down": "\x1b[B", "right": "\x1b[C", "left": "\x1b[D",
	"1": "1", "2": "2", "3": "3", "4": "4", "5": "5",
	"6": "6", "7": "7", "8": "8", "9": "9",
}

type parsedCache struct {
	version string
	msgs    []contract.ChatMessage
	ctx     *contract.ContextUse
	model   string
	tasks   []contract.BackgroundTask
}

type Plugin struct {
	API *itermapi.Client

	cacheMu sync.Mutex
	cache   map[string]parsedCache // transcript 路径 → 解析缓存

	modeMu sync.Mutex
	modes  map[string]string // 会话 → 最后解析到的模式（状态行被盖住时沿用）
}

func New(api *itermapi.Client) *Plugin {
	return &Plugin{API: api, cache: map[string]parsedCache{}, modes: map[string]string{}}
}

func (p *Plugin) ID() string { return "claude-code" }

// bindAgentOutputs 给 agent 任务接上实时输出文件（运行中可流式读，完成后可回看）。
// agent 的输出在 /private/tmp/claude-*/<项目目录>/<会话>/tasks/<id>.output
// （JSONL transcript）；按"首条 user 消息包含任务描述"匹配，匹配不上时
// 退而取最新的未绑定 agent 文件。
func bindAgentOutputs(transcriptPath string, tasks []contract.BackgroundTask) {
	var pending []*contract.BackgroundTask
	for i := range tasks {
		if tasks[i].Kind == "agent" && tasks[i].OutputPath == "" {
			pending = append(pending, &tasks[i])
		}
	}
	if len(pending) == 0 {
		return
	}
	dir := filepath.Dir(transcriptPath)
	project := filepath.Base(dir)
	sid := strings.TrimSuffix(filepath.Base(transcriptPath), ".jsonl")
	matches, _ := filepath.Glob("/private/tmp/claude-*/" + project + "/" + sid + "/tasks/*.output")
	type candidate struct {
		path string
		desc string
		mod  time.Time
	}
	var cands []candidate
	for _, m := range matches {
		info, err := os.Stat(m)
		if err != nil {
			continue
		}
		desc := firstUserSummary(m)
		if desc != "" {
			cands = append(cands, candidate{path: m, desc: desc, mod: info.ModTime()})
		}
	}
	for _, c := range cands {
		for _, t := range pending {
			if t.OutputPath != "" {
				continue
			}
			name := t.Name
			if len(name) > 60 {
				name = name[:60]
			}
			if strings.Contains(c.desc, name) || strings.Contains(name, c.desc) {
				t.OutputPath = c.path
			}
		}
	}
	// 没匹配上的：最新的文件给最新的待绑定任务。
	sort.Slice(cands, func(i, j int) bool { return cands[i].mod.Before(cands[j].mod) })
	for _, t := range pending {
		if t.OutputPath != "" {
			continue
		}
		for i := len(cands) - 1; i >= 0; i-- {
			c := cands[i]
			claimed := false
			for _, o := range pending {
				if o.OutputPath == c.path {
					claimed = true
					break
				}
			}
			if !claimed {
				t.OutputPath = c.path
				break
			}
		}
	}
}

// firstUserSummary 读 agent JSONL 的首条 user 文本（即任务描述）。
func firstUserSummary(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	scanner := bufio.NewScanner(io.LimitReader(f, 256*1024))
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 || line[0] != '{' {
			return "" // 不是 agent JSONL（是 shell 输出）
		}
		var r struct {
			Type    string `json:"type"`
			Message *struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		if json.Unmarshal(line, &r) != nil || r.Type != "user" || r.Message == nil {
			continue
		}
		var s string
		if json.Unmarshal(r.Message.Content, &s) == nil {
			return s
		}
		var blocks []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if json.Unmarshal(r.Message.Content, &blocks) == nil {
			for _, b := range blocks {
				if b.Type == "text" && b.Text != "" {
					return b.Text
				}
			}
		}
		return ""
	}
	return ""
}

// WatchTarget 返回该会话的 transcript 路径（live hub 用 fsnotify 监听它，
// 文件一变就刷新聊天视图，比等屏幕重绘更快）。带超时防 ps 挂起拖死 tick。
func (p *Plugin) WatchTarget(s *plugin.SessionInfo) (string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	proc, err := ForegroundClaude(ctx, s.TTY)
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
		if prompt == nil {
			// 信任对话：转成按钮卡片（新会话首次进文件夹时出现）。
			prompt = TrustDialog(screen)
		}
	}
	working := Working(screen)
	// 模式粘性：菜单/工作状态盖住状态行时解析不到，沿用上次结果。
	mode := Mode(screen)
	if mode != "" {
		p.modeMu.Lock()
		p.modes[s.ID] = mode
		p.modeMu.Unlock()
	} else {
		p.modeMu.Lock()
		mode = p.modes[s.ID]
		p.modeMu.Unlock()
	}
	menu := Menu(screen)
	shells, agents := TaskCounts(screen)

	chat := &contract.ChatView{
		Source:   "screen",
		Working:  working,
		Mode:     mode,
		Prompt:   prompt,
		Question: question,
		Menu:     menu,
		Shells:   shells,
		Agents:   agents,
		Messages: []contract.ChatMessage{},
		Notice:   "未找到该会话的 Claude 记录，仅显示终端状态。",
	}
	if working {
		chat.Work = WorkStatus(screen)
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
					cached = parsedCache{
						version: version, msgs: ParseMessages(text, sessionID),
						ctx: ctx, model: model, tasks: ParseTasks(text, sessionID),
					}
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
				chat.Tasks = cached.tasks
				bindAgentOutputs(path, chat.Tasks)
				if len(cached.msgs) >= maxMessages {
					chat.Notice = "仅显示最近的对话历史。"
				}
			}
		}
	}

	// 新会话还没有 transcript 记录时，模型从 CC 配置的默认模型兜底。
	if chat.Model == "" {
		if home, err := os.UserHomeDir(); err == nil {
			chat.Model = DefaultModel(home, s.CWD)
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
	items = append(items, key("esc", "esc", "escape"))
	// ^C 强制中断：esc 不动时兜底；连按两次会退出 CC。
	items = append(items, key("ctrl-c", "^C", "ctrl-c"))
	// ↑/↓ 常驻（CC 输入历史 / 菜单导航），SVG 图标。
	items = append(items,
		contract.ToolbarItem{ID: "up", Label: "上", Icon: "up", Action: &contract.Action{Kind: "key", SessionID: s.ID, Key: "up"}},
		contract.ToolbarItem{ID: "down", Label: "下", Icon: "down", Action: &contract.Action{Kind: "key", SessionID: s.ID, Key: "down"}},
	)
	if menu && question == nil && prompt == nil {
		items = append(items, key("enter", "⏎", "enter"))
	}
	// composer 行内按钮：常用命令。
	modeDetail := "切换权限模式"
	if mode != "" {
		modeDetail = "当前：" + mode // 当前模式（粘性），点击即切换
	}
	items = append(items, contract.ToolbarItem{
		ID: "cmds", Label: "CC", Placement: "composer",
		Menu: []contract.ToolbarItem{
			{
				ID: "rewind", Label: "esc esc", Detail: "回到历史对话，从过去分叉",
				Opens: "rewind-picker",
			},
			{
				ID: "clear", Label: "/clear", Detail: "清空上下文，重新开始",
				Action: &contract.Action{Kind: "send", SessionID: s.ID, Text: "/clear"},
			},
			{
				ID: "model", Label: "/model", Detail: "切换模型",
				Action: &contract.Action{Kind: "send", SessionID: s.ID, Text: "/model"},
			},
			{
				ID: "mode", Label: "切换模式", Detail: modeDetail, KeepOpen: true,
				Action: &contract.Action{Kind: "key", SessionID: s.ID, Key: "shift-tab"},
			},
		},
	})
	return items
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
		// ^U 先清输入框（行编辑代理可能已同步过内容，直接粘贴会叠加），
		// 括号粘贴，Enter 稍后单独发送（同一批到达会被当作粘贴的一部分）。
		if err := p.API.SendText(ctx, s.ID, "\x15"); err != nil {
			return err
		}
		if err := p.API.SendText(ctx, s.ID, "\x1b[200~"+full+"\x1b[201~"); err != nil {
			return err
		}
		if a.Enter == nil || *a.Enter {
			time.Sleep(pasteSettle)
			return p.API.SendText(ctx, s.ID, "\r")
		}
		return nil
	case "rewind-to":
		// 打开 rewind 菜单（双 esc），在列表中定位到目标消息并确认。
		target := normalizeText(a.Text)
		if len(target) < 8 {
			return fmt.Errorf("目标消息太短")
		}
		key24 := target
		if len(key24) > 24 {
			key24 = key24[:24]
		}
		if err := p.API.SendText(ctx, s.ID, "\x1b"); err != nil {
			return err
		}
		time.Sleep(200 * time.Millisecond)
		if err := p.API.SendText(ctx, s.ID, "\x1b"); err != nil {
			return err
		}
		time.Sleep(400 * time.Millisecond)
		for attempt := 0; attempt < 3; attempt++ {
			screen, err := p.API.Screen(ctx, s.ID, 40)
			if err != nil {
				return err
			}
			lines := strings.Split(ScreenText(screen), "\n")
			cursor, targetLine := -1, -1
			for i, l := range lines {
				if strings.Contains(l, "❯") {
					cursor = i
				}
				if targetLine < 0 && strings.Contains(normalizeText(l), key24) {
					targetLine = i
				}
			}
			if cursor < 0 || targetLine < 0 {
				return fmt.Errorf("回退菜单里没找到这条消息，请在终端视图手动选择")
			}
			if cursor == targetLine {
				if err := p.API.SendText(ctx, s.ID, "\r"); err != nil {
					return err
				}
				// 选中消息后 CC 可能追问处理方式（仅对话 / 连代码），
				// 按用户选择按数字键；没有追问则恢复对话本身就是默认。
				time.Sleep(500 * time.Millisecond)
				after, err := p.API.Screen(ctx, s.ID, 30)
				if err == nil {
					lower := strings.ToLower(ScreenText(after))
					if strings.Contains(lower, "conversation") && (strings.Contains(lower, "code") || strings.Contains(lower, "changes")) {
						digit := "1"
						if a.Mode == "code" {
							digit = "2"
						}
						// 选项编号以屏幕为准：含 code 字样的那项是几就按几。
						for _, l := range strings.Split(lower, "\n") {
							if strings.Contains(l, "code") || strings.Contains(l, "changes") {
								if m := regexp.MustCompile(`(\d)[.)]`).FindStringSubmatch(l); m != nil {
									digit = m[1]
									break
								}
							}
						}
						return p.API.SendText(ctx, s.ID, digit)
					}
				}
				return nil
			}
			delta := targetLine - cursor
			arrow := "\x1b[A"
			if delta > 0 {
				arrow = "\x1b[B"
			}
			if err := p.API.SendText(ctx, s.ID, strings.Repeat(arrow, delta)); err != nil {
				return err
			}
			time.Sleep(250 * time.Millisecond)
		}
		return fmt.Errorf("定位失败，请在终端视图手动选择")
	case "key":
		seq, ok := keySeqs[a.Key]
		if !ok {
			return fmt.Errorf("unsupported key %q", a.Key)
		}
		return p.API.SendText(ctx, s.ID, seq)
	case "claude-option":
		// 信任对话的按钮：光标移到目标选项再确认，顺序以屏幕为准。
		if a.Key == "yes" || a.Key == "no" {
			return answerTrust(ctx, &terminal{api: p.API, sessionID: s.ID}, a.Key)
		}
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

// ── 行编辑代理：Claude Code 输入框的 ↑/↓ 历史（Tab 原样转发）──────────────

// LineOp 把 web 输入框内容同步到 CC 的输入框（^U 清行 → 括号粘贴），
// 执行一次行编辑键，再从屏幕的 "❯" 输入行读回。
func (p *Plugin) LineOp(ctx context.Context, s *plugin.SessionInfo, text, op string) (line string, tail []string, err error) {
	var key string
	switch op {
	case "tab":
		key = "\t"
	case "up":
		key = "\x1b[A"
	case "down":
		key = "\x1b[B"
	default:
		return "", nil, fmt.Errorf("unsupported line op %q", op)
	}
	// 信任对话在等确认：行编辑无意义，提示用户先处理。
	if probe, err := p.API.Screen(ctx, s.ID, 30); err == nil && TrustDialog(ScreenText(probe)) != nil {
		return "", nil, fmt.Errorf("Claude 在等信任确认，请在聊天视图点 Yes/No")
	}
	if err := p.API.SendText(ctx, s.ID, "\x15"); err != nil {
		return "", nil, err
	}
	if text != "" {
		if err := p.API.SendText(ctx, s.ID, "\x1b[200~"+text+"\x1b[201~"); err != nil {
			return "", nil, err
		}
		time.Sleep(80 * time.Millisecond)
	}
	if err := p.API.SendText(ctx, s.ID, key); err != nil {
		return "", nil, err
	}
	time.Sleep(250 * time.Millisecond)
	screen, err := p.API.Screen(ctx, s.ID, 30)
	if err != nil {
		return "", nil, err
	}
	line, tail = parseCCInputLine(ScreenText(screen))
	return line, tail, nil
}

// parseCCInputLine 取屏幕底部 "❯" 输入行的内容与其上方几行。
func parseCCInputLine(screen string) (line string, tail []string) {
	lines := strings.Split(screen, "\n")
	idx := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if strings.Contains(lines[i], "❯") {
			idx = i
			break
		}
	}
	if idx < 0 {
		return "", nil
	}
	l := lines[idx]
	if i := strings.LastIndex(l, "❯"); i >= 0 {
		l = l[i+len("❯"):]
	}
	line = strings.TrimLeft(l, "\u00a0 \t")
	if idx > 0 {
		n := 4
		if idx < n {
			n = idx
		}
		for _, x := range lines[idx-n : idx] {
			if strings.TrimSpace(x) != "" {
				tail = append(tail, x)
			}
		}
	}
	return line, tail
}

// normalizeText 压缩空白并去装饰，供屏幕行与目标消息对齐匹配。
func normalizeText(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return strings.Trim(s, "❯›>│┃|─━ ")
}
