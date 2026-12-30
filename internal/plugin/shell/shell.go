// Package shell 是普通 shell 会话（zsh/bash/…）的插件，也是检测链的兜底。
//
// 它提供：terminal 呈现、屏幕目录 linkify（点击 ls 输出里的目录名即 cd）、
// 跳转目录按钮、常用键工具条。
package shell

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"termote/internal/contract"
	"termote/internal/itermapi"
	"termote/internal/plugin"
	"termote/internal/termstyle"
)

const (
	screenLines  = 600       // 屏幕加滚动回看取多少行
	maxText      = 64000     // 屏幕文本上限，与 afkterm 一致
	maxDirLinks  = 60        // linkify 上限
	linkScanLine = 200       // 只扫描屏幕末尾若干行
	maxPasteText = 64 * 1024 // 粘贴内容上限
)

// keySeqs 与 afkterm 的键映射一致。
var keySeqs = map[string]string{
	"enter":     "\r",
	"tab":       "\t",
	"shift-tab": "\x1b[Z",
	"escape":    "\x1b",
	"ctrl-c":    "\x03",
	"ctrl-u":    "\x15",
	"ctrl-d":    "\x04",
	"up":        "\x1b[A",
	"down":      "\x1b[B",
	"right":     "\x1b[C",
	"left":      "\x1b[D",
	"space":     " ",
	"backspace": "\x7f",
	"1":         "1", "2": "2", "3": "3", "4": "4", "5": "5",
	"6": "6", "7": "7", "8": "8", "9": "9",
}

var tokenRe = regexp.MustCompile(`(^|\s)([^\s]{2,})`)

// pathTokenRe 限定“像一个路径段”的 token：字母/数字/中文等 + 少数安全符号，
// 排除 URL（://）、TUI 装饰符（❯ │ ⏵）等。
var pathTokenRe = regexp.MustCompile(`^[\p{L}\p{N}._~+=@-]+(/[\p{L}\p{N}._~+=@-]+)*$`)

type Plugin struct {
	API *itermapi.Client
}

func New(api *itermapi.Client) *Plugin { return &Plugin{API: api} }

func (p *Plugin) ID() string { return "shell" }

// Claim 永远认领：shell 是兜底插件。
func (p *Plugin) Claim(*plugin.SessionInfo) bool { return true }

func (p *Plugin) View(ctx context.Context, s *plugin.SessionInfo) (*contract.LiveViewData, error) {
	styled, numAbove, err := p.API.StyledScreen(ctx, s.ID, screenLines)
	if err != nil {
		return nil, err
	}
	lines := termstyle.Render(styled)
	text := termstyle.Text(lines)
	truncated := false
	if len(text) > maxText {
		text = text[len(text)-maxText:]
		truncated = true
	}
	view := &contract.LiveViewData{
		Plugin: p.ID(),
		Views:  []string{"terminal"},
		View:   "terminal",
		Terminal: &contract.TerminalView{
			Text:      text,
			Truncated: truncated,
			Links:     dirLinks(text, s.CWD),
			Lines:     lines,
			NumAbove:  numAbove,
		},
		Toolbar: p.toolbar(s),
	}
	return view, nil
}

func (p *Plugin) toolbar(s *plugin.SessionInfo) []contract.ToolbarItem {
	key := func(id, label, key string) contract.ToolbarItem {
		return contract.ToolbarItem{
			ID: id, Label: label,
			Action: &contract.Action{Kind: "key", SessionID: s.ID, Key: key},
		}
	}
	arrow := func(id, key string) contract.ToolbarItem {
		return contract.ToolbarItem{
			ID: id, Label: id, Icon: id,
			Action: &contract.Action{Kind: "key", SessionID: s.ID, Key: key},
		}
	}
	return []contract.ToolbarItem{
		// composer 行内按钮：常用操作（菜单形式，跳转目录/回看是其中两项）。
		{ID: "shell", Label: "shell", Placement: "composer",
			Menu: []contract.ToolbarItem{
				{ID: "cd", Label: "cd", Detail: "跳转到指定目录", Opens: "dir-browser"},
				{ID: "scrollback", Label: "回看", Detail: "滚动缓冲浏览器（带颜色）", Opens: "scrollback"},
			},
		},
		key("esc", "esc", "escape"),
		key("ctrl-c", "^C", "ctrl-c"),
		arrow("up", "up"),
		arrow("down", "down"),
		arrow("left", "left"),
		arrow("right", "right"),
		key("enter", "⏎", "enter"),
		key("tab", "tab", "tab"),
		key("space", "space", "space"),
		key("backspace", "⌫", "backspace"),
		{ID: "paste", Label: "粘贴", Action: &contract.Action{Kind: "paste", SessionID: s.ID}},
	}
}

func (p *Plugin) Exec(ctx context.Context, s *plugin.SessionInfo, a contract.Action) error {
	switch a.Kind {
	case "send":
		text := a.Text
		if a.Enter == nil || *a.Enter {
			text += "\r"
		}
		// 先清行（^U）：行内可能已有 Tab 补全同步过去的内容，
		// 直接粘贴会叠加；清行让发送幂等。
		return p.API.SendText(ctx, s.ID, "\x15"+text)
	case "key":
		seq, ok := keySeqs[a.Key]
		if !ok {
			return fmt.Errorf("unsupported key %q", a.Key)
		}
		// ↑/↓ 发送后读屏自检：esc esc 打断 CC 退出时第二个 esc 会残留成
		// 孤儿 ESC，zsh 把它当 pending meta，吞掉下一个转义序列的首字节
		// （方向键变成字面 [A 插入）。检测到就清行重发一次。
		if a.Key == "up" || a.Key == "down" {
			if err := p.API.SendText(ctx, s.ID, seq); err != nil {
				return err
			}
			time.Sleep(150 * time.Millisecond)
			if screen, err := p.API.Screen(ctx, s.ID, 10); err == nil {
				if line, _ := parseCommandLine(screen); strings.HasSuffix(line, seq[1:]) {
					_ = p.API.SendText(ctx, s.ID, "\x15")
					time.Sleep(60 * time.Millisecond)
					return p.API.SendText(ctx, s.ID, seq)
				}
			}
			return nil
		}
		return p.API.SendText(ctx, s.ID, seq)
	case "cd":
		path, err := resolveDir(a.Path)
		if err != nil {
			return err
		}
		return p.API.SendText(ctx, s.ID, "cd "+shellQuote(path)+"\r")
	case "paste":
		out, err := exec.CommandContext(ctx, "/usr/bin/pbpaste", "-Prefer", "txt").Output()
		if err != nil {
			return err
		}
		text := strings.TrimRight(string(out), "\n")
		if text == "" {
			return fmt.Errorf("剪贴板是空的")
		}
		if len(text) > maxPasteText {
			return fmt.Errorf("剪贴板内容超过 %d KB", maxPasteText/1024)
		}
		// 括号粘贴：字面插入到光标处，多行/特殊字符不会被 shell 即时执行。
		return p.API.SendText(ctx, s.ID, "\x1b[200~"+text+"\x1b[201~")
	default:
		return fmt.Errorf("shell plugin: unsupported action %q", a.Kind)
	}
}

// dirLinks 从屏幕文本里找出“看起来是目录”的词，解析成绝对路径。
// ls 输出、prompt 路径、命令行参数里的相对目录都能命中。
func dirLinks(text string, cwd string) []contract.DirLink {
	if cwd == "" || !strings.HasPrefix(cwd, "/") {
		return nil
	}
	lines := strings.Split(text, "\n")
	if len(lines) > linkScanLine {
		lines = lines[len(lines)-linkScanLine:]
	}
	found := map[string]string{}
	for _, line := range lines {
		for _, m := range tokenRe.FindAllStringSubmatch(line, -1) {
			if len(found) >= maxDirLinks {
				break
			}
			raw := m[2]
			tok := strings.TrimSuffix(raw, "/")
			if _, done := found[tok]; done {
				continue
			}
			if tok == "." || tok == ".." || tok == "" || tok == "/" || strings.HasPrefix(tok, "-") {
				continue
			}
			if !pathTokenRe.MatchString(tok) {
				continue
			}
			path := tok
			if !strings.HasPrefix(path, "/") {
				if strings.HasPrefix(path, "~") {
					home := homeDir()
					if home == "" {
						continue
					}
					path = filepath.Join(home, strings.TrimPrefix(path, "~"))
				} else {
					path = filepath.Join(cwd, path)
				}
			}
			if info, err := os.Stat(path); err == nil && info.IsDir() {
				found[tok] = path
			}
		}
	}
	out := make([]contract.DirLink, 0, len(found))
	for tok, path := range found {
		out = append(out, contract.DirLink{Text: tok, Path: path})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Text < out[j].Text })
	return out
}

func homeDir() string {
	if h, err := os.UserHomeDir(); err == nil {
		return h
	}
	if u, err := user.Current(); err == nil {
		return u.HomeDir
	}
	return ""
}

func resolveDir(path string) (string, error) {
	if path == "" {
		return "", fmt.Errorf("empty path")
	}
	if strings.HasPrefix(path, "~") {
		home := homeDir()
		if home == "" {
			return "", fmt.Errorf("cannot expand ~")
		}
		path = filepath.Join(home, strings.TrimPrefix(path, "~"))
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("not a directory: %s", abs)
	}
	return abs, nil
}

func shellQuote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// ── 行编辑代理：让真实 shell 做补全/历史 ────────────────────────────────────

var promptTailChars = []string{"❯", "➜", "✗", "%", "$", "#"}

// LineOp 把 web 输入框的当前内容同步到真实命令行，执行一次行编辑键
// （Tab 补全 / ↑↓ 历史），再把屏幕上的当前行读回来。
// shell 是唯一的补全引擎，web 输入框只是它的代理。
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
	// 清行 → 同步输入框内容 → 按键。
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
	// 等补全/历史回显（zsh 补全菜单绘制需要一点时间）。
	time.Sleep(250 * time.Millisecond)
	screen, err := p.API.Screen(ctx, s.ID, 30)
	if err != nil {
		return "", nil, err
	}
	line, tail = parseCommandLine(screen)
	// 提示符路径装饰剥离需要会话 cwd。
	if strings.HasPrefix(line, "~") {
		line = strings.TrimSpace(line[1:])
	} else if s != nil && s.CWD != "" && strings.HasPrefix(line, s.CWD) {
		line = strings.TrimSpace(line[len(s.CWD):])
	}
	return line, tail, nil
}

// parseCommandLine 从屏幕取"提示符所在的命令行"与其上方几行（补全菜单等）。
func parseCommandLine(screen string) (line string, tail []string) {
	lines := strings.Split(screen, "\n")
	end := len(lines) - 1
	for end >= 0 && strings.TrimSpace(lines[end]) == "" {
		end--
	}
	if end < 0 {
		return "", nil
	}
	cmd := lines[end]
	cut, cutLen := -1, 0
	for _, ch := range promptTailChars {
		if i := strings.LastIndex(cmd, ch); i > cut {
			cut, cutLen = i, len(ch)
		}
	}
	if cut >= 0 {
		cmd = cmd[cut+cutLen:]
	}
	line = strings.TrimSpace(cmd)
	if end > 0 {
		n := 5
		if end < n {
			n = end
		}
		for _, l := range lines[end-n : end] {
			if trimmed := strings.TrimSpace(l); trimmed != "" {
				tail = append(tail, l)
			}
		}
	}
	return line, tail
}
