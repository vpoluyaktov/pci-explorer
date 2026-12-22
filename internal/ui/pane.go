package ui

import (
	"github.com/unxed/vtinput"
	"github.com/unxed/vtui"
)

type row struct {
	text  string
	style lineStyle
}

// textPane is a read-only, word-wrapped, scrollable view. vtui has no such
// widget: MultiLineEdit does not wrap and has no read-only mode.
type textPane struct {
	vtui.ScreenObject
	doc       document
	rows      []row
	top       int
	wrapWidth int
	bar       *vtui.ScrollBar
	colors    func(lineStyle) uint64
}

func newTextPane(colors func(lineStyle) uint64) *textPane {
	p := &textPane{bar: vtui.NewScrollBar(0, 0, 1), colors: colors}
	p.SetCanFocus(true)
	p.bar.OnScroll = p.scrollTo
	return p
}

// setDocument replaces the content; keep preserves the scroll position.
func (p *textPane) setDocument(doc document, keep bool) {
	p.doc = doc
	if !keep {
		p.top = 0
	}
	p.wrapWidth = 0
	p.layout()
}

func (p *textPane) height() int { return p.Y2 - p.Y1 + 1 }

// layout re-wraps when the width changed. The last column holds the scrollbar.
func (p *textPane) layout() {
	width := p.X2 - p.X1
	if width < 1 {
		return
	}
	if width != p.wrapWidth {
		p.wrapWidth = width
		p.rows = p.rows[:0]
		for _, l := range p.doc {
			indent := min(l.indent, width-1)
			for _, s := range vtui.WrapText(l.text, width-indent) {
				p.rows = append(p.rows, row{text: spaces(indent) + s, style: l.style})
			}
		}
	}
	p.scrollTo(p.top)
}

func spaces(n int) string {
	const pad = "                "
	return pad[:max(0, min(n, len(pad)))]
}

func (p *textPane) maxTop() int { return max(0, len(p.rows)-p.height()) }

func (p *textPane) scrollTo(top int) { p.top = max(0, min(top, p.maxTop())) }

// SetPosition moves the pane and re-wraps its content.
func (p *textPane) SetPosition(x1, y1, x2, y2 int) {
	p.ScreenObject.SetPosition(x1, y1, x2, y2)
	p.layout()
}

func (p *textPane) Show(scr *vtui.ScreenBuf) {
	p.ScreenObject.Show(scr)
	p.DisplayObject(scr)
}

func (p *textPane) DisplayObject(scr *vtui.ScreenBuf) {
	p.layout()
	base := p.colors(styleText)
	scr.FillRect(p.X1, p.Y1, p.X2, p.Y2, ' ', base)
	for i := 0; i < p.height() && p.top+i < len(p.rows); i++ {
		r := p.rows[p.top+i]
		scr.Write(p.X1, p.Y1+i, vtui.StringToCharInfo(r.text, p.colors(r.style)))
	}
	if p.maxTop() > 0 && p.height() > 1 {
		p.bar.SetPosition(p.X2, p.Y1, p.X2, p.Y2)
		p.bar.PgStep = p.height()
		p.bar.SetParams(p.top, 0, p.maxTop())
		p.bar.Show(scr)
	}
}

func (p *textPane) ProcessKey(e *vtinput.InputEvent) bool {
	if !e.KeyDown {
		return false
	}
	switch e.VirtualKeyCode {
	case vtinput.VK_UP:
		p.scrollTo(p.top - 1)
	case vtinput.VK_DOWN:
		p.scrollTo(p.top + 1)
	case vtinput.VK_PRIOR:
		p.scrollTo(p.top - p.height())
	case vtinput.VK_NEXT, vtinput.VK_SPACE:
		p.scrollTo(p.top + p.height())
	case vtinput.VK_HOME:
		p.scrollTo(0)
	case vtinput.VK_END:
		p.scrollTo(p.maxTop())
	default:
		return false
	}
	return true
}

func (p *textPane) ProcessMouse(e *vtinput.InputEvent) bool {
	if e.WheelDirection != 0 {
		step := 3
		if e.WheelDirection > 0 {
			step = -step
		}
		p.scrollTo(p.top + step)
		return true
	}
	if p.maxTop() > 0 && p.bar.ProcessMouse(e) {
		return true
	}
	return vtui.IsMousePress(e)
}
