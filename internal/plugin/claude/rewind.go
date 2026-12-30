// rewind.go：双 esc 回退菜单的解析与自动定位（rewind-to 动作的实现）。
//
// CC 2.1 的回退列表（esc esc 打开，按条目上下移动）：
//
//	Rewind
//
//	Restore the code and/or conversation to the point before…
//
//	    消息文本
//	    No code changes          （或 diffstat：file +1）
//	  ❯ (current)
//
//	↑/↓ to navigate · enter to continue · esc to cancel
//
// 按 enter 后是追问菜单（数字选项）：无代码改动时 1. Restore conversation /
// 2-3. Summarize / 4. Never mind；有改动时 1. Restore code and conversation /
// 2. Restore conversation / 3. Restore code / 4-5. Summarize。
// 两个菜单的文案随版本变过，这里全部按屏幕动态解析，不做硬编码编号。
package claude

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"

	"termote/internal/contract"
	"termote/internal/plugin"
)

// 列表标题与追问标题用宽松子串匹配（标题可能被窄终端折行）。
var (
	rewindListRe   = regexp.MustCompile(`(?i)Restore the code`)
	rewindFollowRe = regexp.MustCompile(`(?i)Restore to the point before`)
	// rewindSubRe 匹配条目副行："No code changes" 或 diffstat（file +1 / -2）。
	rewindSubRe = regexp.MustCompile(`(?i)^no code changes$|[+-]\d+`)
)

// currentMark 是列表末尾"(current)"条目的固定文本。
const currentMark = "(current)"

// rewindEntry 是回退列表的一个条目；cursor 为光标所在（❯ 前缀）。
type rewindEntry struct {
	text   string
	cursor bool
}

// parseRewindList 解析屏幕上的回退列表：标题之后的条目两行一组
// （消息文本 + 改动副行），末尾是 (current)；长消息折行时把续行拼回文本。
// 返回条目列表与光标下标；屏幕上没有列表时 cursor 为 -1。
func parseRewindList(screen string) ([]rewindEntry, int) {
	lines := strings.Split(screen, "\n")
	header := -1
	for i, l := range lines {
		if rewindListRe.MatchString(l) {
			header = i // 取最后一次出现：列表在屏幕底部，上方可能有同文案的对话回显
		}
	}
	if header < 0 {
		return nil, -1
	}
	var (
		entries    []rewindEntry
		cursor     = -1
		text       string
		textCursor bool
		hasText    bool
	)
	flush := func() {
		if !hasText {
			return
		}
		entries = append(entries, rewindEntry{text: normalizeText(text), cursor: textCursor})
		if textCursor {
			cursor = len(entries) - 1
		}
		hasText = false
	}
	for _, l := range lines[header+1:] {
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "↑/↓") { // 页脚提示，列表结束
			break
		}
		isCursor := strings.HasPrefix(t, "❯")
		if isCursor {
			t = strings.TrimSpace(strings.TrimPrefix(t, "❯"))
		}
		switch {
		case t == currentMark:
			flush()
			entries = append(entries, rewindEntry{text: currentMark, cursor: isCursor})
			if isCursor {
				cursor = len(entries) - 1
			}
		case !hasText:
			text, textCursor, hasText = t, isCursor, true
		case rewindSubRe.MatchString(t):
			flush() // 副行收尾一个条目
		default:
			text += " " + t // 折行续文
		}
	}
	flush()
	return entries, cursor
}

// findRewindTarget 找目标消息所在条目。双向包含匹配：CC 截断长消息时
// 条目文本是目标的前缀，反之亦然。
func findRewindTarget(entries []rewindEntry, key string) int {
	for i, e := range entries {
		if e.text == currentMark {
			continue
		}
		if strings.Contains(e.text, key) || strings.Contains(key, e.text) {
			return i
		}
	}
	return -1
}

// followupOption 是追问菜单的一个数字选项。
type followupOption struct {
	digit string
	label string
}

// parseFollowup 解析按 enter 后的追问菜单（标题之后的数字选项行）。
func parseFollowup(screen string) []followupOption {
	lines := strings.Split(screen, "\n")
	header := -1
	for i, l := range lines {
		if rewindFollowRe.MatchString(l) {
			header = i
			break
		}
	}
	if header < 0 {
		return nil
	}
	var opts []followupOption
	for _, l := range lines[header+1:] {
		t := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "↓↑"))
		if m := menuOptionRe.FindStringSubmatch(t); m != nil {
			opts = append(opts, followupOption{digit: m[2], label: m[3]})
		}
	}
	return opts
}

// pickRestoreDigit 按目标恢复方式给选项打分，返回最佳选项的数字键。
// mode=code 想要"代码+对话都恢复"；否则只回对话。绝不选 Summarize / Never mind。
func pickRestoreDigit(opts []followupOption, mode string) string {
	wantCode := mode == "code"
	best, bestScore := "", 0
	for _, o := range opts {
		l := strings.ToLower(o.label)
		score := 0
		switch {
		case strings.Contains(l, "summarize"), strings.Contains(l, "never mind"):
			score = -1
		case strings.Contains(l, "code") && strings.Contains(l, "conversation"):
			score = ternary(wantCode, 3, 1)
		case strings.Contains(l, "conversation"):
			score = ternary(wantCode, 2, 3)
		case strings.Contains(l, "code"):
			score = ternary(wantCode, 1, -1)
		case strings.Contains(l, "restore"):
			score = 1
		}
		if score > bestScore {
			best, bestScore = o.digit, score
		}
	}
	return best
}

func ternary(b bool, yes, no int) int {
	if b {
		return yes
	}
	return no
}

// rewindTo 打开回退菜单（esc esc），光标移到目标消息，enter 后按 mode 选恢复方式。
func (p *Plugin) rewindTo(ctx context.Context, s *plugin.SessionInfo, a contract.Action) error {
	target := normalizeText(a.Text)
	if len([]rune(target)) < 8 {
		return errors.New("目标消息太短")
	}
	key := target
	if len([]rune(key)) > 16 {
		key = string([]rune(key)[:16])
	}
	t := &terminal{api: p.API, sessionID: s.ID}

	// 菜单可能已开着（用户手动按过 esc esc）：直接用，再发一轮反而会把它关掉。
	text := ""
	if screen, err := t.read(ctx); err != nil {
		return err
	} else {
		text = ScreenText(screen)
	}
	for !rewindListRe.MatchString(text) {
		opened := false
		for attempt := 0; attempt < 2 && !opened; attempt++ {
			if err := t.typeKeys(ctx, "\x1b"); err != nil {
				return err
			}
			time.Sleep(200 * time.Millisecond)
			if err := t.typeKeys(ctx, "\x1b"); err != nil {
				return err
			}
			time.Sleep(450 * time.Millisecond)
			if screen, err := t.read(ctx); err != nil {
				return err
			} else {
				text = ScreenText(screen)
			}
			opened = rewindListRe.MatchString(text)
		}
		if !opened {
			return errors.New("没能打开回退菜单，请确认 Claude 空闲后重试")
		}
	}

	// 光标按条目数移动（列表一屏最多十来条，移动后重读确认落位）。
	for attempt := 0; attempt < 3; attempt++ {
		entries, cursor := parseRewindList(text)
		idx := findRewindTarget(entries, key)
		if cursor < 0 || idx < 0 {
			return errors.New("回退菜单里没找到这条消息，请在终端视图手动选择")
		}
		if cursor == idx {
			break
		}
		seq := ""
		if idx < cursor {
			seq = strings.Repeat("\x1b[A", cursor-idx)
		} else {
			seq = strings.Repeat("\x1b[B", idx-cursor)
		}
		if err := t.typeKeys(ctx, seq); err != nil {
			return err
		}
		time.Sleep(300 * time.Millisecond)
		if screen, err := t.read(ctx); err != nil {
			return err
		} else {
			text = ScreenText(screen)
		}
	}
	if entries, cursor := parseRewindList(text); cursor != findRewindTarget(entries, key) {
		return errors.New("定位失败，请在终端视图手动选择")
	}
	if err := t.typeKeys(ctx, "\r"); err != nil {
		return err
	}
	time.Sleep(600 * time.Millisecond)
	screen, err := t.read(ctx)
	if err != nil {
		return err
	}
	after := ScreenText(screen)
	digit := pickRestoreDigit(parseFollowup(after), a.Mode)
	if digit != "" {
		return t.typeKeys(ctx, digit)
	}
	if rewindFollowRe.MatchString(after) {
		// 有追问菜单但选项没匹配上：留在选中状态，聊天视图会渲染成按钮。
		return errors.New("已选中消息，但没认出恢复方式选项，请在聊天视图点按钮选择")
	}
	return nil // 旧版 CC 没有追问菜单，enter 即完成回退
}
