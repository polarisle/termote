// Package shell 是普通 shell 会话（zsh/bash/…）的插件，也是检测链的兜底。
//
// 它提供：terminal 呈现、屏幕目录 linkify（点击 ls 输出里的目录名即 cd）、
// 跳转目录按钮、常用键工具条。
package shell

import (
	"context"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"termote/internal/contract"
	"termote/internal/itermapi"
	"termote/internal/plugin"
)

const (
	screenLines  = 600    // 屏幕加滚动回看取多少行
	maxText      = 64000  // 屏幕文本上限，与 afkterm 一致
	maxDirLinks  = 60     // linkify 上限
	linkScanLine = 200    // 只扫描屏幕末尾若干行
)

// keySeqs 与 afkterm 的键映射一致。
var keySeqs = map[string]string{
	"enter":     "\r",
	"tab":       "\t",
	"shift-tab": "\x1b[Z",
	"escape":    "\x1b",
	"ctrl-c":    "\x03",
	"ctrl-d":    "\x04",
	"up":        "\x1b[A",
	"down":      "\x1b[B",
	"right":     "\x1b[C",
	"left":      "\x1b[D",
	"1": "1", "2": "2", "3": "3", "4": "4", "5": "5",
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
	text, err := p.API.Screen(ctx, s.ID, screenLines)
	if err != nil {
		return nil, err
	}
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
	return []contract.ToolbarItem{
		// composer 行内按钮：常用操作（菜单形式，跳转目录是其中一项）。
		{ID: "shell", Label: "shell", Placement: "composer",
			Menu: []contract.ToolbarItem{
				{ID: "cd", Label: "cd", Detail: "跳转到指定目录", Opens: "dir-browser"},
			},
		},
		key("esc", "esc", "escape"),
		key("ctrl-c", "^C", "ctrl-c"),
		key("up", "↑", "up"),
		key("down", "↓", "down"),
		key("enter", "⏎", "enter"),
	}
}

func (p *Plugin) Exec(ctx context.Context, s *plugin.SessionInfo, a contract.Action) error {
	switch a.Kind {
	case "send":
		text := a.Text
		if a.Enter == nil || *a.Enter {
			text += "\r"
		}
		return p.API.SendText(ctx, s.ID, text)
	case "key":
		seq, ok := keySeqs[a.Key]
		if !ok {
			return fmt.Errorf("unsupported key %q", a.Key)
		}
		return p.API.SendText(ctx, s.ID, seq)
	case "cd":
		path, err := resolveDir(a.Path)
		if err != nil {
			return err
		}
		if !allowedDir(path) {
			return fmt.Errorf("refusing to cd outside home or /tmp")
		}
		return p.API.SendText(ctx, s.ID, "cd "+shellQuote(path)+"\r")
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

// allowedDir 限制 cd 目标在家目录或 /tmp 内（与目录浏览接口同一口径）。
func allowedDir(path string) bool {
	home := homeDir()
	if home != "" && within(path, home) {
		return true
	}
	return within(path, "/tmp") || within(path, "/private/tmp") || within(path, "/var/folders")
}

func within(path, root string) bool {
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, "../")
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
