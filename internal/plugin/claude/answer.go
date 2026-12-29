// answer.go：用按键应答屏幕上的 AskUserQuestion 对话框。
// 每步后重读屏幕确认状态，确认不了就报错，绝不盲发。
package claude

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"termote/internal/contract"
	"termote/internal/itermapi"
)

var questionKeys = map[string]string{
	"up": "\x1b[A", "down": "\x1b[B", "left": "\x1b[D", "right": "\x1b[C",
	"enter": "\r", "escape": "\x1b", "clearLine": "\x15",
}

var pasteScrub = regexp.MustCompile(`[\x00-\x08\x0b-\x1f\x7f]`)

func paste(text string) string {
	return "\x1b[200~" + pasteScrub.ReplaceAllString(text, "") + "\x1b[201~"
}

type terminal struct {
	api       *itermapi.Client
	sessionID string
}

func (t *terminal) read(ctx context.Context) (string, error) {
	return t.api.Screen(ctx, t.sessionID, screenLines)
}

func (t *terminal) typeKeys(ctx context.Context, text string) error {
	return t.api.SendText(ctx, t.sessionID, text)
}

func qerr(format string, args ...any) error {
	return fmt.Errorf("question: "+format, args...)
}

// settle 重读屏幕直到对话框达到预期状态。
func settle(ctx context.Context, t *terminal, done func(*contract.Question) bool, timeout time.Duration) (*contract.Question, error) {
	deadline := time.Now().Add(timeout)
	for {
		screen, err := t.read(ctx)
		if err != nil {
			return nil, err
		}
		q := ParseQuestion(ScreenText(screen))
		if done(q) {
			return q, nil
		}
		if time.Now().After(deadline) {
			return nil, errors.New("Claude 的问题没有响应按键，请用终端视图检查。")
		}
		time.Sleep(60 * time.Millisecond)
	}
}

// rowOrder 是 ↑/↓ 依次经过的行。
func rowOrder(q *contract.Question) []string {
	var out []string
	for i := range q.Options {
		out = append(out, fmt.Sprintf("option:%d", i))
	}
	if q.Other != nil {
		out = append(out, "other")
	}
	if q.Submit != "" {
		out = append(out, "submit")
	}
	if q.Chat != nil {
		out = append(out, "chat")
	}
	return out
}

func indexOf(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i
		}
	}
	return -1
}

func moveTo(ctx context.Context, t *terminal, q *contract.Question, target string) (*contract.Question, error) {
	if q.Cursor == target {
		return q, nil
	}
	order := rowOrder(q)
	from := indexOf(order, q.Cursor)
	to := indexOf(order, target)
	if to < 0 {
		return nil, qerr("屏幕上已经没有这个选项。")
	}
	if from < 0 {
		return nil, qerr("找不到问题的光标位置，请用终端视图检查。")
	}
	delta := to - from
	key := "up"
	if delta > 0 {
		key = "down"
	}
	if err := t.typeKeys(ctx, strings.Repeat(questionKeys[key], abs(delta))); err != nil {
		return nil, err
	}
	moved, err := settle(ctx, t, func(n *contract.Question) bool {
		return n == nil || n.Prompt != q.Prompt || n.Cursor == target
	}, 2*time.Second)
	if err != nil {
		return nil, err
	}
	if moved == nil || moved.Prompt != q.Prompt {
		return nil, qerr("问题已经变了，请用终端视图检查。")
	}
	return moved, nil
}

// 数字和方向键在自由输入行有光标时会打进行里，先离开它。
func leaveFreeText(ctx context.Context, t *terminal, q *contract.Question) (*contract.Question, error) {
	if q.Cursor != "other" {
		return q, nil
	}
	target := "submit"
	if len(q.Options) > 0 {
		target = fmt.Sprintf("option:%d", len(q.Options)-1)
	}
	return moveTo(ctx, t, q, target)
}

func typeFreeText(ctx context.Context, t *terminal, q *contract.Question, text string) (*contract.Question, error) {
	if q.Other == nil {
		return nil, qerr("这个问题没有自由输入。")
	}
	q, err := moveTo(ctx, t, q, "other")
	if err != nil {
		return nil, err
	}
	keys := questionKeys["clearLine"]
	if text != "" {
		keys += paste(text)
	}
	if err := t.typeKeys(ctx, keys); err != nil {
		return nil, err
	}
	want := compactSpaces(text)
	if len(want) > 20 {
		want = want[:20]
	}
	moved, err := settle(ctx, t, func(n *contract.Question) bool {
		if n == nil || n.Prompt != q.Prompt || want == "" {
			return true
		}
		return n.Other != nil && strings.Contains(compactSpaces(n.Other.Text), want)
	}, 1500*time.Millisecond)
	if err != nil {
		return q, nil // 没等到回显：返回当前状态继续
	}
	return moved, nil
}

// 按数字。旧版布局里数字直接选中；新版（"Ask · …"）数字只移动光标，需补按键。
func pressNumber(ctx context.Context, t *terminal, q *contract.Question, index int, done func(*contract.Question) bool, extraKey string) error {
	if err := t.typeKeys(ctx, q.Options[index].Key); err != nil {
		return err
	}
	after, err := settle(ctx, t, func(n *contract.Question) bool {
		return n == nil || n.Prompt != q.Prompt || done(n) || n.Cursor == fmt.Sprintf("option:%d", index)
	}, 700*time.Millisecond)
	if err == nil && (after == nil || after.Prompt != q.Prompt || done(after)) {
		return nil
	}
	time.Sleep(150 * time.Millisecond)
	screen, err := t.read(ctx)
	if err != nil {
		return err
	}
	now := ParseQuestion(ScreenText(screen))
	if now != nil && now.Prompt == q.Prompt && now.Cursor == fmt.Sprintf("option:%d", index) && !done(now) {
		return t.typeKeys(ctx, extraKey)
	}
	return nil
}

// AnswerQuestion 应答屏幕上的问题。prompt 防止点击时问题已换。
func AnswerQuestion(ctx context.Context, t *terminal, prompt string, answer contract.QuestionAnswer) error {
	screen, err := t.read(ctx)
	if err != nil {
		return err
	}
	q := ParseQuestion(ScreenText(screen))
	if q == nil {
		return qerr("Claude 已经不在提问了。")
	}
	if q.Prompt != prompt {
		return qerr("问题已经变了，请看最新的。")
	}
	switch answer.Op {
	case "cancel":
		if q.Notes != nil && q.Notes.Editing {
			if err := t.typeKeys(ctx, questionKeys["escape"]); err != nil {
				return err
			}
		}
		return t.typeKeys(ctx, questionKeys["escape"])
	case "submit":
		if q.Review == nil {
			return qerr("先回答所有问题再提交。")
		}
		for i, o := range q.Options {
			if strings.HasPrefix(strings.ToLower(o.Label), "submit") {
				return t.typeKeys(ctx, q.Options[i].Key)
			}
		}
		return qerr("找不到 Submit answers。")
	case "tab":
		if len(q.Tabs) == 0 || (len(q.Tabs) < 2 && !q.SubmitTab) {
			return qerr("只有一个问题。")
		}
		if _, err := leaveFreeText(ctx, t, q); err != nil {
			return err
		}
		key := "right"
		if answer.Direction < 0 {
			key = "left"
		}
		return t.typeKeys(ctx, questionKeys[key])
	case "chat":
		if q.Chat == nil {
			return qerr("这里没有 Chat about this。")
		}
		if _, err := moveTo(ctx, t, q, "chat"); err != nil {
			return err
		}
		return t.typeKeys(ctx, questionKeys["enter"])
	}
	if q.Review != nil {
		return qerr("先提交，或回去修改答案。")
	}
	if answer.Index < 0 || answer.Index >= len(q.Options) {
		if answer.Op == "focus" || answer.Op == "toggle" || answer.Op == "select" {
			return qerr("屏幕上已经没有这个选项。")
		}
	}
	switch answer.Op {
	case "focus":
		_, err := moveTo(ctx, t, q, fmt.Sprintf("option:%d", answer.Index))
		return err
	case "toggle":
		if !q.MultiSelect {
			return qerr("这个问题是单选。")
		}
		q, err := leaveFreeText(ctx, t, q)
		if err != nil {
			return err
		}
		was := q.Options[answer.Index].Checked
		return pressNumber(ctx, t, q, answer.Index, func(n *contract.Question) bool {
			return n != nil && answer.Index < len(n.Options) && n.Options[answer.Index].Checked != was
		}, " ")
	case "select":
		if q.MultiSelect {
			return qerr("这个问题是多选，请勾选后点 Submit。")
		}
		notes := strings.TrimSpace(answer.Notes)
		if q.Preview == "" && q.Notes == nil && notes == "" {
			moved, err := leaveFreeText(ctx, t, q)
			if err != nil {
				return err
			}
			return pressNumber(ctx, t, moved, answer.Index, func(*contract.Question) bool { return false }, questionKeys["enter"])
		}
		q, err := moveTo(ctx, t, q, fmt.Sprintf("option:%d", answer.Index))
		if err != nil {
			return err
		}
		if notes != "" && q.Notes != nil && notes != q.Notes.Text {
			if err := t.typeKeys(ctx, "n"); err != nil {
				return err
			}
			if _, err := settle(ctx, t, func(n *contract.Question) bool {
				return n != nil && n.Notes != nil && n.Notes.Editing
			}, 600*time.Millisecond); err == nil {
				if err := t.typeKeys(ctx, questionKeys["clearLine"]+paste(notes)); err != nil {
					return err
				}
				time.Sleep(150 * time.Millisecond)
			}
		}
		return t.typeKeys(ctx, questionKeys["enter"])
	case "other":
		text := strings.TrimSpace(answer.Text)
		if text == "" {
			return qerr("先输入答案。")
		}
		q, err := typeFreeText(ctx, t, q, text)
		if err != nil {
			return err
		}
		if q == nil || q.MultiSelect {
			return nil
		}
		return t.typeKeys(ctx, questionKeys["enter"])
	case "next":
		if !q.MultiSelect || q.Submit == "" {
			return qerr("先选一个选项回答这个问题。")
		}
		if text := strings.TrimSpace(answer.Other); text != "" && q.Other != nil && text != q.Other.Text {
			typed, err := typeFreeText(ctx, t, q, text)
			if err != nil {
				return err
			}
			if typed == nil || typed.Prompt != q.Prompt {
				return qerr("问题已经变了，请用终端视图检查。")
			}
			q = typed
		}
		moved, err := moveTo(ctx, t, q, "submit")
		if err != nil {
			return err
		}
		_ = moved
		return t.typeKeys(ctx, questionKeys["enter"])
	}
	return qerr("未知操作 %q", answer.Op)
}

// answerTrust 应答信任对话：把光标（❯）移到目标选项再回车。
// 顺序与默认光标以屏幕为准（claude 2.1 起 No 在前且停着 No），
// 移不到位就报错，绝不盲发回车。
func answerTrust(ctx context.Context, t *terminal, key string) error {
	screen, err := t.read(ctx)
	if err != nil {
		return err
	}
	q := TrustDialog(ScreenText(screen))
	if q == nil {
		return qerr("信任对话已经不在屏幕上了。")
	}
	target, cursor := -1, -1
	for i, o := range q.Options {
		if o.Key == key {
			target = i
		}
		if o.Selected {
			cursor = i
		}
	}
	if target < 0 || cursor < 0 {
		return qerr("信任对话里找不到 %s 选项。", key)
	}
	if cursor != target {
		dir := "up"
		if target > cursor {
			dir = "down"
		}
		if err := t.typeKeys(ctx, strings.Repeat(questionKeys[dir], abs(target-cursor))); err != nil {
			return err
		}
		time.Sleep(250 * time.Millisecond)
		screen, err := t.read(ctx)
		if err != nil {
			return err
		}
		now := TrustDialog(ScreenText(screen))
		if now == nil || target >= len(now.Options) || !now.Options[target].Selected {
			return qerr("光标没移到目标选项，请在终端视图手动确认。")
		}
	}
	return t.typeKeys(ctx, questionKeys["enter"])
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func compactSpaces(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
