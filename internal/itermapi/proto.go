// Package itermapi 是 iTerm2 本地 API 的 Go 客户端。
//
// iTerm2 的 "Python API" 本质是 unix socket 上的 WebSocket（子协议 api.iterm2.com），
// 载荷为 protobuf（proto2）。本文件实现所用到的那部分消息的 wire 编解码，
// 字段号与 iTerm2 公开的 proto/api.proto 一致；proto2 语义下未设置的字段不发送。
package itermapi

import (
	"errors"
	"fmt"
)

var errTruncated = errors.New("itermapi: truncated protobuf")

// ── 编码 ─────────────────────────────────────────────────────────────────────

type encoder struct{ b []byte }

func (e *encoder) varint(v uint64) {
	for v >= 0x80 {
		e.b = append(e.b, byte(v)|0x80)
		v >>= 7
	}
	e.b = append(e.b, byte(v))
}

func (e *encoder) tag(field, wire int) { e.varint(uint64(field)<<3 | uint64(wire)) }

// boolf / intf / strf 跳过零值，等价于 proto2 的 optional 未设置。
func (e *encoder) boolf(field int, v bool) {
	if !v {
		return
	}
	e.tag(field, 0)
	e.b = append(e.b, 1)
}

func (e *encoder) intf(field int, v int64) {
	if v == 0 {
		return
	}
	e.tag(field, 0)
	e.varint(uint64(v))
}

func (e *encoder) strf(field int, v string) {
	if v == "" {
		return
	}
	e.tag(field, 2)
	e.varint(uint64(len(v)))
	e.b = append(e.b, v...)
}

func (e *encoder) msgf(field int, sub []byte) {
	e.tag(field, 2)
	e.varint(uint64(len(sub)))
	e.b = append(e.b, sub...)
}

// ── 解码 ─────────────────────────────────────────────────────────────────────

type decoder struct {
	b   []byte
	off int
}

func newDecoder(b []byte) *decoder { return &decoder{b: b} }

func (d *decoder) more() bool { return d.off < len(d.b) }

// next 返回下一个字段的编号与 wire 类型。
func (d *decoder) next() (field, wire int, err error) {
	v, err := d.varint()
	if err != nil {
		return 0, 0, err
	}
	return int(v >> 3), int(v & 7), nil
}

func (d *decoder) varint() (uint64, error) {
	var v uint64
	for shift := uint(0); shift < 64; shift += 7 {
		if d.off >= len(d.b) {
			return 0, errTruncated
		}
		b := d.b[d.off]
		d.off++
		v |= uint64(b&0x7f) << shift
		if b < 0x80 {
			return v, nil
		}
	}
	return 0, errors.New("itermapi: varint too long")
}

// bytes 读取 wire 类型 2 的载荷（字符串或子消息）。
func (d *decoder) bytes() ([]byte, error) {
	n, err := d.varint()
	if err != nil {
		return nil, err
	}
	if n > uint64(len(d.b)-d.off) {
		return nil, errTruncated
	}
	sub := d.b[d.off : d.off+int(n)]
	d.off += int(n)
	return sub, nil
}

func (d *decoder) str() (string, error) {
	b, err := d.bytes()
	return string(b), err
}

func (d *decoder) skip(wire int) error {
	switch wire {
	case 0:
		_, err := d.varint()
		return err
	case 1:
		if len(d.b)-d.off < 8 {
			return errTruncated
		}
		d.off += 8
		return nil
	case 2:
		_, err := d.bytes()
		return err
	case 5:
		if len(d.b)-d.off < 4 {
			return errTruncated
		}
		d.off += 4
		return nil
	default:
		return fmt.Errorf("itermapi: unsupported wire type %d", wire)
	}
}

// ── 请求编码 ─────────────────────────────────────────────────────────────────

// ClientOriginatedMessage 字段号。
const (
	fieldGetBuffer     = 100
	fieldNotification  = 103
	fieldListSessions  = 106
	fieldSendText      = 107
	fieldActivate      = 114
	fieldVariable      = 115
	fieldNotifIncoming = 1000 // ServerOriginatedMessage.notification
)

func encodeGetBuffer(session string, trailingLines int, screenOnly, includeStyles bool) []byte {
	var lr encoder
	lr.boolf(1, screenOnly)
	lr.intf(2, int64(trailingLines))
	var req encoder
	req.strf(1, session)
	req.msgf(2, lr.b)
	req.boolf(3, includeStyles) // GetBufferRequest.include_styles
	return req.b
}

func encodeNotification(session string, subscribe bool, notifType int32) []byte {
	var req encoder
	req.strf(1, session)
	req.boolf(2, subscribe)
	req.intf(3, int64(notifType))
	return req.b
}

func encodeListSessions() []byte { return nil }

func encodeSendText(session, text string) []byte {
	var req encoder
	req.strf(1, session)
	req.strf(2, text)
	return req.b
}

func encodeActivate(sessionID string) []byte {
	var app encoder
	app.boolf(2, true) // ignoringOtherApps
	var req encoder
	req.strf(3, sessionID) // oneof identifier: sessionId
	req.boolf(4, true)     // orderWindowFront
	req.boolf(5, true)     // selectTab
	req.boolf(6, true)     // selectSession
	req.msgf(7, app.b)
	return req.b
}

// encodeVariable 请求若干变量的值（iTerm 返回 JSON 编码的字符串）。
// scope 为 sessionId（字段 1）或 tabId（字段 4）。
func encodeVariable(sessionScope, tabScope string, names []string) []byte {
	var req encoder
	req.strf(1, sessionScope)
	req.strf(4, tabScope)
	for _, n := range names {
		req.tag(3, 2)
		req.varint(uint64(len(n)))
		req.b = append(req.b, n...)
	}
	return req.b
}

// ── 响应解码 ─────────────────────────────────────────────────────────────────

// screenUpdateNotificationType 对应 iTerm 的 SCREEN_UPDATE。
const screenUpdateNotificationType = 2

// softEOL 是 LineContents.continuation 的软换行标记。
const softEOL = 2

type bufferLine struct {
	text         string
	continuation int32
	styles       []CellStyle
	cpp          []cppSpec // 每格码点数（宽字符一格多码点）
}

// cppSpec 是 CodePointsPerCell：连续 repeats 个单元格各含 num 个码点。
type cppSpec struct {
	num     int32
	repeats int32
}

// RGBColor 是一个 RGB 颜色（CellStyle 的 fgRgb/bgRgb）。
type RGBColor struct{ R, G, B uint32 }

// CellStyle 是一段单元格的样式。字段号对应 iTerm api.proto 的 CellStyle；
// Repeats 是该样式覆盖的连续单元格数（缺省 1），标准色 0 视为未设置。
type CellStyle struct {
	FgStd, BgStd uint32
	FgRGB, BgRGB *RGBColor
	Bold         bool
	Faint        bool
	Italic       bool
	Underline    bool
	Strike       bool
	Inverse      bool
	Repeats      uint32
}

// StyledRun 是一行里样式相同的一段文本。
type StyledRun struct {
	Text  string
	Style CellStyle
}

// StyledLine 是带样式分段的一行；Soft 为真表示软换行。
type StyledLine struct {
	Runs []StyledRun
	Soft bool
}

func parseGetBuffer(sub []byte) (status int32, lines []bufferLine, numAbove int64, err error) {
	d := newDecoder(sub)
	for d.more() {
		f, w, e := d.next()
		if e != nil {
			return 0, nil, 0, e
		}
		switch {
		case f == 1 && w == 0:
			v, e := d.varint()
			if e != nil {
				return 0, nil, 0, e
			}
			status = int32(v)
		case f == 3 && w == 2:
			lb, e := d.bytes()
			if e != nil {
				return 0, nil, 0, e
			}
			lines = append(lines, parseBufferLine(lb))
		case f == 5 && w == 0: // num_lines_above_screen
			v, e := d.varint()
			if e != nil {
				return 0, nil, 0, e
			}
			numAbove = int64(v)
		default:
			if e := d.skip(w); e != nil {
				return 0, nil, 0, e
			}
		}
	}
	return status, lines, numAbove, nil
}

func parseBufferLine(sub []byte) (l bufferLine) {
	d := newDecoder(sub)
	for d.more() {
		f, w, err := d.next()
		if err != nil {
			return l
		}
		switch {
		case f == 1 && w == 2:
			l.text, _ = d.str()
		case f == 2 && w == 2: // repeated code_points_per_cell
			if cb, err := d.bytes(); err == nil {
				l.cpp = append(l.cpp, parseCpp(cb))
			}
		case f == 3 && w == 0:
			if v, err := d.varint(); err == nil {
				l.continuation = int32(v)
			}
		case f == 4 && w == 2: // repeated style（CellStyle）
			if sb, err := d.bytes(); err == nil {
				l.styles = append(l.styles, parseCellStyle(sb))
			}
		default:
			_ = d.skip(w)
		}
	}
	return l
}

func parseCpp(sub []byte) (s cppSpec) {
	d := newDecoder(sub)
	for d.more() {
		f, w, err := d.next()
		if err != nil {
			return s
		}
		switch {
		case f == 1 && w == 0:
			if v, err := d.varint(); err == nil {
				s.num = int32(v)
			}
		case f == 2 && w == 0:
			if v, err := d.varint(); err == nil {
				s.repeats = int32(v)
			}
		default:
			_ = d.skip(w)
		}
	}
	return s
}

func parseCellStyle(sub []byte) (s CellStyle) {
	d := newDecoder(sub)
	for d.more() {
		f, w, err := d.next()
		if err != nil {
			return s
		}
		switch {
		case f == 1 && w == 0:
			if v, err := d.varint(); err == nil {
				s.FgStd = uint32(v)
			}
		case f == 3 && w == 2:
			if b, err := d.bytes(); err == nil {
				s.FgRGB = ptr(parseRGB(b))
			}
		case f == 5 && w == 0:
			if v, err := d.varint(); err == nil {
				s.BgStd = uint32(v)
			}
		case f == 7 && w == 2:
			if b, err := d.bytes(); err == nil {
				s.BgRGB = ptr(parseRGB(b))
			}
		case f == 9 && w == 0:
			if v, err := d.varint(); err == nil {
				s.Bold = v != 0
			}
		case f == 10 && w == 0:
			if v, err := d.varint(); err == nil {
				s.Faint = v != 0
			}
		case f == 11 && w == 0:
			if v, err := d.varint(); err == nil {
				s.Italic = v != 0
			}
		case f == 13 && w == 0:
			if v, err := d.varint(); err == nil {
				s.Underline = v != 0
			}
		case f == 14 && w == 0:
			if v, err := d.varint(); err == nil {
				s.Strike = v != 0
			}
		case f == 16 && w == 0:
			if v, err := d.varint(); err == nil {
				s.Inverse = v != 0
			}
		case f == 22 && w == 0:
			if v, err := d.varint(); err == nil {
				s.Repeats = uint32(v)
			}
		default:
			_ = d.skip(w)
		}
	}
	return s
}

func parseRGB(sub []byte) (c RGBColor) {
	d := newDecoder(sub)
	for d.more() {
		f, w, err := d.next()
		if err != nil {
			return c
		}
		if w != 0 {
			_ = d.skip(w)
			continue
		}
		v, err := d.varint()
		if err != nil {
			return c
		}
		switch f {
		case 1:
			c.R = uint32(v)
		case 2:
			c.G = uint32(v)
		case 3:
			c.B = uint32(v)
		}
	}
	return c
}

// BuildRuns 把一行的文本、每格码点数与逐格样式对齐成连续分段。
// 样式流覆盖不完的剩余文本归入无样式段；两者数量不匹配时按文本长度截断。
func BuildRuns(text string, cpp []cppSpec, styles []CellStyle) []StyledRun {
	runes := []rune(text)
	var perCell []int32
	for _, s := range cpp {
		r := s.repeats
		if r <= 0 {
			r = 1
		}
		for i := int32(0); i < r; i++ {
			perCell = append(perCell, s.num)
		}
	}
	pos, cell := 0, 0
	var runs []StyledRun
	appendRun := func(from int, st CellStyle) {
		if pos > from {
			runs = append(runs, StyledRun{Text: string(runes[from:pos]), Style: st})
		}
	}
	for _, st := range styles {
		n := int(st.Repeats)
		if n <= 0 {
			n = 1
		}
		from := pos
		for i := 0; i < n && pos < len(runes); i++ {
			c := 1
			if cell < len(perCell) && perCell[cell] > 0 {
				c = int(perCell[cell])
			}
			pos += c
			cell++
			if pos > len(runes) {
				pos = len(runes)
			}
		}
		appendRun(from, st)
	}
	if pos < len(runes) {
		runs = append(runs, StyledRun{Text: string(runes[pos:])})
	}
	return runs
}

// SessionSummary / Tab / Window 对应 ListSessionsResponse 的树。
// 我们只取需要的字段；iTerm 后续新增字段由 skip 吸收。
type SessionSummary struct {
	ID    string
	Title string
}

type splitNode struct {
	links []splitLink
}

type splitLink struct {
	session *SessionSummary
	node    *splitNode
}

type apiTab struct {
	TabID         string
	Root          *splitNode
	Minimized     []SessionSummary
	Floating      []SessionSummary
	ActiveSession string
}

type apiWindow struct {
	Tabs        []apiTab
	WindowID    string
	Number      int32
	SelectedTab string
}

func parseListSessions(sub []byte) ([]apiWindow, error) {
	d := newDecoder(sub)
	var out []apiWindow
	for d.more() {
		f, w, err := d.next()
		if err != nil {
			return nil, err
		}
		if f == 1 && w == 2 {
			wb, err := d.bytes()
			if err != nil {
				return nil, err
			}
			out = append(out, parseWindow(wb))
			continue
		}
		if err := d.skip(w); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func parseWindow(sub []byte) (w apiWindow) {
	d := newDecoder(sub)
	for d.more() {
		f, wt, err := d.next()
		if err != nil {
			return w
		}
		switch {
		case f == 1 && wt == 2: // repeated Tab tabs
			if tb, err := d.bytes(); err == nil {
				w.Tabs = append(w.Tabs, parseTab(tb))
			}
		case f == 2 && wt == 2:
			w.WindowID, _ = d.str()
		case f == 4 && wt == 0:
			if v, err := d.varint(); err == nil {
				w.Number = int32(v)
			}
		case f == 5 && wt == 2:
			w.SelectedTab, _ = d.str()
		default:
			_ = d.skip(wt)
		}
	}
	return w
}

func parseTab(sub []byte) (t apiTab) {
	d := newDecoder(sub)
	for d.more() {
		f, w, err := d.next()
		if err != nil {
			return t
		}
		switch {
		case f == 2 && w == 2:
			t.TabID, _ = d.str()
		case f == 3 && w == 2:
			if nb, err := d.bytes(); err == nil {
				t.Root = parseSplitNode(nb)
			}
		case f == 6 && w == 2: // repeated minimizedSessions
			if mb, err := d.bytes(); err == nil {
				if s := parseSessionSummary(mb); s.ID != "" {
					t.Minimized = append(t.Minimized, s)
				}
			}
		case f == 7 && w == 2:
			t.ActiveSession, _ = d.str()
		case f == 12 && w == 2: // repeated FloatingPane{ session = 1 }
			if fb, err := d.bytes(); err == nil {
				if s := parseFloatingPane(fb); s.ID != "" {
					t.Floating = append(t.Floating, s)
				}
			}
		default:
			_ = d.skip(w)
		}
	}
	return t
}

func parseSplitNode(sub []byte) *splitNode {
	n := &splitNode{}
	d := newDecoder(sub)
	for d.more() {
		f, w, err := d.next()
		if err != nil {
			return n
		}
		if f == 2 && w == 2 { // repeated links
			if lb, err := d.bytes(); err == nil {
				n.links = append(n.links, parseSplitLink(lb))
			}
			continue
		}
		_ = d.skip(w)
	}
	return n
}

func parseSplitLink(sub []byte) splitLink {
	var l splitLink
	d := newDecoder(sub)
	for d.more() {
		f, w, err := d.next()
		if err != nil {
			return l
		}
		switch {
		case f == 1 && w == 2: // SessionSummary
			if sb, err := d.bytes(); err == nil {
				l.session = ptr(parseSessionSummary(sb))
			}
		case f == 2 && w == 2: // SplitTreeNode
			if nb, err := d.bytes(); err == nil {
				l.node = parseSplitNode(nb)
			}
		default:
			_ = d.skip(w)
		}
	}
	return l
}

func parseSessionSummary(sub []byte) (s SessionSummary) {
	d := newDecoder(sub)
	for d.more() {
		f, w, err := d.next()
		if err != nil {
			return s
		}
		switch {
		case f == 1 && w == 2:
			s.ID, _ = d.str()
		case f == 4 && w == 2:
			s.Title, _ = d.str()
		default:
			_ = d.skip(w)
		}
	}
	return s
}

func parseFloatingPane(sub []byte) SessionSummary {
	d := newDecoder(sub)
	for d.more() {
		f, w, err := d.next()
		if err != nil {
			break
		}
		if f == 1 && w == 2 {
			if sb, err := d.bytes(); err == nil {
				return parseSessionSummary(sb)
			}
		}
		_ = d.skip(w)
	}
	return SessionSummary{}
}

func parseVariable(sub []byte) (values []string, err error) {
	d := newDecoder(sub)
	for d.more() {
		f, w, e := d.next()
		if e != nil {
			return nil, e
		}
		if f == 2 && w == 2 {
			v, e := d.str()
			if e != nil {
				return nil, e
			}
			values = append(values, v)
			continue
		}
		if e := d.skip(w); e != nil {
			return nil, e
		}
	}
	return values, nil
}

func ptr[T any](v T) *T { return &v }
