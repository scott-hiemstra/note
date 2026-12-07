package main

import (
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/tview"
)

// overlay floats a child primitive above the main UI, either centred or at a
// position, and swallows mouse clicks outside it.
type overlay struct {
	*tview.Box
	child     tview.Primitive
	w, h      int
	x, y      int // x < 0: centred
	onOutside func()
	onEsc     func()
	onMove    func(x, y int)
}

func newOverlay(child tview.Primitive, w, h int) *overlay {
	return &overlay{Box: tview.NewBox(), child: child, w: w, h: h, x: -1}
}

func (o *overlay) Draw(screen tcell.Screen) {
	sx, sy, sw, sh := o.GetRect()
	w, h := o.w, o.h
	if w <= 0 || w > sw {
		w = sw
	}
	if h <= 0 || h > sh {
		h = sh
	}
	x, y := o.x, o.y
	if x < 0 {
		x, y = sx+(sw-w)/2, sy+(sh-h)/3
	} else {
		if x+w > sx+sw {
			x = sx + sw - w
		}
		if y+h > sy+sh {
			y = max(sy, y-h+1)
		}
	}
	o.child.SetRect(x, y, w, h)
	o.child.Draw(screen)
}

func (o *overlay) Focus(delegate func(p tview.Primitive)) { delegate(o.child) }
func (o *overlay) HasFocus() bool                         { return o.child.HasFocus() }

func (o *overlay) InputHandler() func(ev *tcell.EventKey, setFocus func(p tview.Primitive)) {
	return func(ev *tcell.EventKey, setFocus func(p tview.Primitive)) {
		if ev.Key() == tcell.KeyEscape && o.onEsc != nil {
			o.onEsc()
			return
		}
		if h := o.child.InputHandler(); h != nil {
			h(ev, setFocus)
		}
	}
}

func (o *overlay) PasteHandler() func(text string, setFocus func(p tview.Primitive)) {
	return func(text string, setFocus func(p tview.Primitive)) {
		if h := o.child.PasteHandler(); h != nil {
			h(text, setFocus)
		}
	}
}

func (o *overlay) MouseHandler() func(action tview.MouseAction, ev *tcell.EventMouse, setFocus func(p tview.Primitive)) (bool, tview.Primitive) {
	return func(action tview.MouseAction, ev *tcell.EventMouse, setFocus func(p tview.Primitive)) (bool, tview.Primitive) {
		x, y := ev.Position()
		cx, cy, cw, ch := o.child.GetRect()
		if x >= cx && x < cx+cw && y >= cy && y < cy+ch {
			if action == tview.MouseMove && o.onMove != nil {
				o.onMove(x, y)
				return true, nil
			}
			if h := o.child.MouseHandler(); h != nil {
				consumed, capture := h(action, ev, setFocus)
				if consumed || capture != nil {
					return true, capture
				}
			}
			return true, nil
		}
		if (action == tview.MouseLeftDown || action == tview.MouseRightDown) && o.onOutside != nil {
			o.onOutside()
		}
		return true, nil
	}
}

// ---------- menus ----------

type menuItem struct {
	label  string
	key    string
	action func()
}

const menuSep = "—"

func (a *App) showMenu(x, y int, title string, items []menuItem) {
	a.closeMenu()
	labelW, keyW := 0, 0
	for _, it := range items {
		labelW = max(labelW, runewidth.StringWidth(it.label))
		keyW = max(keyW, runewidth.StringWidth(it.key))
	}
	inner := labelW + keyW + 4
	list := tview.NewList().ShowSecondaryText(false).SetHighlightFullLine(true).
		SetSelectedBackgroundColor(colSelection).SetSelectedTextColor(tcell.ColorWhite)
	list.SetBorder(true).SetBorderPadding(0, 0, 1, 1)
	if title != "" {
		list.SetTitle(" " + title + " ").SetTitleAlign(tview.AlignLeft)
	}
	for _, it := range items {
		it := it
		if it.label == menuSep {
			list.AddItem("[gray]"+strings.Repeat("─", inner-2), "", 0, nil)
			continue
		}
		label := tview.Escape(it.label) + strings.Repeat(" ", inner-2-runewidth.StringWidth(it.label)-runewidth.StringWidth(it.key)) + "[gray]" + tview.Escape(it.key)
		list.AddItem(label, "", 0, func() {
			a.closeMenu()
			if it.action != nil {
				it.action()
			}
		})
	}
	// skip separators when moving with the keyboard
	last := 0
	list.SetChangedFunc(func(idx int, main, _ string, _ rune) {
		if idx < len(items) && items[idx].label == menuSep {
			if idx > last && idx+1 < len(items) {
				list.SetCurrentItem(idx + 1)
			} else if idx > 0 {
				list.SetCurrentItem(idx - 1)
			}
			return
		}
		last = idx
	})
	ov := newOverlay(list, inner+4, len(items)+2)
	ov.x, ov.y = x, y
	ov.onOutside = a.closeMenu
	ov.onEsc = a.closeMenu
	ov.onMove = func(mx, my int) {
		_, ly, _, _ := list.GetInnerRect()
		if i := my - ly; i >= 0 && i < len(items) && items[i].label != menuSep {
			list.SetCurrentItem(i)
		}
	}
	a.prevFocus = a.tv.GetFocus()
	a.pages.AddPage("menu", ov, true, true)
	a.tv.SetFocus(ov)
}

func (a *App) closeMenu() {
	if a.pages.HasPage("menu") {
		a.pages.RemovePage("menu")
		a.restoreFocus()
	}
}

func (a *App) restoreFocus() {
	if a.prevFocus != nil {
		a.tv.SetFocus(a.prevFocus)
		a.prevFocus = nil
	} else {
		a.tv.SetFocus(a.editor)
	}
}

// ---------- dialogs ----------

func (a *App) modalOpen() bool {
	for _, name := range []string{"menu", "dialog", "search", "help"} {
		if a.pages.HasPage(name) {
			return true
		}
	}
	return false
}

func (a *App) closeDialog() {
	if a.pages.HasPage("dialog") {
		a.pages.RemovePage("dialog")
		a.restoreFocus()
	}
}

// prompt asks for a line of text.
func (a *App) prompt(title, label, initial string, done func(text string)) {
	input := tview.NewInputField().SetLabel(label).SetText(initial).
		SetFieldBackgroundColor(tcell.NewRGBColor(0x30, 0x30, 0x30))
	hint := tview.NewTextView().SetDynamicColors(true).SetText("[gray]Enter = OK · Esc = cancel")
	box := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(nil, 1, 0, false).
		AddItem(input, 1, 0, true).
		AddItem(nil, 1, 0, false).
		AddItem(hint, 1, 0, false)
	box.SetBorder(true).SetTitle(" "+title+" ").SetTitleAlign(tview.AlignLeft).SetBorderPadding(0, 0, 1, 1)
	input.SetDoneFunc(func(k tcell.Key) {
		if k == tcell.KeyEnter {
			text := input.GetText()
			a.closeDialog()
			done(text)
		}
	})
	w := max(56, runewidth.StringWidth(label)+runewidth.StringWidth(initial)+20)
	ov := newOverlay(box, min(w, 90), 6)
	ov.onEsc = a.closeDialog
	if a.prevFocus == nil {
		a.prevFocus = a.tv.GetFocus()
	}
	a.pages.AddPage("dialog", ov, true, true)
	a.tv.SetFocus(ov)
}

// confirm asks a question with buttons; done gets the chosen label ("" if cancelled).
func (a *App) confirm(text string, buttons []string, done func(label string)) {
	m := tview.NewModal().SetText(text).AddButtons(buttons).
		SetDoneFunc(func(_ int, label string) {
			a.closeDialog()
			done(label)
		})
	if a.prevFocus == nil {
		a.prevFocus = a.tv.GetFocus()
	}
	a.pages.AddPage("dialog", m, true, true)
	a.tv.SetFocus(m)
}

// ---------- status bar ----------

type StatusBar struct {
	*tview.Box
	left, right func() string
}

func NewStatusBar(left, right func() string) *StatusBar {
	s := &StatusBar{Box: tview.NewBox(), left: left, right: right}
	s.SetBackgroundColor(tcell.NewRGBColor(0x26, 0x26, 0x26))
	return s
}

func (s *StatusBar) Draw(screen tcell.Screen) {
	s.Box.DrawForSubclass(screen, s)
	x, y, w, _ := s.GetInnerRect()
	r := s.right()
	_, rw := tview.Print(screen, r, x, y, w-1, tview.AlignRight, tcell.ColorSilver)
	tview.Print(screen, " "+s.left(), x, y, w-rw-3, tview.AlignLeft, tcell.ColorWhite)
}
