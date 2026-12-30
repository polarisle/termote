package claude

import (
	"testing"

	"termote/internal/contract"
)

// 样本取自 CC 2.1.358 实机屏幕（2026-12）。

const queuedScreen = `❯ 写一篇 800 字关于秋天的散文

❯ 排队消息甲 xyz111

❯ 排队消息乙 qwe222
  ⎿  Queued · ctrl+enter to send now

● Finagling… (15s · ↓ 649 tokens · still thinking)
  ⎿  Tip: Name sessions with /rename to find them in /resume

────────────────────────────────────────────────────────────────────────────────
❯ Press up to edit queued messages
────────────────────────────────────────────────────────────────────────────────
  ➜ will | 🧠 2% (20k/1000k) | glm-5.3[1m]
  ⏵⏵ auto mode on (shift+tab to cycle) · esc to interrupt`

const queuedScreenOne = `❯ 写一篇 800 字关于秋天的散文

❯ 排队消息甲 xyz111
  ⎿  Queued · ctrl+enter to send now

● Finagling… (7s · ↓ 363 tokens · thinking)`

func msgs(texts ...string) []contract.ChatMessage {
	var out []contract.ChatMessage
	for _, t := range texts {
		out = append(out, contract.ChatMessage{Role: "user", Text: t})
	}
	return out
}

func TestQueuedMessages(t *testing.T) {
	got := QueuedMessages(queuedScreen, msgs("写一篇 800 字关于秋天的散文"))
	if len(got) != 2 || got[0] != "排队消息甲 xyz111" || got[1] != "排队消息乙 qwe222" {
		t.Fatalf("两条排队 = %+v", got)
	}
	got = QueuedMessages(queuedScreenOne, msgs("写一篇 800 字关于秋天的散文"))
	if len(got) != 1 || got[0] != "排队消息甲 xyz111" {
		t.Fatalf("一条排队 = %+v", got)
	}
}

func TestQueuedMessagesNoQueue(t *testing.T) {
	screen := `❯ 只回复数字 1

⏺ 1

✻ Cooked for 3s · done 8:31 AM`
	if got := QueuedMessages(screen, msgs("只回复数字 1")); got != nil {
		t.Fatalf("没有排队块应返回 nil: %+v", got)
	}
}

func TestQueuedMessagesCurrentAlreadyGone(t *testing.T) {
	// transcript 的最后一条 user 消息已不在回显里（屏幕滚动）：不应误报。
	screen := `❯ 排队消息甲 xyz111
  ⎿  Queued · ctrl+enter to send now

● Finagling… (1s · thinking)`
	got := QueuedMessages(screen, msgs("更早的消息", "正在处理的消息"))
	if len(got) != 1 || got[0] != "排队消息甲 xyz111" {
		t.Fatalf("滚动后 = %+v", got)
	}
}
