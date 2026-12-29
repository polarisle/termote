// transcript.go：JSONL transcript → 消息列表；屏幕 → 菜单/工作状态。
// 移植自 afkterm server/claude-view.ts（MIT）。
package claude

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"termote/internal/contract"
)

const (
	maxText     = 12000
	maxMessages = 120
	maxTotal    = 180000
)

func obj(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return nil
}

func bounded(s string) string {
	if len(s) > maxText {
		return s[:maxText] + "\n… (truncated)"
	}
	return s
}

// plainText 把 content（字符串或块数组）里的文本部分拼出来。
func plainText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	if arr, ok := v.([]any); ok {
		var parts []string
		for _, b := range arr {
			if m := obj(b); m != nil && m["type"] == "text" {
				if s, ok := m["text"].(string); ok {
					parts = append(parts, s)
				}
			}
		}
		return strings.Join(parts, "\n")
	}
	return ""
}

func tag(text, name string) string {
	re := regexp.MustCompile(`(?s)<` + name + `>(.*?)</` + name + `>`)
	m := re.FindStringSubmatch(strings.TrimSpace(text))
	if m == nil {
		return ""
	}
	return strings.TrimSpace(m[1])
}

// taggedMessages 把 Claude Code 写进对话的标签事件（后台任务、斜杠命令、! 命令）
// 转成普通消息。第二个返回值表示文本是否为已识别的标签事件：
// 是则不再按普通消息处理（即使转换结果为空，如无输出的 bash-stdout）。
func taggedMessages(text, id string) ([]contract.ChatMessage, bool) {
	t := strings.TrimSpace(text)
	switch {
	case strings.HasPrefix(t, "<task-notification>"):
		var out []contract.ChatMessage
		re := regexp.MustCompile(`(?s)<task-notification>(.*?)</task-notification>`)
		notices := re.FindAllStringSubmatch(t, -1)
		for i, m := range notices {
			body := m[1]
			status := tag(body, "status")
			summary := tag(body, "summary")
			if summary == "" {
				summary = "Background task"
			}
			detail := tag(body, "result")
			if detail == "" {
				detail = tag(body, "event")
			}
			name := "Task"
			display := summary
			sre := regexp.MustCompile(`(?s)^(Agent|Monitor event:|Monitor|Background command)\s+"(.*?)"\s*(.*)$`)
			if sm := sre.FindStringSubmatch(summary); sm != nil {
				switch sm[1] {
				case "Agent":
					name = "Agent"
				case "Background command":
					name = "Command"
				default:
					name = "Monitor"
				}
				display = strings.Join(nonEmpty(sm[2], sm[3]), " ")
			}
			st := "completed"
			if status != "" && status != "completed" {
				st = "error"
			}
			msg := contract.ChatMessage{ID: fmt.Sprintf("%s:task:%d", id, i), Role: "tool", Name: name, Text: display, Status: st}
			if detail != "" {
				msg.Result = bounded(detail)
			}
			out = append(out, msg)
		}
		rest := strings.TrimSpace(re.ReplaceAllString(t, ""))
		if rest != "" {
			out = append(out, contract.ChatMessage{ID: id + ":rest", Role: "user", Text: bounded(rest)})
		}
		return out, true
	case strings.HasPrefix(t, "<command-name>"), strings.HasPrefix(t, "<command-message>"), strings.HasPrefix(t, "<command-args>"):
		name := tag(t, "command-name")
		if name == "" {
			name = "/" + tag(t, "command-message")
		}
		return []contract.ChatMessage{{ID: id, Role: "user", Text: bounded(strings.Join(nonEmpty(name, tag(t, "command-args")), " "))}}, true
	case strings.HasPrefix(t, "<bash-input>"):
		return []contract.ChatMessage{{ID: id, Role: "user", Text: bounded("! " + tag(t, "bash-input"))}}, true
	case strings.HasPrefix(t, "<bash-stdout>"), strings.HasPrefix(t, "<bash-stderr>"):
		output := strings.Join(nonEmpty(tag(t, "bash-stdout"), tag(t, "bash-stderr")), "\n")
		if output == "" || output == "(Bash completed with no output)" {
			return nil, true
		}
		st := "completed"
		if strings.HasPrefix(t, "<bash-stderr>") {
			st = "error"
		}
		return []contract.ChatMessage{{ID: id, Role: "tool", Name: "Output", Text: shortLine(output), Status: st, Result: bounded(output)}}, true
	case strings.HasPrefix(t, "<local-command-stdout>"):
		output := tag(t, "local-command-stdout")
		if output == "" || output == "(no content)" {
			return nil, true
		}
		return []contract.ChatMessage{{ID: id, Role: "tool", Name: "Output", Text: shortLine(output), Status: "completed", Result: bounded(output)}}, true
	case strings.HasPrefix(t, "<local-command-caveat>"):
		return nil, true
	}
	return nil, false
}

func nonEmpty(ss ...string) []string {
	var out []string
	for _, s := range ss {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

func shortLine(text string) string {
	for _, l := range strings.Split(text, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			if len(t) > 200 {
				return t[:200]
			}
			return t
		}
	}
	return ""
}

// record 是 transcript 的一行。
type record struct {
	raw        map[string]any
	uuid       string
	parentUUID string
}

// ParseMessages 把 transcript 文本解析为消息列表：跟随活动分支（回退留下的
// 过期回合排除在外），tool_use/tool_result 配对。
func ParseMessages(text, sessionID string) []contract.ChatMessage {
	records, uuidIndex := parseRecords(text, sessionID)
	chain := activeChain(records, uuidIndex)

	var messages []contract.ChatMessage
	tools := map[string]int{} // tool_use id → messages 下标（结果回填用）
	for i, r := range records {
		if idx, ok := uuidIndex[r.uuid]; !ok || idx != i {
			continue // 重复 uuid 只留最后一条
		}
		if !chain[r.uuid] || truthy(r.raw["isMeta"]) {
			continue
		}
		typ, _ := r.raw["type"].(string)
		if typ != "user" && typ != "assistant" {
			continue
		}
		m := obj(r.raw["message"])
		if m == nil {
			continue
		}
		var blocks []any
		switch c := m["content"].(type) {
		case string:
			blocks = []any{map[string]any{"type": "text", "text": c}}
		case []any:
			blocks = c
		}
		for bi, rawBlock := range blocks {
			b := obj(rawBlock)
			if b == nil {
				continue
			}
			switch b["type"] {
			case "text":
				text, _ := b["text"].(string)
				if strings.TrimSpace(text) == "" {
					continue
				}
				id := fmt.Sprintf("%s:%d", r.uuid, bi)
				if typ == "user" {
					if tagged, handled := taggedMessages(text, id); handled {
						messages = append(messages, tagged...)
						continue
					}
				}
				messages = append(messages, contract.ChatMessage{ID: id, Role: typ, Text: bounded(text)})
			case "tool_use":
				name, _ := b["name"].(string)
				bid, _ := b["id"].(string)
				if name == "" || bid == "" {
					continue
				}
				if len(name) > 100 {
					name = name[:100]
				}
				input, _ := json.MarshalIndent(b["input"], "", "  ")
				row := contract.ChatMessage{ID: bid, Role: "tool", Name: name, Text: bounded(string(input)), Status: "pending"}
				messages = append(messages, row)
				tools[bid] = len(messages) - 1
			case "tool_result":
				tid, _ := b["tool_use_id"].(string)
				if idx, ok := tools[tid]; ok {
					if truthy(b["is_error"]) {
						messages[idx].Status = "error"
					} else {
						messages[idx].Status = "completed"
					}
					messages[idx].Result = bounded(plainText(b["content"]))
				}
			}
		}
	}
	// 只保留末尾 maxMessages 条、总量 maxTotal 字符。
	if len(messages) > maxMessages {
		messages = messages[len(messages)-maxMessages:]
	}
	total := 0
	start := len(messages)
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		total += len(m.Text) + len(m.Result)
		if total > maxTotal {
			break
		}
		start = i
	}
	return messages[start:]
}

func truthy(v any) bool {
	b, ok := v.(bool)
	return ok && b
}

// ParseTasks 从活动分支解析后台任务：run_in_background 的 Bash（shell）
// 与 Task/Agent 调用（agent）。状态随 tool_result 更新。
func ParseTasks(text, sessionID string) []contract.BackgroundTask {
	records, uuidIndex := parseRecords(text, sessionID)
	chain := activeChain(records, uuidIndex)
	tasks := map[string]*contract.BackgroundTask{}
	var order []string
	for i, r := range records {
		if idx, ok := uuidIndex[r.uuid]; !ok || idx != i {
			continue
		}
		if !chain[r.uuid] || truthy(r.raw["isMeta"]) {
			continue
		}
		m := obj(r.raw["message"])
		if m == nil {
			continue
		}
		blocks, _ := m["content"].([]any)
		for _, rawBlock := range blocks {
			b := obj(rawBlock)
			if b == nil {
				continue
			}
			switch b["type"] {
			case "tool_use":
				name, _ := b["name"].(string)
				bid, _ := b["id"].(string)
				if bid == "" {
					continue
				}
				input := obj(b["input"])
				var task *contract.BackgroundTask
				switch {
				case name == "Bash" && input != nil && truthy(input["run_in_background"]):
					cmd, _ := input["command"].(string)
					if len(cmd) > 200 {
						cmd = cmd[:200]
					}
					task = &contract.BackgroundTask{ID: bid, Kind: "shell", Name: cmd, Status: "running"}
				case name == "Task" || name == "Agent":
					desc, _ := input["description"].(string)
					if desc == "" {
						desc, _ = input["prompt"].(string)
					}
					if len(desc) > 200 {
						desc = desc[:200]
					}
					task = &contract.BackgroundTask{ID: bid, Kind: "agent", Name: desc, Status: "running"}
				}
				if task != nil {
					if _, dup := tasks[bid]; !dup {
						tasks[bid] = task
						order = append(order, bid)
					}
				}
			case "tool_result":
				tid, _ := b["tool_use_id"].(string)
				if t, ok := tasks[tid]; ok && t.Status == "running" {
					content := plainText(b["content"])
					// 后台 shell 的 tool_result 是启动回执（含输出文件路径），
					// 不是最终结果；完成信号来自 task-notification。
					if m := bgOutputRe.FindStringSubmatch(content); m != nil {
						// 句尾标点会被 \S+ 吞进来，剥掉。
						t.OutputPath = strings.TrimRight(m[1], ".,;:)")
						continue
					}
					if truthy(b["is_error"]) {
						t.Status = "error"
					} else {
						t.Status = "completed"
					}
					t.Result = bounded(content)
				}
			}
		}
		// task-notification：后台命令完成的信号（含命令名）。
		if r.raw["type"] == "user" {
			if text, ok := m["content"].(string); ok && strings.Contains(text, "<task-notification>") {
				applyTaskNotification(tasks, text)
			}
		}
	}

	// 只留最近的若干条，新任务在后。
	if len(order) > 20 {
		order = order[len(order)-20:]
	}
	out := make([]contract.BackgroundTask, 0, len(order))
	for _, id := range order {
		out = append(out, *tasks[id])
	}
	return out
}

var (
	bgOutputRe  = regexp.MustCompile(`Output is being written to: (\S+)`)
	bgFinishRe  = regexp.MustCompile(`(?s)Background command\s+"(.*?)"\s+([\s\S]*)`)
	bgStatusRe  = regexp.MustCompile(`(?s)<status>(.*?)</status>`)
	bgSummaryRe = regexp.MustCompile(`(?s)<summary>(.*?)</summary>`)
)

// applyTaskNotification 用 task-notification 把对应的后台 shell 标记完成。
func applyTaskNotification(tasks map[string]*contract.BackgroundTask, text string) {
	m := bgFinishRe.FindStringSubmatch(tag(text, "summary"))
	if m == nil {
		return
	}
	cmd, tail := m[1], strings.TrimSpace(m[2])
	for _, t := range tasks {
		if t.Kind == "shell" && t.Status == "running" && (t.Name == cmd || strings.HasSuffix(t.Name, cmd)) {
			if s := tag(text, "status"); s != "" && s != "completed" {
				t.Status = "error"
			} else {
				t.Status = "completed"
			}
			if detail := tag(text, "result"); detail != "" {
				t.Result = bounded(detail)
			} else if tail != "" {
				t.Result = bounded(tail)
			}
			return
		}
	}
}

// activeChain 构建“活动分支”的 uuid 集合：最后一条 user/assistant 沿
// parentUuid 回溯（回退留下的过期回合不在链上）。
func activeChain(records []record, uuidIndex map[string]int) map[string]bool {
	chain := map[string]bool{}
	for i := len(records) - 1; i >= 0; i-- {
		if records[i].raw["type"] == "user" || records[i].raw["type"] == "assistant" {
			cursor := records[i]
			for cursor.uuid != "" && !chain[cursor.uuid] {
				chain[cursor.uuid] = true
				if idx, ok := uuidIndex[cursor.parentUUID]; ok {
					cursor = records[idx]
				} else {
					break
				}
			}
			break
		}
	}
	return chain
}

func parseRecords(text, sessionID string) ([]record, map[string]int) {
	var records []record
	uuidIndex := map[string]int{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			continue
		}
		if r["sessionId"] != sessionID || truthy(r["isSidechain"]) {
			continue
		}
		rec := record{raw: r}
		rec.uuid, _ = r["uuid"].(string)
		rec.parentUUID, _ = r["parentUuid"].(string)
		if rec.uuid != "" {
			uuidIndex[rec.uuid] = len(records)
		}
		records = append(records, rec)
	}
	return records, uuidIndex
}

// ParseContext 取活动分支上最近一个 assistant 回合的 token 用量与模型。
func ParseContext(text, sessionID string) (*contract.ContextUse, string) {
	records, uuidIndex := parseRecords(text, sessionID)
	chain := activeChain(records, uuidIndex)
	model := ""
	for i := len(records) - 1; i >= 0; i-- {
		r := records[i]
		if r.raw["type"] != "assistant" || !chain[r.uuid] {
			continue
		}
		if idx, ok := uuidIndex[r.uuid]; !ok || idx != i {
			continue
		}
		m := obj(r.raw["message"])
		if model == "" {
			model, _ = m["model"].(string)
		}
		u := obj(m["usage"])
		if u == nil {
			continue
		}
		in, _ := u["input_tokens"].(float64)
		if in <= 0 {
			continue
		}
		cc, _ := u["cache_creation_input_tokens"].(float64)
		cr, _ := u["cache_read_input_tokens"].(float64)
		out, _ := u["output_tokens"].(float64)
		used := int64(in + cc + cr + out)
		if used <= 0 {
			continue
		}
		var limit int64 = 200_000
		if strings.HasPrefix(strings.TrimSpace(model), "glm") || strings.HasSuffix(strings.TrimSpace(model), "[1m]") {
			limit = 1_000_000
		}
		return &contract.ContextUse{Used: used, Limit: limit}, model
	}
	return nil, model
}

// ── 屏幕状态解析 ─────────────────────────────────────────────────────────────

// ScreenText 把 iTerm 报告的 NUL（从未写过的单元格）还原成空格：
// Claude 的菜单靠移动光标留空隙，而不是打印空格。
func ScreenText(text string) string {
	return strings.ReplaceAll(text, "\x00", " ")
}

var (
	menuOptionRe = regexp.MustCompile(`^(?:([❯›>])\s*)?([1-9])[.)]\s+(.+?)\s*$`)
	separatorRe  = regexp.MustCompile(`^[─━═-]{3,}`)
	spinnerRe    = regexp.MustCompile(`^\s*[^\s\w]\s+.*…\s*\((?:\d+h\s*)?(?:\d+m\s*)?\d+s\b`)
	escRe        = regexp.MustCompile(`(?i)esc to interrupt`)
	// 状态行两种格式：有/无后台 shell。
	//   ⏵⏵ bypass permissions on (shift+tab to cycle)
	//   ⏵⏵ bypass permissions on · 1 shell · ↓ to manage
	modeRe     = regexp.MustCompile(`(?i)([a-z][a-z -]+?)\s+on\b.*(?:shift\+tab|↓ to manage|to cycle)`)
	modeHintRe = regexp.MustCompile(`(?i)\? *for shortcuts|shift\+tab to cycle`)
	menuRe     = regexp.MustCompile(`(?i)enter to (select|confirm)|↑/↓|arrow keys to navigate|esc to (cancel|go back)`)
	boxTopRe   = regexp.MustCompile(`^[╭┌─━═]`)
)

var cleanRe = regexp.MustCompile(`^[\s│┃|]+|[\s│┃|]+$`)

// LivePrompt 解析屏幕底部的 Claude 编号菜单（权限确认、计划批准等）。
func LivePrompt(text string) *contract.ChatPrompt {
	rawLines := strings.Split(text, "\n")
	if len(rawLines) > 60 {
		rawLines = rawLines[len(rawLines)-60:]
	}
	lines := make([]string, len(rawLines))
	for i, l := range rawLines {
		lines[i] = cleanRe.ReplaceAllString(l, "")
	}
	end := -1
	for i := len(lines) - 1; i >= 0; i-- {
		if menuOptionRe.MatchString(lines[i]) {
			end = i
			break
		}
	}
	if end < 0 || len(lines)-1-end > 8 {
		return nil
	}
	hasOption := func(from, to int) bool {
		for i := from; i < to && i < len(lines); i++ {
			if menuOptionRe.MatchString(lines[i]) {
				return true
			}
		}
		return false
	}
	start := end
	for i := end; i >= 0 && end-i < 40; i-- {
		if menuOptionRe.MatchString(lines[i]) {
			start = i
		} else if lines[i] == "" {
			break
		} else if separatorRe.MatchString(lines[i]) && !hasOption(max(0, i-6), i) {
			break
		}
	}
	var options []contract.PromptOption
	for _, line := range lines[start : end+1] {
		if m := menuOptionRe.FindStringSubmatch(line); m != nil {
			options = append(options, contract.PromptOption{Key: m[2], Label: m[3], Selected: m[1] != ""})
		} else if len(options) > 0 && line != "" && !separatorRe.MatchString(line) {
			last := &options[len(options)-1]
			if last.Detail != "" {
				last.Detail += " " + line
			} else {
				last.Detail = line
			}
		}
	}
	if len(options) < 2 {
		return nil
	}
	anySelected := false
	for i, o := range options {
		if o.Selected {
			anySelected = true
		}
		if o.Key != fmt.Sprintf("%d", i+1) {
			return nil
		}
	}
	if !anySelected {
		return nil
	}
	q := start - 1
	for q >= 0 && lines[q] == "" {
		q--
	}
	questionStart := 0
	for i := q; i >= 0; i-- {
		if lines[i] == "" || separatorRe.MatchString(lines[i]) {
			questionStart = i + 1
			break
		}
	}
	question := strings.TrimSpace(strings.Join(lines[questionStart:q+1], "\n"))
	if len(question) > 2000 {
		question = question[:2000]
	}
	contextStart := questionStart
	for contextStart > 0 && questionStart-contextStart < 20 && !boxTopRe.MatchString(lines[contextStart-1]) {
		contextStart--
	}
	contextText := strings.TrimSpace(strings.Join(lines[contextStart:end+1], "\n"))
	contextText = regexp.MustCompile(`\n{3,}`).ReplaceAllString(contextText, "\n\n")
	if len(contextText) > 3000 {
		contextText = contextText[:3000]
	}
	for i := range options {
		if len(options[i].Label) > 300 {
			options[i].Label = options[i].Label[:300]
		}
		if len(options[i].Detail) > 300 {
			options[i].Detail = options[i].Detail[:300]
		}
	}
	return &contract.ChatPrompt{Question: question, Options: options, Text: contextText}
}

// Working 判断 Claude 是否在跑一个回合（spinner 行 / esc to interrupt）。
func Working(text string) bool {
	lines := strings.Split(text, "\n")
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	for _, l := range lines {
		if escRe.MatchString(l) || spinnerRe.MatchString(l) {
			return true
		}
	}
	return false
}

var (
	spinnerParenRe = regexp.MustCompile(`^\s*[^\s\w]\s+.*…\s*\(([^)]*)\)`)
	workDurSegRe   = regexp.MustCompile(`^(?:\d+h\s+)?(?:\d+m\s+)?\d+s$`)
)

// WorkStatus 从工作中 spinner 行的括号内容里取时长与 token 消耗：
//
//	● Unfurling… (3m 3s · ↓ 12.6k tokens · deep in thought)
//
// 段以 "·" 分隔；两段都取不到时返回 nil。
func WorkStatus(text string) *contract.WorkStatus {
	lines := strings.Split(text, "\n")
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	var st contract.WorkStatus
	for _, l := range lines {
		m := spinnerParenRe.FindStringSubmatch(l)
		if m == nil {
			continue
		}
		for _, seg := range strings.Split(m[1], "·") {
			seg = strings.TrimSpace(seg)
			if st.Duration == "" && workDurSegRe.MatchString(seg) {
				st.Duration = seg
			}
			if st.Tokens == "" && strings.HasSuffix(seg, "tokens") {
				st.Tokens = seg
			}
		}
	}
	if st.Duration == "" && st.Tokens == "" {
		return nil
	}
	return &st
}

// Mode 读取 Claude 输入框上方的模式（plan mode / accept edits…）。
// 输入区不在屏幕上（如菜单打开）时返回空。
func Mode(text string) string {
	lines := strings.Split(text, "\n")
	if len(lines) > 12 {
		lines = lines[len(lines)-12:]
	}
	for i := len(lines) - 1; i >= 0; i-- {
		if m := modeRe.FindStringSubmatch(lines[i]); m != nil {
			return strings.ToLower(strings.TrimSpace(m[1]))
		}
	}
	for _, l := range lines {
		if modeHintRe.MatchString(l) {
			return "default"
		}
	}
	return ""
}

// Menu 判断屏幕上是否有等待方向键的选择菜单。
func Menu(text string) bool {
	lines := strings.Split(text, "\n")
	if len(lines) > 8 {
		lines = lines[len(lines)-8:]
	}
	for _, l := range lines {
		if menuRe.MatchString(l) {
			return true
		}
	}
	return false
}

var (
	shellCountRe = regexp.MustCompile(`\b(\d+)\s+shells?\b`)
	agentCountRe = regexp.MustCompile(`\b(\d+)\s+agents?\b`)
)

// TaskCounts 从状态行解析后台任务计数（"· 1 shell · ↓ to manage"）。
func TaskCounts(text string) (shells, agents int) {
	lines := strings.Split(text, "\n")
	if len(lines) > 12 {
		lines = lines[len(lines)-12:]
	}
	for _, l := range lines {
		if m := shellCountRe.FindStringSubmatch(l); m != nil {
			shells = atoiPositive(m[1])
		}
		if m := agentCountRe.FindStringSubmatch(l); m != nil {
			agents = atoiPositive(m[1])
		}
	}
	return shells, agents
}

func atoiPositive(s string) int {
	n := 0
	for _, c := range s {
		if c < '0' || c > '9' {
			return 0
		}
		n = n*10 + int(c-'0')
	}
	return n
}

var trustMarkerRe = regexp.MustCompile(`(?i)trust (?:the files|this folder|files in)`)

var trustFooterRe = regexp.MustCompile(`(?i)enter to confirm`)

// TrustDialog 识别 Claude Code 首次进入文件夹的信任对话，
// 转成 ChatPrompt（聊天视图渲染成按钮）。
// 必须同时看到活动的 footer（enter to confirm）：对话被确认/退出后
// 其文本仍留在滚动缓冲里，仅凭选项行会误报。
// 选项顺序与光标位置以屏幕为准：claude 2.1 起无编号且 No 在前、
// 光标默认停在 No 上，按固定顺序输出会把显示和应答一起做反。
func TrustDialog(screen string) *contract.ChatPrompt {
	lines := strings.Split(screen, "\n")
	if len(lines) > 20 {
		lines = lines[len(lines)-20:]
	}
	found := false
	for _, l := range lines {
		if trustMarkerRe.MatchString(l) {
			found = true
			break
		}
	}
	if !found {
		return nil
	}
	footer := false
	for _, l := range lines[max(0, len(lines)-5):] {
		if trustFooterRe.MatchString(l) {
			footer = true
			break
		}
	}
	if !footer {
		return nil
	}
	var options []contract.PromptOption
	for _, l := range lines {
		var key, label string
		switch {
		case strings.Contains(l, "Yes, I trust"):
			key, label = "yes", "Yes, I trust this folder"
		case strings.Contains(l, "No, exit"):
			key, label = "no", "No, exit"
		default:
			continue
		}
		options = append(options, contract.PromptOption{Key: key, Label: label, Selected: strings.Contains(l, "❯")})
	}
	if len(options) != 2 {
		return nil
	}
	return &contract.ChatPrompt{
		Question: "是否信任此文件夹？",
		Options:  options,
	}
}
