package itermapi

import "testing"

func TestBuildRunsPlain(t *testing.T) {
	runs := BuildRuns("hello", nil, []CellStyle{{Repeats: 5}})
	if len(runs) != 1 || runs[0].Text != "hello" {
		t.Fatalf("runs: %+v", runs)
	}
}

// repeats 压缩：一个样式盖 5 格，拆出整段文本。
func TestBuildRunsRepeats(t *testing.T) {
	runs := BuildRuns("hello", nil, []CellStyle{{Bold: true, Repeats: 5}})
	if len(runs) != 1 || runs[0].Text != "hello" || !runs[0].Style.Bold {
		t.Fatalf("runs: %+v", runs)
	}
}

// 两段样式按格数切分文本。
func TestBuildRunsTwoStyles(t *testing.T) {
	runs := BuildRuns("hello world", nil, []CellStyle{
		{Bold: true, Repeats: 5},
		{FgStd: 1, Repeats: 6},
	})
	if len(runs) != 2 || runs[0].Text != "hello" || runs[1].Text != " world" {
		t.Fatalf("runs: %+v", runs)
	}
	if !runs[0].Style.Bold || runs[1].Style.FgStd != 1 {
		t.Fatalf("styles: %+v", runs)
	}
}

// 一格多码点（emoji + 修饰符）：文本按每格码点数切，不按显示宽度。
func TestBuildRunsMultiCodePointCell(t *testing.T) {
	runs := BuildRuns("👍🏻a", []cppSpec{{num: 2}, {num: 1}}, []CellStyle{
		{Bold: true, Repeats: 1}, // 👍🏻（2 码点 1 格）
		{Repeats: 1},             // a
	})
	if len(runs) != 2 || runs[0].Text != "👍🏻" || runs[1].Text != "a" {
		t.Fatalf("runs: %+v", runs)
	}
	if !runs[0].Style.Bold || runs[1].Style.Bold {
		t.Fatalf("styles: %+v", runs)
	}
}

// 样式流短于文本：剩余文本归入无样式段。
func TestBuildRunsTailWithoutStyle(t *testing.T) {
	runs := BuildRuns("abcdef", nil, []CellStyle{{Bold: true, Repeats: 3}})
	if len(runs) != 2 || runs[0].Text != "abc" || !runs[0].Style.Bold {
		t.Fatalf("runs: %+v", runs)
	}
	if runs[1].Text != "def" || runs[1].Style.Bold {
		t.Fatalf("tail: %+v", runs)
	}
}

// 样式流长于文本：超出部分截断，不越界。
func TestBuildRunsStylesOverrun(t *testing.T) {
	runs := BuildRuns("ab", nil, []CellStyle{{Repeats: 2}, {FgStd: 3, Repeats: 4}})
	if len(runs) != 1 || runs[0].Text != "ab" {
		t.Fatalf("runs: %+v", runs)
	}
}
