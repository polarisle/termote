package claude

import "testing"

// 样本取自 CC 2.1.358 实机屏幕（2026-12）。

const rewindListSample = `✻ Cooked for 3s · done 8:31 AM
▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔▔
  Rewind

  Restore the code and/or conversation to the point before…

    回复 ok 两个字母即可，不要多说
    No code changes

    只回复数字 1
    No code changes

    只回复数字 2
    No code changes

  ❯ (current)



  ↑/↓ to navigate · enter to continue · esc to cancel`

const rewindListChangedSample = `  Rewind

  Restore the code and/or conversation to the point before…

    创建文件 /tmp/termote-rewind-test.txt 内容为 hello
    No code changes

    创建文件 ~/termote-rewind-test.txt 内容为 hello
    termote-rewind-test.txt +1

  ❯ (current)



  ↑/↓ to navigate · enter to continue · esc to cancel`

const rewindListCursorMoved = `  Rewind

  Restore the code and/or conversation to the point before…

    回复 ok 两个字母即可，不要多说
    No code changes

  ❯ 只回复数字 1
    No code changes

    只回复数字 2
    No code changes

    (current)



  ↑/↓ to navigate · enter to continue · esc to cancel`

// 对话回显里也有一行 "Restore the code"：列表应取最后一次出现。
const rewindListEchoAbove = `⏺ let us Restore the code first
  Rewrite the parser

  Rewind

  Restore the code and/or conversation to the point before…

    消息甲
    No code changes

  ❯ (current)

  ↑/↓ to navigate · enter to continue · esc to cancel`

const followupNoChanges = `  Restore to the point before you sent this message:

  │ 只回复数字 2
  │ (2m ago)

  The conversation goes back to before this message.
  The code will be unchanged.

  ❯ 1. Restore conversation
    2. Summarize from here
    3. Summarize up to here
    4. Never mind

  enter to confirm · esc to go back`

const followupWithChanges = `  Restore to the point before you sent this message:

  │ 创建文件 ~/termote-rewind-test.txt 内容为 hello
  │ (27s ago)

  The conversation goes back to before this message.
  The code will be restored -1 in termote-rewind-test.txt.

  ❯ 1. Restore code and conversation
    2. Restore conversation
    3. Restore code
    4. Summarize from here
  ↓ 5. Summarize up to here

  ⚠ Restored files go back whole, losing later changes by anyone.
  enter to confirm · esc to go back`

func TestParseRewindList(t *testing.T) {
	cases := []struct {
		name    string
		screen  string
		entries int
		cursor  int
	}{
		{"无改动列表", rewindListSample, 4, 3},
		{"带 diffstat 列表", rewindListChangedSample, 3, 2},
		{"光标移到消息条目", rewindListCursorMoved, 4, 1},
		{"上方有同文案回显", rewindListEchoAbove, 2, 1},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			entries, cursor := parseRewindList(c.screen)
			if len(entries) != c.entries {
				t.Fatalf("条目数 = %d, want %d: %+v", len(entries), c.entries, entries)
			}
			if cursor != c.cursor {
				t.Fatalf("光标 = %d, want %d", cursor, c.cursor)
			}
			if entries[c.cursor].text != currentMark && entries[c.cursor].cursor != true {
				t.Fatalf("光标条目缺 ❯ 标记: %+v", entries[c.cursor])
			}
		})
	}
}

func TestParseRewindListNoMenu(t *testing.T) {
	if entries, cursor := parseRewindList("❯ 空闲输入框\n\n➜ termote | master"); cursor != -1 || entries != nil {
		t.Fatalf("没有列表时应返回 nil/-1: %+v %d", entries, cursor)
	}
}

func TestFindRewindTarget(t *testing.T) {
	entries, _ := parseRewindList(rewindListSample)
	if i := findRewindTarget(entries, "只回复数字 1"); i != 1 {
		t.Fatalf("目标条目 = %d, want 1", i)
	}
	if i := findRewindTarget(entries, "只回复数字 2"); i != 2 {
		t.Fatalf("目标条目 = %d, want 2", i)
	}
	if i := findRewindTarget(entries, "完全不存在的消息内容"); i != -1 {
		t.Fatalf("找不到时应返回 -1, got %d", i)
	}
}

func TestFindRewindTargetTruncated(t *testing.T) {
	// CC 截断长消息：条目文本是目标的前缀（… 已被 normalizeText 去掉）。
	entries := []rewindEntry{{text: normalizeText("这是一个非常长的消息前半部分…")}}
	if i := findRewindTarget(entries, "这是一个非常长的消息前半部分后面还有很多内容"); i != 0 {
		t.Fatalf("截断条目应能匹配, got %d", i)
	}
}

func TestPickRestoreDigit(t *testing.T) {
	cases := []struct {
		name   string
		screen string
		mode   string
		want   string
	}{
		{"无改动+chat", followupNoChanges, "chat", "1"},
		{"无改动+code（没有代码可回，退回只回对话）", followupNoChanges, "code", "1"},
		{"有改动+chat（只回对话）", followupWithChanges, "chat", "2"},
		{"有改动+code（代码+对话）", followupWithChanges, "code", "1"},
		{"默认模式按 chat 处理", followupWithChanges, "", "2"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := pickRestoreDigit(parseFollowup(c.screen), c.mode); got != c.want {
				t.Fatalf("数字键 = %q, want %q", got, c.want)
			}
		})
	}
}

func TestParseFollowupAbsent(t *testing.T) {
	if opts := parseFollowup(rewindListSample); opts != nil {
		t.Fatalf("列表屏没有追问菜单: %+v", opts)
	}
}
