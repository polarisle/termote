package claude

import (
	"encoding/json"
	"strings"
	"testing"

	"termote/internal/contract"
)

// fixture 拼一份 transcript 文本；每行一个 JSON 记录。
func fixture(lines ...string) string { return strings.Join(lines, "\n") }

func userText(id, parent, text string) string {
	content, _ := json.Marshal(text)
	return `{"sessionId":"S","uuid":"` + id + `","parentUuid":"` + parent + `","type":"user","message":{"role":"user","content":` + string(content) + `}}`
}

func TestParseMessagesBasic(t *testing.T) {
	text := fixture(
		userText("a1", "", "hello"),
		`{"sessionId":"S","uuid":"a2","parentUuid":"a1","type":"assistant","message":{"role":"assistant","model":"m1","content":[{"type":"text","text":"Hi"}]}}`,
		`{"sessionId":"S","uuid":"a3","parentUuid":"a2","type":"assistant","message":{"role":"assistant","model":"m1","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}`,
		`{"sessionId":"S","uuid":"a4","parentUuid":"a3","type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"file1\nfile2"}]}}`,
	)
	msgs := ParseMessages(text, "S")
	if len(msgs) != 3 {
		t.Fatalf("want 3 messages, got %d: %+v", len(msgs), msgs)
	}
	if msgs[0].Role != "user" || msgs[0].Text != "hello" {
		t.Fatalf("first: %+v", msgs[0])
	}
	if msgs[2].Role != "tool" || msgs[2].Name != "Bash" || msgs[2].Status != "completed" || msgs[2].Result != "file1\nfile2" {
		t.Fatalf("tool row: %+v", msgs[2])
	}
}

// 回退（rewind）：同 parent 分支出新旧两条回答，旧分支不在活动链上，不应出现。
func TestParseMessagesRewindExcludesStaleBranch(t *testing.T) {
	text := fixture(
		userText("a1", "", "q"),
		`{"sessionId":"S","uuid":"a2","parentUuid":"a1","type":"assistant","message":{"role":"assistant","model":"m1","content":[{"type":"text","text":"stale answer"}]}}`,
		`{"sessionId":"S","uuid":"a3","parentUuid":"a1","type":"assistant","message":{"role":"assistant","model":"m1","content":[{"type":"text","text":"fresh answer"}]}}`,
	)
	msgs := ParseMessages(text, "S")
	if len(msgs) != 2 {
		t.Fatalf("want 2 messages, got %d: %+v", len(msgs), msgs)
	}
	if msgs[1].Text != "fresh answer" {
		t.Fatalf("last should be fresh: %+v", msgs[1])
	}
}

// tool_use 在活动链上但没有结果：保持 pending。
func TestParseMessagesToolPending(t *testing.T) {
	text := fixture(
		userText("a1", "", "go"),
		`{"sessionId":"S","uuid":"a2","parentUuid":"a1","type":"assistant","message":{"role":"assistant","model":"m1","content":[{"type":"tool_use","id":"t9","name":"Read","input":{"path":"/x"}}]}}`,
	)
	msgs := ParseMessages(text, "S")
	if len(msgs) != 2 || msgs[1].Status != "pending" {
		t.Fatalf("pending tool: %+v", msgs)
	}
}

// 错误的 tool_result：状态 error。
func TestParseMessagesToolError(t *testing.T) {
	text := fixture(
		userText("a1", "", "go"),
		`{"sessionId":"S","uuid":"a2","parentUuid":"a1","type":"assistant","message":{"role":"assistant","model":"m1","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{}}]}}`,
		`{"sessionId":"S","uuid":"a3","parentUuid":"a2","type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","is_error":true,"content":"boom"}]}}`,
	)
	msgs := ParseMessages(text, "S")
	if msgs[1].Status != "error" || msgs[1].Result != "boom" {
		t.Fatalf("error tool: %+v", msgs[1])
	}
}

// isMeta 与 sidechain 记录不进消息流。
func TestParseMessagesSkipsMetaAndSidechain(t *testing.T) {
	text := fixture(
		`{"sessionId":"S","uuid":"m1","isMeta":true,"type":"user","message":{"role":"user","content":"meta noise"}}`,
		`{"sessionId":"OTHER","uuid":"o1","type":"user","message":{"role":"user","content":"other session"}}`,
		`{"sessionId":"S","uuid":"s1","isSidechain":true,"type":"assistant","message":{"role":"assistant","content":"sidechain"}}`,
		userText("a1", "", "real"),
	)
	msgs := ParseMessages(text, "S")
	if len(msgs) != 1 || msgs[0].Text != "real" {
		t.Fatalf("filtered: %+v", msgs)
	}
}

func TestTaggedMessages(t *testing.T) {
	cases := []struct {
		name string
		rec  string
		want func([]contract.ChatMessage) bool
	}{
		{
			name: "bash-input 变 ! 命令",
			rec:  userText("a1", "", "<bash-input>git status</bash-input>"),
			want: func(m []contract.ChatMessage) bool {
				return len(m) == 1 && m[0].Text == "! git status" && m[0].Role == "user"
			},
		},
		{
			name: "command-name 斜杠命令",
			rec:  userText("a1", "", "<command-name>/compact</command-name>"),
			want: func(m []contract.ChatMessage) bool { return len(m) == 1 && m[0].Text == "/compact" },
		},
		{
			name: "bash-stdout 无输出时省略",
			rec:  userText("a1", "", "<bash-stdout>(Bash completed with no output)</bash-stdout>"),
			want: func(m []contract.ChatMessage) bool { return len(m) == 0 },
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			msgs := ParseMessages(fixture(c.rec), "S")
			if !c.want(msgs) {
				t.Fatalf("got %+v", msgs)
			}
		})
	}
}

// task-notification 转成工具消息：Agent/命令/监控分类 + 状态。
func TestParseMessagesTaskNotification(t *testing.T) {
	rec := userText("a1", "", "<task-notification><status>completed</status><summary>Agent \"research\" finished its task</summary><result>all done</result></task-notification>")
	msgs := ParseMessages(fixture(rec), "S")
	if len(msgs) != 1 {
		t.Fatalf("want 1, got %+v", msgs)
	}
	m := msgs[0]
	if m.Role != "tool" || m.Name != "Agent" || m.Text != "research finished its task" || m.Status != "completed" || m.Result != "all done" {
		t.Fatalf("task msg: %+v", m)
	}
}

func TestParseTasksBackgroundShell(t *testing.T) {
	text := fixture(
		`{"sessionId":"S","uuid":"a1","type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"npm run watch","run_in_background":true}}]}}`,
		`{"sessionId":"S","uuid":"a2","parentUuid":"a1","type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"t1","content":"[Background task started] Output is being written to: /tmp/out.123."}]}}`,
		userText("a3", "a2", "<task-notification><status>completed</status><summary>Background command \"npm run watch\" completed</summary><result>built ok</result></task-notification>"),
	)
	tasks := ParseTasks(text, "S")
	if len(tasks) != 1 {
		t.Fatalf("want 1 task, got %+v", tasks)
	}
	task := tasks[0]
	if task.Kind != "shell" || task.Name != "npm run watch" || task.Status != "completed" {
		t.Fatalf("task: %+v", task)
	}
	if task.OutputPath != "/tmp/out.123" {
		t.Fatalf("outputPath: %q", task.OutputPath)
	}
	if task.Result != "built ok" {
		t.Fatalf("result: %q", task.Result)
	}
}

func TestParseTasksAgent(t *testing.T) {
	text := fixture(
		`{"sessionId":"S","uuid":"a1","type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t2","name":"Task","input":{"description":"research","prompt":"do it"}}]}}`,
	)
	tasks := ParseTasks(text, "S")
	if len(tasks) != 1 || tasks[0].Kind != "agent" || tasks[0].Name != "research" || tasks[0].Status != "running" {
		t.Fatalf("agent task: %+v", tasks)
	}
}

func TestParseContext(t *testing.T) {
	mk := func(model string) string {
		return `{"sessionId":"S","uuid":"a1","type":"assistant","message":{"role":"assistant","model":"` + model + `","usage":{"input_tokens":100,"cache_read_input_tokens":50,"output_tokens":10},"content":[{"type":"text","text":"ok"}]}}`
	}
	cu, model := ParseContext(fixture(mk("claude-sonnet-5")), "S")
	if cu == nil || cu.Used != 160 || cu.Limit != 200_000 || model != "claude-sonnet-5" {
		t.Fatalf("context: %+v model=%s", cu, model)
	}
	cu, _ = ParseContext(fixture(mk("glm-4.7")), "S")
	if cu == nil || cu.Limit != 1_000_000 {
		t.Fatalf("glm limit: %+v", cu)
	}
	cu, _ = ParseContext(fixture(mk("claude-opus-5[1m]")), "S")
	if cu == nil || cu.Limit != 1_000_000 {
		t.Fatalf("1m limit: %+v", cu)
	}
}

func TestLivePromptOptions(t *testing.T) {
	screen := "Do you want to proceed?\n" +
		"❯ 1. Yes\n" +
		"  2. No, and tell Claude what to do differently (esc)\n"
	p := LivePrompt(ScreenText(screen))
	if p == nil {
		t.Fatal("expected prompt")
	}
	if p.Question != "Do you want to proceed?" {
		t.Fatalf("question: %q", p.Question)
	}
	if len(p.Options) != 2 || !p.Options[0].Selected || p.Options[1].Selected {
		t.Fatalf("options: %+v", p.Options)
	}
	if p.Options[0].Key != "1" || p.Options[0].Label != "Yes" {
		t.Fatalf("first option: %+v", p.Options[0])
	}
}

func TestTrustDialog(t *testing.T) {
	// claude 2.0 布局：带编号，Yes 在前，光标停在 Yes。
	old := "Do you trust the files in this folder?\n" +
		"❯ 1. Yes, I trust this folder\n" +
		"  2. No, exit\n" +
		"Enter to confirm\n"
	p := TrustDialog(old)
	if p == nil {
		t.Fatal("expected trust dialog (2.0 layout)")
	}
	if len(p.Options) != 2 || p.Options[0].Key != "yes" || !p.Options[0].Selected {
		t.Fatalf("options: %+v", p.Options)
	}
	// claude 2.1 布局：无编号，No 在前，光标停在 No。
	screen := "Trust this folder?\n" +
		"  /Users/will/demo\n" +
		"  Files here can run code without asking.\n" +
		"❯ No, exit\n" +
		"  Yes, I trust this folder\n" +
		"enter to confirm · esc to cancel\n"
	p = TrustDialog(screen)
	if p == nil {
		t.Fatal("expected trust dialog (2.1 layout)")
	}
	if len(p.Options) != 2 || p.Options[0].Key != "no" || p.Options[1].Key != "yes" {
		t.Fatalf("options: %+v", p.Options)
	}
	if !p.Options[0].Selected || p.Options[1].Selected {
		t.Fatalf("cursor should be on No: %+v", p.Options)
	}
	// 没有活动 footer（enter to confirm 被滚走）时不应误报。
	if q := TrustDialog("Do you trust the files in this folder?\n❯ 1. Yes, I trust this folder\n"); q != nil {
		t.Fatalf("stale dialog should be nil: %+v", q)
	}
}

func TestTaskCounts(t *testing.T) {
	s, a := TaskCounts("⏵⏵ bypass permissions on · 2 shells · 1 agent · ↓ to manage")
	if s != 2 || a != 1 {
		t.Fatalf("counts: %d %d", s, a)
	}
}
