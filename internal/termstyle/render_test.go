package termstyle

import (
	"testing"

	"termote/internal/itermapi"
)

func TestPalette(t *testing.T) {
	if got := palette(1); got != "#cd0000" {
		t.Fatalf("base16: %s", got)
	}
	if got := palette(196); got != "rgb(255,0,0)" {
		t.Fatalf("cube: %s", got)
	}
	if got := palette(244); got != "rgb(128,128,128)" {
		t.Fatalf("gray: %s", got)
	}
}

// 出现最多的样式视作默认：不输出颜色，继承主题；其余样式着色。
func TestRenderSuppressesModalStyle(t *testing.T) {
	def := itermapi.CellStyle{FgStd: 7}
	hl := itermapi.CellStyle{FgStd: 1, Bold: true}
	lines := []itermapi.StyledLine{{
		Runs: []itermapi.StyledRun{
			{Text: "plain ", Style: def},
			{Text: "red", Style: hl},
			{Text: " more plain", Style: def},
		},
	}}
	out := Render(lines)
	if len(out) != 1 || len(out[0].Spans) != 3 {
		t.Fatalf("spans: %+v", out)
	}
	if out[0].Spans[0].Fg != "" || out[0].Spans[0].Bold {
		t.Fatalf("default span should inherit: %+v", out[0].Spans[0])
	}
	if out[0].Spans[1].Fg != "#cd0000" || !out[0].Spans[1].Bold {
		t.Fatalf("highlight span: %+v", out[0].Spans[1])
	}
}

// 相邻同样式分段合并成一段。
func TestRenderMergesAdjacent(t *testing.T) {
	s := itermapi.CellStyle{FgStd: 2}
	lines := []itermapi.StyledLine{{
		Runs: []itermapi.StyledRun{
			{Text: "ab", Style: s},
			{Text: "cd", Style: s},
		},
	}}
	out := Render(lines)
	if len(out[0].Spans) != 1 || out[0].Spans[0].Text != "abcd" {
		t.Fatalf("spans: %+v", out)
	}
}

// inverse 交换前景与背景；RGB 优先于标准色。
// 附一段普通文本，避免被“唯一样式即默认样式”的抑制规则吞掉。
func TestRenderInverseAndRGB(t *testing.T) {
	lines := []itermapi.StyledLine{{
		Runs: []itermapi.StyledRun{
			{Text: "plain ", Style: itermapi.CellStyle{FgStd: 7}},
			{Text: "x", Style: itermapi.CellStyle{
				FgRGB:   &itermapi.RGBColor{R: 1, G: 2, B: 3},
				BgStd:   4,
				Inverse: true,
			}},
		},
	}}
	out := Render(lines)
	sp := out[0].Spans[1]
	if sp.Fg != "#0000ee" || sp.Bg != "rgb(1,2,3)" {
		t.Fatalf("inverse span: %+v", sp)
	}
}

// Text 把软换行拼回一行、去掉行尾空白（与 Screen 的拼接行为一致）。
func TestTextJoinsSoftLines(t *testing.T) {
	lines := []itermapi.StyledLine{
		{Runs: []itermapi.StyledRun{{Text: "abc", Style: itermapi.CellStyle{}}}, Soft: true},
		{Runs: []itermapi.StyledRun{{Text: "def", Style: itermapi.CellStyle{}}}},
		{Runs: []itermapi.StyledRun{{Text: "x  ", Style: itermapi.CellStyle{}}}},
	}
	out := Render(lines)
	if got := Text(out); got != "abcdef\nx" {
		t.Fatalf("text: %q", got)
	}
}
