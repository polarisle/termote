// Package termstyle 把 iTerm 报告的单元格样式转成前端终端视图的分段：
// 颜色输出为 CSS 值；整个缓冲区出现最多的样式视作默认样式，不输出颜色
// （继承页面主题），其余样式才显式着色；相邻同样式分段合并。
package termstyle

import (
	"fmt"
	"strings"

	"termote/internal/contract"
	"termote/internal/itermapi"
)

// sig 是一段样式的最终呈现签名（颜色已解析为 CSS）。
type sig struct {
	fg, bg              string
	bold, faint, italic bool
	underline, strike   bool
}

func (s sig) empty() bool { return s == sig{} }

// Render 把带样式的行转成契约行。
func Render(lines []itermapi.StyledLine) []contract.TermLine {
	counts := map[sig]int{}
	total := 0
	for _, l := range lines {
		for _, r := range l.Runs {
			s := signature(r.Style)
			counts[s]++
			total++
		}
	}
	var def sig
	if total > 0 {
		best := -1
		for s, n := range counts {
			if n > best {
				best, def = n, s
			}
		}
	}
	out := make([]contract.TermLine, 0, len(lines))
	for _, l := range lines {
		var spans []contract.TermSpan
		for _, r := range l.Runs {
			s := signature(r.Style)
			if s.empty() || s == def {
				// 默认样式（或本就无样式）：不携带颜色，继承主题。
				s = sig{}
			}
			span := contract.TermSpan{
				Text: r.Text, Fg: s.fg, Bg: s.bg,
				Bold: s.bold, Faint: s.faint, Italic: s.italic,
				Underline: s.underline, Strike: s.strike,
			}
			if span.Text == "" {
				continue
			}
			if n := len(spans); n > 0 && sameSpan(spans[n-1], span) {
				spans[n-1].Text += span.Text
				continue
			}
			spans = append(spans, span)
		}
		if spans == nil {
			spans = []contract.TermSpan{{Text: ""}}
		}
		out = append(out, contract.TermLine{Spans: spans, Soft: l.Soft})
	}
	return out
}

// Text 把带样式的行拼成纯文本（软换行拼回一行），供 linkify 与兜底渲染。
func Text(lines []contract.TermLine) string {
	var b strings.Builder
	for _, l := range lines {
		for _, s := range l.Spans {
			b.WriteString(s.Text)
		}
		if !l.Soft {
			b.WriteByte('\n')
		}
	}
	s := strings.TrimRight(b.String(), "\n")
	rows := strings.Split(s, "\n")
	for i := range rows {
		rows[i] = strings.TrimRight(rows[i], " \t")
	}
	return strings.Join(rows, "\n")
}

func sameSpan(a, b contract.TermSpan) bool {
	return a.Fg == b.Fg && a.Bg == b.Bg && a.Bold == b.Bold && a.Faint == b.Faint &&
		a.Italic == b.Italic && a.Underline == b.Underline && a.Strike == b.Strike
}

func signature(st itermapi.CellStyle) sig {
	fg := colorCSS(st.FgRGB, st.FgStd)
	bg := colorCSS(st.BgRGB, st.BgStd)
	if st.Inverse {
		fg, bg = bg, fg
	}
	return sig{
		fg: fg, bg: bg,
		bold: st.Bold, faint: st.Faint, italic: st.Italic,
		underline: st.Underline, strike: st.Strike,
	}
}

func colorCSS(rgb *itermapi.RGBColor, std uint32) string {
	if rgb != nil {
		return fmt.Sprintf("rgb(%d,%d,%d)", rgb.R, rgb.G, rgb.B)
	}
	if std == 0 {
		return ""
	}
	return palette(int(std))
}

// base16 是 xterm 前 16 色。
var base16 = [16]string{
	"#000000", "#cd0000", "#00cd00", "#cdcd00", "#0000ee", "#cd00cd", "#00cdcd", "#e5e5e5",
	"#7f7f7f", "#ff0000", "#00ff00", "#ffff00", "#5c5cff", "#ff00ff", "#00ffff", "#ffffff",
}

var cubeSteps = [6]int{0, 95, 135, 175, 215, 255}

// palette 把 0-255 标准色索引转成 CSS 颜色（xterm 256 色方案）。
func palette(i int) string {
	switch {
	case i < 16:
		return base16[i]
	case i < 232:
		i -= 16
		return fmt.Sprintf("rgb(%d,%d,%d)", cubeSteps[i/36], cubeSteps[(i%36)/6], cubeSteps[i%6])
	default:
		v := 8 + (i-232)*10
		return fmt.Sprintf("rgb(%d,%d,%d)", v, v, v)
	}
}
