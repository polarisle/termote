// question.go：Claude Code 的 AskUserQuestion 对话框 —— 从屏幕解析、用按键应答。
// 移植自 afkterm server/question.ts（MIT）。
//
// 对话框形态（每题一个 tab，最后是 review tab）：
//
//	←  ☐ Color  ☐ Toppings  ✔ Submit  →
//	Which toppings?
//	❯ 1. [ ] Cheese            ← 多选项带勾选框
//	       dairy
//	  2. [✔] Olives
//	  3. [ ] Type something    ← 自由输入行；往里打字会自动勾选
//	     Submit                ← 多选才有："Next" 直到最后一题
//	─────────────
//	    4. Chat about this
//	Enter to select · Tab/Arrow keys to navigate · Esc to cancel
package claude

import (
	"fmt"
	"regexp"
	"strings"

	"termote/internal/contract"
)

const questionMax = 8000

var (
	optRowRe     = regexp.MustCompile(`^\s*(❯)?\s*(\d+)[.)]\s+(?:\[(.)\]\s+)?(.*?)\s*$`)
	actionRowRe  = regexp.MustCompile(`^\s*(❯)?\s*(Submit|Next)\s*$`)
	chatRowRe    = regexp.MustCompile(`^\s*(❯)?\s*(?:(\d+)[.)]\s+)?Chat about this\s*$`)
	separatorRe2 = regexp.MustCompile(`^\s*[─━]{8,}\s*$`)
	tabRe        = regexp.MustCompile(`^([☐☒✔])\s+(.+)$`)
	freeTextRe   = regexp.MustCompile(`^Type something(?: else)?\.?$`)
	askTitleRe   = regexp.MustCompile(`^\s*Ask · (\S.*?)\s*$`)
	askSeveralRe = regexp.MustCompile(`^\s*Ask\s{2,}(\S.*?)\s*$`)
	tabLeadRe    = regexp.MustCompile(`^\s*(?:←\s+)?[☐☒✔]\s+\S`)
	footerRe     = regexp.MustCompile(`(?i)Enter to (?:select|confirm|submit)|space to toggle`)
	escRe2       = regexp.MustCompile(`(?i)Esc to cancel`)
	ruleRe       = regexp.MustCompile(`^\s*[─━]{8,}(?:\s+\S.*?\s+[─━]+)?\s*$`)
	editingRe    = regexp.MustCompile(`(?i)ctrl\+g to edit`)
	firstOptRe   = regexp.MustCompile(`^\s*(?:❯\s*)?1[.)]\s+\S`)
	borderRe     = regexp.MustCompile(`^\s*│`)
	reviewRe     = regexp.MustCompile(`^\s*Review your answers\s*$`)
	submitAnsRe  = regexp.MustCompile(`^\s*(?:❯\s*)?\d[.)]\s+Submit answers\s*$`)
	bulletRe     = regexp.MustCompile(`^●\s*(.+)$`)
	arrowRe      = regexp.MustCompile(`^→\s*(.*)$`)
	listLeadRe   = regexp.MustCompile(`^(?:[-*•·]|\d+[.)])\s`)
	dirtyRe      = regexp.MustCompile(`[\x00-\x08\x0b-\x1f\x7f]`)
	notesRe      = regexp.MustCompile(`^\s*Notes:\s*(.*)$`)
	notesPhRe    = regexp.MustCompile(`(?i)^press n to add notes$`)
	notesPh2Re   = regexp.MustCompile(`^Add notes on th/i`)
)

// ParseQuestion 从屏幕文本解析对话框；不是对话框时返回 nil。
func ParseQuestion(screen string) *contract.Question {
	lines := strings.Split(screen, "\n")
	if len(lines) > 90 {
		lines = lines[len(lines)-90:]
	}
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " \t")
	}
	last := len(lines) - 1
	for last >= 0 && strings.TrimSpace(lines[last]) == "" {
		last--
	}
	end := last
	for end >= 0 && (strings.TrimSpace(lines[end]) == "" || ruleRe.MatchString(lines[end])) {
		end--
	}
	footer := -1
	for i := end; i >= 0 && end-i < 8; i-- {
		if footerRe.MatchString(lines[i]) {
			footer = i
			break
		}
	}
	tail := strings.Join(lines[max(0, last-30):last+1], "\n")
	if footer < 0 {
		// review tab 没有按键提示：以 "1. Submit answers / 2. Cancel" 结尾。
		if !strings.Contains(tail, "Review your answers") || !multilineMatch(submitAnsRe, tail) {
			return nil
		}
		footer = last + 1
	} else if !strings.Contains(strings.Join(lines[footer:last+1], " "), "Esc to cancel") &&
		!escRe2.MatchString(strings.Join(lines[footer:last+1], " ")) {
		return nil
	}

	header := -1
	var tabs []tabItem
	for i := footer - 1; i >= 0 && footer-i < 75; i-- {
		if t, ok := tabsLine(lines[i]); ok {
			tabs = t
			header = i
			break
		}
	}
	if header < 0 {
		// 状态行盖住了标题：问题还在选项 1 上方的 "│" 块里。
		one := findLast(firstOptRe, lines[:footer])
		if one < 0 || footer-one > 60 || one == 0 || !borderRe.MatchString(lines[one-1]) {
			return nil
		}
		header = one - 1
		for header > 0 && borderRe.MatchString(lines[header-1]) {
			header--
		}
		header--
		tabs = nil
	}
	editing := editingRe.MatchString(strings.Join(lines[footer:], " "))

	var qTabs []contract.QuestionTab
	for _, t := range tabs {
		if t.mark == "✔" && t.label == "Submit" {
			continue
		}
		label := t.label
		if len(label) > 100 {
			label = label[:100]
		}
		qTabs = append(qTabs, contract.QuestionTab{Label: label, Answered: t.mark != "☐"})
	}
	submitTab := len(qTabs) < len(tabs)
	body := lines[header+1 : footer]

	// 对话框的分隔线横贯终端宽度，最宽的一条就是换行宽度。
	width := 0
	for _, l := range lines[max(0, header-3):footer] {
		if separatorRe2.MatchString(l) && len(l) > width {
			width = len(l)
		}
	}
	if width == 0 {
		for _, l := range lines {
			if len(l) > width {
				width = len(l)
			}
		}
	}

	firstOption := findLast(firstOptRe, body)
	if firstOption < 0 {
		return nil
	}
	separator := -1
	for i := firstOption + 1; i < len(body); i++ {
		if separatorRe2.MatchString(body[i]) {
			separator = i
			break
		}
	}

	// 选项预览画在右侧的框里，按列切开。separator 为 -1 表示没有分隔线
	//（JS slice 越界为空，Go 切片会 panic，这里显式处理）。
	sepEnd := len(body)
	if separator >= 0 {
		sepEnd = separator
	}
	boxColumn := -1
	for _, line := range body[firstOption:sepEnd] {
		if col := strings.Index(line, "┌"); col > 8 && trailingSpaces(line[:col]) >= 2 {
			boxColumn = col
			break
		}
	}
	var left, right []string
	for _, line := range body[firstOption:sepEnd] {
		if boxColumn > 0 {
			left = append(left, trimRightSpaces(line[:min(boxColumn, len(line))]))
			if len(line) > boxColumn {
				right = append(right, trimRightSpaces(line[boxColumn:]))
			} else {
				right = append(right, "")
			}
		} else {
			left = append(left, line)
		}
	}

	type numberedRow = numberedRowT
	type actionRow = actionRowT
	var numbered []numberedRow
	var action *actionRow
	for _, line := range left {
		if m := optRowRe.FindStringSubmatch(line); m != nil {
			numbered = append(numbered, numberedRow{key: m[2], cursor: m[1] != "", box: m[3], hasBox: m[3] != "", label: m[4]})
			continue
		}
		if m := actionRowRe.FindStringSubmatch(line); m != nil {
			action = &actionRow{label: m[2], cursor: m[1] != ""}
			continue
		}
		if strings.TrimSpace(line) != "" && len(numbered) > 0 {
			n := &numbered[len(numbered)-1]
			n.detail = append(n.detail, strings.TrimSpace(line))
		}
	}
	for i, r := range numbered {
		if r.key != fmt.Sprintf("%d", i+1) {
			return nil
		}
	}
	var chat *contract.QuestionChatRow
	var chatLines []string
	if separator >= 0 {
		chatLines = body[separator+1:]
	}
	for _, line := range chatLines {
		if m := chatRowRe.FindStringSubmatch(line); m != nil {
			chat = &contract.QuestionChatRow{Key: m[2]}
		}
	}

	// review tab："Review your answers"、答案列表、Submit answers / Cancel。
	if reviewAt := findIndex(reviewRe, body[:firstOption]); reviewAt >= 0 {
		var answers []contract.QuestionReviewAnswer
		var notes []string
		for _, line := range body[reviewAt+1 : firstOption] {
			t := strings.TrimSpace(line)
			if t == "" {
				continue
			}
			if m := bulletRe.FindStringSubmatch(t); m != nil {
				answers = append(answers, contract.QuestionReviewAnswer{Question: m[1]})
				continue
			}
			if m := arrowRe.FindStringSubmatch(t); m != nil && len(answers) > 0 {
				a := &answers[len(answers)-1]
				if a.Answer != "" {
					a.Answer += "\n" + m[1]
				} else {
					a.Answer = m[1]
				}
				continue
			}
			notes = append(notes, t)
		}
		if len(answers) > 20 {
			answers = answers[:20]
		}
		msg := strings.Join(notes, "\n")
		if len(msg) > 1000 {
			msg = msg[:1000]
		}
		var opts []contract.QuestionOption
		for _, r := range numbered {
			label := r.label
			if len(label) > 1000 {
				label = label[:1000]
			}
			opts = append(opts, contract.QuestionOption{Key: r.key, Label: label})
		}
		cursor := ""
		if i := findCursorRow(numbered); i >= 0 {
			cursor = fmt.Sprintf("option:%d", i)
		}
		return &contract.Question{
			Tabs: qTabs, SubmitTab: submitTab, Prompt: "Review your answers",
			Options: opts, Cursor: cursor,
			Review: &contract.QuestionReview{Answers: answers, Message: msg},
		}
	}

	preview := boxColumn > 0
	multiSelect := false
	for _, r := range numbered {
		if r.hasBox {
			multiSelect = true
		}
	}
	// Claude 把自由输入行作为最后一个编号选项，带预览的问题除外。
	var otherRow *numberedRow
	if !preview && len(numbered) > 2 {
		otherRow = &numbered[len(numbered)-1]
	}
	var options []contract.QuestionOption
	for i := range numbered {
		if otherRow != nil && i == len(numbered)-1 {
			continue
		}
		r := &numbered[i]
		label := r.label
		if len(label) > 1000 {
			label = label[:1000]
		}
		detail := strings.Join(r.detail, " ")
		if len(detail) > 4000 {
			detail = detail[:4000]
		}
		options = append(options, contract.QuestionOption{
			Key: r.key, Label: label, Detail: detail,
			Checked: r.hasBox && checkedMark(r.box),
		})
	}
	if len(options) < 2 {
		return nil
	}

	q := &contract.Question{
		Tabs: qTabs, SubmitTab: submitTab,
		Prompt:      paragraph(body[:firstOption], width),
		MultiSelect: multiSelect,
		Options:     options,
		Cursor:      "",
	}

	if otherRow != nil {
		text := ""
		if !freeTextRe.MatchString(otherRow.label) {
			text = otherRow.label
		}
		if len(text) > 4000 {
			text = text[:4000]
		}
		checked := text != ""
		if multiSelect {
			checked = otherRow.hasBox && checkedMark(otherRow.box)
		}
		q.Other = &contract.QuestionOther{Key: otherRow.key, Text: text, Checked: checked}
	}
	if action != nil {
		q.Submit = action.label
	}
	q.Chat = chat

	if preview {
		top := -1
		for i, l := range right {
			if strings.HasPrefix(l, "┌") {
				top = i
				break
			}
		}
		bottom := -1
		if top >= 0 {
			for i := top + 1; i < len(right); i++ {
				if strings.HasPrefix(right[i], "└") {
					bottom = i
					break
				}
			}
		}
		if top >= 0 {
			seg := right[top+1:]
			if bottom >= 0 {
				seg = right[top+1 : bottom]
			}
			var pl []string
			for _, l := range seg {
				l = strings.TrimPrefix(l, "│ ")
				l = strings.TrimSuffix(trimRightSpaces(l), "│")
				pl = append(pl, trimRightSpaces(l))
			}
			pt := trimRightEmpty(strings.Join(pl, "\n"))
			if len(pt) > questionMax {
				pt = pt[:questionMax]
			}
			q.Preview = pt
		}
		for _, l := range right {
			if m := notesRe.FindStringSubmatch(l); m != nil {
				raw := strings.TrimSpace(m[1])
				placeholder := notesPhRe.MatchString(raw) || strings.HasPrefix(raw, "Add notes on th")
				text := raw
				if placeholder {
					text = ""
				}
				if len(text) > 2000 {
					text = text[:2000]
				}
				q.Notes = &contract.QuestionNotes{Text: text, Editing: editing || strings.HasPrefix(raw, "Add notes on this design")}
				break
			}
		}
	}

	cursor := ""
	if chat != nil && chatRowCursor(body[separator+1:]) {
		cursor = "chat"
	} else if otherRow != nil && otherRow.cursor {
		cursor = "other"
	} else if action != nil && action.cursor {
		cursor = "submit"
	} else if i := findCursorRow(numbered); i >= 0 {
		cursor = fmt.Sprintf("option:%d", i)
	}
	q.Cursor = cursor
	return q
}

type tabItem struct {
	mark  string
	label string
}

type numberedRowT struct {
	key    string
	cursor bool
	box    string
	hasBox bool
	label  string
	detail []string
}

type actionRowT struct {
	label  string
	cursor bool
}

// findCursorRow 返回带光标的编号行下标（按选项顺序）。
func findCursorRow(n []numberedRowT) int {
	for i := range n {
		if n[i].cursor {
			return i
		}
	}
	return -1
}

func tabsLine(line string) ([]tabItem, bool) {
	if m := askTitleRe.FindStringSubmatch(line); m != nil {
		return []tabItem{{mark: "☐", label: m[1]}}, true
	}
	if m := askSeveralRe.FindStringSubmatch(line); m != nil {
		var out []tabItem
		for _, label := range regexp.MustCompile(`\s{2,}`).Split(m[1], -1) {
			mark := "☐"
			if label == "Submit" {
				mark = "✔"
			}
			out = append(out, tabItem{mark: mark, label: label})
		}
		return out, true
	}
	if !tabLeadRe.MatchString(line) {
		return nil, false
	}
	s := regexp.MustCompile(`^\s*←\s*`).ReplaceAllString(line, "")
	s = regexp.MustCompile(`\s*→\s*$`).ReplaceAllString(s, "")
	tokens := regexp.MustCompile(`\s{2,}`).Split(strings.TrimSpace(s), -1)
	var out []tabItem
	for _, t := range tokens {
		m := tabRe.FindStringSubmatch(strings.TrimSpace(t))
		if m == nil {
			return nil, false
		}
		out = append(out, tabItem{mark: m[1], label: strings.TrimSpace(m[2])})
	}
	return out, true
}

func checkedMark(c string) bool {
	switch c {
	case "✔", "✓", "x", "X", "☒", "■", "●":
		return true
	}
	return false
}

// paragraph 把因终端宽度被折行的问题文本拼回段落；真正的空行保留。
func paragraph(lines []string, width int) string {
	var out []string
	for _, l := range lines {
		out = append(out, strings.Trim(regexp.MustCompile(`^\s*[│┃|]\s?`).ReplaceAllString(l, ""), " \t"))
	}
	for len(out) > 0 && strings.TrimSpace(out[0]) == "" {
		out = out[1:]
	}
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	text := ""
	for i, line := range out {
		words := strings.TrimSpace(line)
		if i == 0 {
			text = words
			continue
		}
		prev := out[i-1]
		first := strings.SplitN(words, " ", 2)[0]
		wrapped := strings.TrimSpace(prev) != "" && words != "" && !listLeadRe.MatchString(words) &&
			len([]rune(prev))+1+len([]rune(first)) > width
		if wrapped {
			text += " " + words
		} else {
			text += "\n" + words
		}
	}
	if len(text) > questionMax {
		text = text[:questionMax]
	}
	return text
}

func findLast(re *regexp.Regexp, lines []string) int {
	for i := len(lines) - 1; i >= 0; i-- {
		if re.MatchString(lines[i]) {
			return i
		}
	}
	return -1
}

func findIndex(re *regexp.Regexp, lines []string) int {
	for i, l := range lines {
		if re.MatchString(l) {
			return i
		}
	}
	return -1
}

func multilineMatch(re *regexp.Regexp, s string) bool {
	for _, l := range strings.Split(s, "\n") {
		if re.MatchString(l) {
			return true
		}
	}
	return false
}

func trailingSpaces(s string) int {
	n := 0
	for i := len(s) - 1; i >= 0 && s[i] == ' '; i-- {
		n++
	}
	return n
}

func trimRightSpaces(s string) string { return strings.TrimRight(s, " \t") }

func trimRightEmpty(s string) string { return strings.TrimRight(s, "\n") }

func chatRowCursor(lines []string) bool {
	for _, l := range lines {
		if m := chatRowRe.FindStringSubmatch(l); m != nil && m[1] != "" {
			return true
		}
	}
	return false
}
