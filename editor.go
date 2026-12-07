package main

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/mattn/go-runewidth"
	"github.com/rivo/tview"
)

var (
	colSelection   = tcell.NewRGBColor(0x26, 0x4f, 0x78)
	colMatch       = tcell.NewRGBColor(0x6b, 0x55, 0x10)
	styleSelection = tcell.StyleDefault.Background(colSelection)
	styleGutter    = tcell.StyleDefault.Foreground(tcell.NewRGBColor(0x60, 0x60, 0x60))
	styleGutterCur = tcell.StyleDefault.Foreground(tcell.NewRGBColor(0xd0, 0xd0, 0xa0))
)

type seg struct{ start, end int }

// Editor is a text editing widget with soft wrap, selection, mouse support,
// syntax highlighting and an optional vi mode.
type Editor struct {
	*tview.Box
	doc  *Document
	cfg  *Config
	hl   *Highlighter
	clip *Clipboard
	vi   *Vi

	goalX      int
	needScroll bool
	dragging   bool
	search     []rune
	searchFold bool

	textX, textY, textW, textH, gutter int

	OnChange      func()
	OnMessage     func(msg string, isErr bool)
	OnContextMenu func(x, y int)
}

func NewEditor(cfg *Config, hl *Highlighter, clip *Clipboard) *Editor {
	e := &Editor{Box: tview.NewBox(), cfg: cfg, hl: hl, clip: clip, goalX: -1}
	e.vi = NewVi(e)
	e.vi.enabled = cfg.ViMode
	return e
}

func (e *Editor) msg(format string, a ...any) {
	if e.OnMessage != nil {
		e.OnMessage(fmt.Sprintf(format, a...), false)
	}
}

func (e *Editor) errMsg(format string, a ...any) {
	if e.OnMessage != nil {
		e.OnMessage(fmt.Sprintf(format, a...), true)
	}
}

// SetDocument switches the editor to another document (nil for none).
func (e *Editor) SetDocument(d *Document) {
	e.doc = d
	e.goalX = -1
	e.dragging = false
	e.needScroll = true
	e.vi.reset()
}

func (e *Editor) Doc() *Document { return e.doc }

func (e *Editor) buf() *Buffer { return e.doc.Buf }

// ---------- layout ----------

func (e *Editor) layout() {
	x, y, w, h := e.GetInnerRect()
	e.gutter = 0
	if e.cfg.LineNumbers && e.doc != nil {
		e.gutter = len(fmt.Sprint(e.buf().LineCount())) + 2
		if e.gutter < 5 {
			e.gutter = 5
		}
		if e.gutter > w/2 {
			e.gutter = 0
		}
	}
	e.textX, e.textY, e.textW, e.textH = x+e.gutter, y, w-e.gutter, h
	if e.textW < 1 {
		e.textW = 1
	}
}

// widths returns the display width of each rune of a line (tabs expanded).
func (e *Editor) widths(line []rune) []int {
	ws := make([]int, len(line))
	x := 0
	tw := e.cfg.TabWidth
	for i, r := range line {
		w := 1
		if r == '\t' {
			w = tw - x%tw
		} else if rw := runewidth.RuneWidth(r); rw > 1 {
			w = rw
		}
		ws[i] = w
		x += w
	}
	return ws
}

func (e *Editor) segments(row int) []seg {
	line := e.buf().Lines[row]
	w := e.textW
	if !e.cfg.WordWrap || w < 4 || len(line) == 0 {
		return []seg{{0, len(line)}}
	}
	ws := e.widths(line)
	var segs []seg
	start, x, lastSpace := 0, 0, -1
	for i := 0; i < len(line); i++ {
		if x+ws[i] > w && i > start {
			brk := i
			if lastSpace >= start && lastSpace+1 < i {
				brk = lastSpace + 1
			}
			segs = append(segs, seg{start, brk})
			start, x, lastSpace = brk, 0, -1
			for j := brk; j < i; j++ {
				x += ws[j]
				if line[j] == ' ' || line[j] == '\t' {
					lastSpace = j
				}
			}
		}
		if line[i] == ' ' || line[i] == '\t' {
			lastSpace = i
		}
		x += ws[i]
	}
	return append(segs, seg{start, len(line)})
}

// segOf returns the segment index holding column col.
func segOf(segs []seg, col int) int {
	k := 0
	for i, s := range segs {
		if s.start <= col && (s.start < s.end || i == 0) {
			k = i
		}
	}
	return k
}

// visualX returns the x offset of col within its segment (no-wrap: within line).
func (e *Editor) visualX(row, col int) int {
	line := e.buf().Lines[row]
	segs := e.segments(row)
	s := segs[segOf(segs, col)]
	ws := e.widths(line)
	x := 0
	for i := s.start; i < col && i < len(line); i++ {
		x += ws[i]
	}
	return x
}

// colAt maps an x offset inside a segment to a column.
func (e *Editor) colAt(row, segIdx, x int) int {
	line := e.buf().Lines[row]
	segs := e.segments(row)
	if segIdx >= len(segs) {
		segIdx = len(segs) - 1
	}
	s := segs[segIdx]
	ws := e.widths(line)
	acc := 0
	for i := s.start; i < s.end; i++ {
		if acc+ws[i] > x {
			if x-acc > ws[i]/2 && ws[i] > 1 && line[i] != '\t' {
				return i + 1
			}
			return i
		}
		acc += ws[i]
	}
	if segIdx < len(segs)-1 && s.end > s.start {
		return s.end - 1
	}
	return s.end
}

// stepVisual moves n visual rows from (row, seg); negative n moves up.
func (e *Editor) stepVisual(row, sg, n int) (int, int) {
	for n > 0 {
		segs := e.segments(row)
		if sg+1 < len(segs) {
			sg++
		} else if row+1 < e.buf().LineCount() {
			row, sg = row+1, 0
		} else {
			break
		}
		n--
	}
	for n < 0 {
		if sg > 0 {
			sg--
		} else if row > 0 {
			row--
			sg = len(e.segments(row)) - 1
		} else {
			break
		}
		n++
	}
	return row, sg
}

func (e *Editor) cursorSeg() int {
	return segOf(e.segments(e.doc.Cursor.Row), e.doc.Cursor.Col)
}

func (e *Editor) ensureVisible() {
	d := e.doc
	if e.textH <= 0 {
		return
	}
	d.TopRow = min(d.TopRow, e.buf().LineCount()-1)
	if n := len(e.segments(d.TopRow)); d.TopSeg >= n {
		d.TopSeg = n - 1
	}
	cr, cs := d.Cursor.Row, e.cursorSeg()
	if cr < d.TopRow || (cr == d.TopRow && cs < d.TopSeg) {
		d.TopRow, d.TopSeg = cr, cs
	} else {
		// count visual rows from top to cursor, stopping early
		r, s, n := d.TopRow, d.TopSeg, 0
		if cr-r > e.textH {
			n = e.textH
		} else {
			for (r != cr || s != cs) && n < e.textH {
				r, s = e.stepVisual(r, s, 1)
				n++
			}
		}
		if n >= e.textH {
			d.TopRow, d.TopSeg = e.stepVisual(cr, cs, -(e.textH - 1))
		}
	}
	if e.cfg.WordWrap {
		d.LeftCol = 0
	} else {
		x := e.visualX(cr, d.Cursor.Col)
		if x < d.LeftCol {
			d.LeftCol = x
		} else if x >= d.LeftCol+e.textW {
			d.LeftCol = x - e.textW + 1
		}
	}
}

// posAt converts a screen coordinate to a buffer position.
func (e *Editor) posAt(sx, sy int) Pos {
	e.layout()
	d := e.doc
	if sy < e.textY {
		r, s := e.stepVisual(d.TopRow, d.TopSeg, sy-e.textY)
		return Pos{r, e.colAt(r, s, sx-e.textX+d.LeftCol)}
	}
	r, s := d.TopRow, d.TopSeg
	target := sy - e.textY
	for i := 0; i < target; i++ {
		nr, ns := e.stepVisual(r, s, 1)
		if nr == r && ns == s {
			return e.buf().End()
		}
		r, s = nr, ns
	}
	x := sx - e.textX + d.LeftCol
	if x < 0 {
		x = 0
	}
	return Pos{r, e.colAt(r, s, x)}
}

// ---------- drawing ----------

func (e *Editor) Draw(screen tcell.Screen) {
	e.Box.DrawForSubclass(screen, e)
	e.layout()
	x, y, w, h := e.GetInnerRect()
	if e.doc == nil {
		msg := "Select a note on the left, or press Ctrl+N for a new one.   F1 = help"
		tview.Print(screen, msg, x, y+h/2, w, tview.AlignCenter, tcell.ColorGray)
		return
	}
	d := e.doc
	if e.needScroll {
		e.ensureVisible()
		e.needScroll = false
	}
	d.TopRow = max(0, min(d.TopRow, e.buf().LineCount()-1))
	if n := len(e.segments(d.TopRow)); d.TopSeg >= n {
		d.TopSeg = n - 1
	}
	hl := e.highlights()
	selA, selB, hasSel := e.selRange()
	cursor := d.Cursor
	if e.vi.enabled && e.vi.mode != viInsert {
		cursor.Col = min(cursor.Col, max(0, e.buf().LineLen(cursor.Row)-1))
	}
	focused := e.HasFocus()
	cursorShown := false

	r, sg := d.TopRow, d.TopSeg
	for sy := 0; sy < h; sy++ {
		if r >= e.buf().LineCount() {
			break
		}
		line := e.buf().Lines[r]
		segs := e.segments(r)
		if sg >= len(segs) {
			sg = len(segs) - 1
		}
		s := segs[sg]
		if e.gutter > 0 {
			gs := styleGutter
			if r == cursor.Row {
				gs = styleGutterCur
			}
			label := ""
			if sg == 0 {
				label = fmt.Sprintf("%*d ", e.gutter-1, r+1)
			}
			for i := 0; i < e.gutter; i++ {
				ch := ' '
				if i < len(label) {
					ch = rune(label[i])
				}
				screen.SetContent(x+i, y+sy, ch, nil, gs)
			}
		}
		ws := e.widths(line)
		var matches []bool
		if len(e.search) > 0 {
			matches = matchMask(line, e.search, e.searchFold)
		}
		cx := e.textX
		if !e.cfg.WordWrap {
			for i := 0; i < s.start; i++ {
				cx += ws[i]
			}
			cx -= d.LeftCol
		}
		right := x + w
		for i := s.start; i < s.end; i++ {
			st := tcell.StyleDefault
			if hl != nil && r < len(hl) && i < len(hl[r]) {
				st = hl[r][i]
			}
			if matches != nil && matches[i] {
				st = st.Background(colMatch)
			}
			if hasSel && inRange(Pos{r, i}, selA, selB) {
				st = st.Background(colSelection)
			}
			ch := line[i]
			cw := ws[i]
			if ch == '\t' {
				for k := 0; k < cw; k++ {
					if cx+k >= e.textX && cx+k < right {
						screen.SetContent(cx+k, y+sy, ' ', nil, st)
					}
				}
			} else if cx >= e.textX && cx+cw <= right {
				if ch < ' ' {
					ch = '·'
				}
				screen.SetContent(cx, y+sy, ch, nil, st)
			}
			if focused && r == cursor.Row && i == cursor.Col && segOf(segs, cursor.Col) == sg && cx >= e.textX && cx < right {
				screen.ShowCursor(cx, y+sy)
				cursorShown = true
			}
			cx += cw
		}
		lastSeg := sg == len(segs)-1
		if lastSeg && hasSel && r >= selA.Row && r < selB.Row && cx >= e.textX && cx < right {
			screen.SetContent(cx, y+sy, ' ', nil, styleSelection)
		}
		if focused && !cursorShown && r == cursor.Row && cursor.Col >= s.end && lastSeg && cx >= e.textX && cx < right {
			screen.ShowCursor(cx, y+sy)
			cursorShown = true
		}
		nr, ns := e.stepVisual(r, sg, 1)
		if nr == r && ns == sg {
			break
		}
		r, sg = nr, ns
	}
	if focused {
		if e.vi.enabled && e.vi.mode != viInsert {
			screen.SetCursorStyle(tcell.CursorStyleSteadyBlock)
		} else {
			screen.SetCursorStyle(tcell.CursorStyleSteadyBar)
		}
	}
}

func inRange(p, a, b Pos) bool { return !p.Less(a) && p.Less(b) }

func (e *Editor) highlights() [][]tcell.Style {
	d := e.doc
	if d.hlVersion == d.Buf.Version && d.hlOK {
		return d.hl
	}
	if d.Size > maxHighlightBytes {
		return nil
	}
	d.hl = e.hl.Highlight(d.Buf, LanguageFor(d.Path))
	d.hlVersion = d.Buf.Version
	d.hlOK = true
	return d.hl
}

func matchMask(line, pat []rune, fold bool) []bool {
	if len(pat) == 0 || len(pat) > len(line) {
		return nil
	}
	var mask []bool
	for i := 0; i+len(pat) <= len(line); i++ {
		if runesEqualAt(line, i, pat, fold) {
			if mask == nil {
				mask = make([]bool, len(line))
			}
			for k := 0; k < len(pat); k++ {
				mask[i+k] = true
			}
		}
	}
	return mask
}

func runesEqualAt(line []rune, i int, pat []rune, fold bool) bool {
	for k, p := range pat {
		c := line[i+k]
		if c == p {
			continue
		}
		if fold && unicode.ToLower(c) == unicode.ToLower(p) {
			continue
		}
		return false
	}
	return true
}

// ---------- selection & cursor ----------

// selRange returns the selected range [a, b), accounting for vi visual modes.
func (e *Editor) selRange() (Pos, Pos, bool) {
	d := e.doc
	if d == nil {
		return Pos{}, Pos{}, false
	}
	if e.vi.enabled && (e.vi.mode == viVisual || e.vi.mode == viVisualLine) {
		a, b := orderPos(d.Anchor, d.Cursor)
		if e.vi.mode == viVisualLine {
			a.Col = 0
			if b.Row+1 < e.buf().LineCount() {
				b = Pos{b.Row + 1, 0}
			} else {
				b.Col = e.buf().LineLen(b.Row)
			}
		} else if b.Col < e.buf().LineLen(b.Row) {
			b.Col++
		} else if b.Row+1 < e.buf().LineCount() {
			b = Pos{b.Row + 1, 0}
		}
		return a, b, true
	}
	if !d.HasSel || d.Anchor == d.Cursor {
		return d.Cursor, d.Cursor, false
	}
	a, b := orderPos(d.Anchor, d.Cursor)
	return a, b, true
}

func (e *Editor) SelectedText() string {
	a, b, ok := e.selRange()
	if !ok {
		return ""
	}
	return e.buf().TextRange(a, b)
}

// moveTo moves the cursor, extending the selection when extend is true.
func (e *Editor) moveTo(p Pos, extend bool) {
	d := e.doc
	p = e.buf().Clamp(p)
	if extend {
		if !d.HasSel {
			d.Anchor = d.Cursor
			d.HasSel = true
		}
	} else {
		d.HasSel = false
	}
	d.Cursor = p
	if d.HasSel && d.Anchor == d.Cursor && !e.vi.inVisual() {
		d.HasSel = false
	}
	e.needScroll = true
}

func (e *Editor) SelectAll() {
	e.doc.Anchor = Pos{0, 0}
	e.doc.Cursor = e.buf().End()
	e.doc.HasSel = true
	e.needScroll = true
}

func (e *Editor) SetCursor(p Pos) {
	e.doc.HasSel = false
	e.doc.Cursor = e.buf().Clamp(p)
	e.goalX = -1
	e.needScroll = true
}

func (e *Editor) Select(a, b Pos) {
	e.doc.Anchor = e.buf().Clamp(a)
	e.doc.Cursor = e.buf().Clamp(b)
	e.doc.HasSel = a != b
	e.needScroll = true
}

func (e *Editor) verticalMove(n int, extend bool) {
	d := e.doc
	e.layout()
	if e.goalX < 0 {
		e.goalX = e.visualX(d.Cursor.Row, d.Cursor.Col)
	}
	r, s := e.stepVisual(d.Cursor.Row, e.cursorSeg(), n)
	goal := e.goalX
	e.moveTo(Pos{r, e.colAt(r, s, goal)}, extend)
	e.goalX = goal
}

func isWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

func (e *Editor) wordLeft(p Pos) Pos {
	if p.Col == 0 {
		if p.Row == 0 {
			return p
		}
		return Pos{p.Row - 1, e.buf().LineLen(p.Row - 1)}
	}
	line := e.buf().Lines[p.Row]
	i := p.Col
	for i > 0 && unicode.IsSpace(line[i-1]) {
		i--
	}
	if i > 0 && isWordRune(line[i-1]) {
		for i > 0 && isWordRune(line[i-1]) {
			i--
		}
	} else {
		for i > 0 && !isWordRune(line[i-1]) && !unicode.IsSpace(line[i-1]) {
			i--
		}
	}
	return Pos{p.Row, i}
}

func (e *Editor) wordRight(p Pos) Pos {
	line := e.buf().Lines[p.Row]
	if p.Col >= len(line) {
		if p.Row+1 >= e.buf().LineCount() {
			return p
		}
		return Pos{p.Row + 1, 0}
	}
	i := p.Col
	if isWordRune(line[i]) {
		for i < len(line) && isWordRune(line[i]) {
			i++
		}
	} else if !unicode.IsSpace(line[i]) {
		for i < len(line) && !isWordRune(line[i]) && !unicode.IsSpace(line[i]) {
			i++
		}
	}
	for i < len(line) && unicode.IsSpace(line[i]) {
		i++
	}
	return Pos{p.Row, i}
}

func (e *Editor) wordAt(p Pos) (Pos, Pos) {
	line := e.buf().Lines[p.Row]
	if len(line) == 0 {
		return p, p
	}
	c := min(p.Col, len(line)-1)
	class := func(r rune) int {
		switch {
		case isWordRune(r):
			return 1
		case unicode.IsSpace(r):
			return 0
		}
		return 2
	}
	k := class(line[c])
	a, b := c, c+1
	for a > 0 && class(line[a-1]) == k {
		a--
	}
	for b < len(line) && class(line[b]) == k {
		b++
	}
	return Pos{p.Row, a}, Pos{p.Row, b}
}

// ---------- editing ----------

func (e *Editor) checkpoint(kind string) {
	d := e.doc
	now := time.Now()
	if (kind == "type" || kind == "delete") && kind == d.lastUndoKind && now.Sub(d.lastUndoAt) < 2*time.Second && d.undoMerged < 40 {
		d.undoMerged++
		d.lastUndoAt = now
		return
	}
	d.pushUndo(snapshot{d.Buf.Text(), d.Cursor})
	d.lastUndoKind, d.lastUndoAt, d.undoMerged = kind, now, 0
}

func (e *Editor) breakUndo() { e.doc.lastUndoKind = "" }

func (e *Editor) changed() {
	d := e.doc
	now := time.Now()
	if !d.Dirty {
		d.DirtySince = now
	}
	d.Dirty = true
	d.LastEdit = now
	e.needScroll = true
	e.goalX = -1
	if e.OnChange != nil {
		e.OnChange()
	}
}

func (e *Editor) readOnly() bool {
	if e.doc.ReadOnly {
		e.errMsg("Read-only: %s", e.doc.Note)
		return true
	}
	return false
}

// replace swaps the range [a,b) for text and puts the cursor after it.
func (e *Editor) replace(a, b Pos, text, kind string) Pos {
	if e.readOnly() {
		return e.doc.Cursor
	}
	e.checkpoint(kind)
	a, b = orderPos(a, b)
	e.buf().Delete(a, b)
	end := e.buf().Insert(a, text)
	e.doc.Cursor = end
	e.doc.HasSel = false
	e.changed()
	return end
}

// InsertText replaces the selection (if any) with text.
func (e *Editor) InsertText(text, kind string) {
	a, b, _ := e.selRange()
	e.replace(a, b, text, kind)
}

func (e *Editor) deleteSelection() bool {
	a, b, ok := e.selRange()
	if !ok {
		return false
	}
	e.replace(a, b, "", "other")
	return true
}

func (e *Editor) Undo() {
	d := e.doc
	if len(d.undo) == 0 {
		e.msg("Nothing to undo")
		return
	}
	s := d.undo[len(d.undo)-1]
	d.undo = d.undo[:len(d.undo)-1]
	d.redo = append(d.redo, snapshot{d.Buf.Text(), d.Cursor})
	d.Buf.SetText(s.text)
	d.Cursor = d.Buf.Clamp(s.cursor)
	d.HasSel = false
	d.lastUndoKind = ""
	e.changed()
}

func (e *Editor) Redo() {
	d := e.doc
	if len(d.redo) == 0 {
		e.msg("Nothing to redo")
		return
	}
	s := d.redo[len(d.redo)-1]
	d.redo = d.redo[:len(d.redo)-1]
	d.undo = append(d.undo, snapshot{d.Buf.Text(), d.Cursor})
	d.Buf.SetText(s.text)
	d.Cursor = d.Buf.Clamp(s.cursor)
	d.HasSel = false
	d.lastUndoKind = ""
	e.changed()
}

func (e *Editor) Copy() bool {
	t := e.SelectedText()
	if t == "" {
		return false
	}
	e.clip.Copy(t)
	return true
}

func (e *Editor) Cut() {
	if e.Copy() {
		e.deleteSelection()
	}
}

func (e *Editor) Paste() {
	t := e.clip.Paste()
	if t != "" {
		e.InsertText(t, "other")
	}
}

func (e *Editor) newline() {
	line := e.buf().Lines[e.doc.Cursor.Row]
	ind := leadingWS(string(line[:min(e.doc.Cursor.Col, len(line))]))
	e.InsertText("\n"+ind, "other")
}

func (e *Editor) backspace(word bool) {
	if e.deleteSelection() {
		return
	}
	d := e.doc
	c := d.Cursor
	if c.Col == 0 && c.Row == 0 {
		return
	}
	from := Pos{c.Row, c.Col - 1}
	if c.Col == 0 {
		from = Pos{c.Row - 1, e.buf().LineLen(c.Row - 1)}
	} else if word {
		from = e.wordLeft(c)
	} else if e.cfg.ExpandTabs {
		// in leading whitespace, delete back to the previous tab stop
		line := e.buf().Lines[c.Row]
		if strings.TrimSpace(string(line[:c.Col])) == "" && line[c.Col-1] == ' ' {
			stop := (c.Col - 1) / e.cfg.TabWidth * e.cfg.TabWidth
			from = Pos{c.Row, stop}
		}
	}
	e.replace(from, c, "", "delete")
}

func (e *Editor) deleteForward(word bool) {
	if e.deleteSelection() {
		return
	}
	c := e.doc.Cursor
	to := Pos{c.Row, c.Col + 1}
	if c.Col >= e.buf().LineLen(c.Row) {
		if c.Row+1 >= e.buf().LineCount() {
			return
		}
		to = Pos{c.Row + 1, 0}
	} else if word {
		to = e.wordRight(c)
	}
	e.replace(c, to, "", "delete")
}

// selectedRows returns the first and last row touched by the selection (or cursor).
func (e *Editor) selectedRows() (int, int) {
	a, b, ok := e.selRange()
	if !ok {
		return e.doc.Cursor.Row, e.doc.Cursor.Row
	}
	if b.Col == 0 && b.Row > a.Row {
		return a.Row, b.Row - 1
	}
	return a.Row, b.Row
}

// replaceLines rewrites rows r1..r2 using fn, keeping a whole-line selection.
func (e *Editor) replaceLines(r1, r2 int, fn func(lines []string) []string, keepSel bool) {
	if e.readOnly() {
		return
	}
	lines := make([]string, 0, r2-r1+1)
	for r := r1; r <= r2; r++ {
		lines = append(lines, string(e.buf().Lines[r]))
	}
	out := fn(lines)
	endPos := Pos{r2, e.buf().LineLen(r2)}
	e.replace(Pos{r1, 0}, endPos, strings.Join(out, "\n"), "other")
	if keepSel {
		last := r1 + len(out) - 1
		e.doc.Anchor = Pos{r1, 0}
		e.doc.Cursor = Pos{last, e.buf().LineLen(last)}
		e.doc.HasSel = true
	}
}

func (e *Editor) Indent() {
	r1, r2 := e.selectedRows()
	unit := e.cfg.IndentUnit()
	e.replaceLines(r1, r2, func(ls []string) []string {
		for i, l := range ls {
			if l != "" {
				ls[i] = unit + l
			}
		}
		return ls
	}, !e.vi.inVisual())
}

func (e *Editor) Unindent() {
	r1, r2 := e.selectedRows()
	tw := e.cfg.TabWidth
	e.replaceLines(r1, r2, func(ls []string) []string {
		for i, l := range ls {
			if strings.HasPrefix(l, "\t") {
				ls[i] = l[1:]
				continue
			}
			n := 0
			for n < tw && n < len(l) && l[n] == ' ' {
				n++
			}
			ls[i] = l[n:]
		}
		return ls
	}, !e.vi.inVisual())
}

func (e *Editor) DuplicateLine() {
	r1, r2 := e.selectedRows()
	text := e.buf().TextRange(Pos{r1, 0}, Pos{r2, e.buf().LineLen(r2)})
	c := e.doc.Cursor
	e.replace(Pos{r2, e.buf().LineLen(r2)}, Pos{r2, e.buf().LineLen(r2)}, "\n"+text, "other")
	e.SetCursor(Pos{c.Row + (r2 - r1 + 1), c.Col})
}

func (e *Editor) DeleteLines() {
	r1, r2 := e.selectedRows()
	n := e.buf().LineCount()
	switch {
	case r2+1 < n:
		e.replace(Pos{r1, 0}, Pos{r2 + 1, 0}, "", "other")
	case r1 > 0:
		e.replace(Pos{r1 - 1, e.buf().LineLen(r1 - 1)}, Pos{r2, e.buf().LineLen(r2)}, "", "other")
		e.doc.Cursor = Pos{r1 - 1, 0}
	default:
		e.replace(Pos{0, 0}, e.buf().End(), "", "other")
	}
	e.doc.Cursor = e.buf().Clamp(Pos{e.doc.Cursor.Row, 0})
}

func (e *Editor) MoveLines(dir int) {
	r1, r2 := e.selectedRows()
	if (dir < 0 && r1 == 0) || (dir > 0 && r2+1 >= e.buf().LineCount()) {
		return
	}
	c := e.doc.Cursor
	hadSel := e.doc.HasSel
	a, b := r1, r2
	if dir < 0 {
		a--
	} else {
		b++
	}
	e.replaceLines(a, b, func(ls []string) []string {
		if dir < 0 {
			return append(ls[1:], ls[0])
		}
		return append([]string{ls[len(ls)-1]}, ls[:len(ls)-1]...)
	}, false)
	if hadSel {
		e.Select(Pos{r1 + dir, 0}, Pos{r2 + dir, e.buf().LineLen(r2 + dir)})
	} else {
		e.SetCursor(Pos{c.Row + dir, c.Col})
	}
}

// ---------- formatting ----------

// formatTarget picks what to format: the selection, the whole file for data
// files, or the blank-line-delimited block under the cursor.
func (e *Editor) formatTarget() (Pos, Pos, bool) {
	if a, b, ok := e.selRange(); ok {
		return a, b, true
	}
	switch strings.ToLower(LanguageFor(e.doc.Path)) {
	case "json", "xml", "yaml":
		return Pos{0, 0}, e.buf().End(), true
	}
	r := e.doc.Cursor.Row
	blank := func(r int) bool { return strings.TrimSpace(string(e.buf().Lines[r])) == "" }
	if blank(r) {
		return Pos{}, Pos{}, false
	}
	r1, r2 := r, r
	for r1 > 0 && !blank(r1-1) {
		r1--
	}
	for r2+1 < e.buf().LineCount() && !blank(r2+1) {
		r2++
	}
	return Pos{r1, 0}, Pos{r2, e.buf().LineLen(r2)}, true
}

// Format pretty-prints the target as kind (KindAuto to detect).
func (e *Editor) Format(kind string) {
	if e.doc == nil || e.readOnly() {
		return
	}
	a, b, ok := e.formatTarget()
	if !ok {
		e.errMsg("Nothing to format here: select some text or put the cursor in a block")
		return
	}
	src := e.buf().TextRange(a, b)
	out, got, err := FormatText(src, kind, e.cfg.FormatIndent)
	if err != nil {
		e.errMsg("%v", err)
		return
	}
	e.breakUndo()
	end := e.replace(a, b, out, "other")
	e.breakUndo()
	e.vi.exitVisual()
	e.Select(a, end)
	e.msg("Formatted %s (Ctrl+Z to undo)", got)
}

func (e *Editor) Minify() {
	if e.doc == nil || e.readOnly() {
		return
	}
	a, b, ok := e.formatTarget()
	if !ok {
		e.errMsg("Nothing to minify here")
		return
	}
	out, err := MinifyJSON(e.buf().TextRange(a, b))
	if err != nil {
		e.errMsg("%v", err)
		return
	}
	e.breakUndo()
	end := e.replace(a, b, out, "other")
	e.breakUndo()
	e.vi.exitVisual()
	e.Select(a, end)
	e.msg("Minified JSON")
}

// ---------- search ----------

func (e *Editor) SetSearch(term string) {
	e.search = []rune(term)
	e.searchFold = strings.ToLower(term) == term
}

func (e *Editor) SearchTerm() string { return string(e.search) }

// FindNext moves to the next (or previous) match. If include is true a match
// starting at the cursor counts.
func (e *Editor) FindNext(backward, include bool) bool {
	if e.doc == nil || len(e.search) == 0 {
		return false
	}
	b := e.buf()
	n := b.LineCount()
	start := e.doc.Cursor
	if a, b, ok := e.selRange(); ok {
		if backward {
			start = a
		} else {
			start, include = b, true
		}
	}
	for i := 0; i <= n; i++ {
		var r int
		if backward {
			r = ((start.Row-i)%n + n) % n
		} else {
			r = (start.Row + i) % n
		}
		line := b.Lines[r]
		if backward {
			from := len(line) - len(e.search)
			if i == 0 {
				from = min(from, start.Col-1)
			}
			for c := from; c >= 0; c-- {
				if runesEqualAt(line, c, e.search, e.searchFold) {
					e.foundAt(Pos{r, c})
					return true
				}
			}
		} else {
			from := 0
			if i == 0 {
				from = start.Col
				if !include {
					from++
				}
			}
			for c := from; c+len(e.search) <= len(line); c++ {
				if runesEqualAt(line, c, e.search, e.searchFold) {
					e.foundAt(Pos{r, c})
					return true
				}
			}
		}
	}
	return false
}

func (e *Editor) foundAt(p Pos) {
	if e.vi.enabled && e.vi.mode != viInsert {
		e.vi.exitVisual()
		e.SetCursor(p)
		return
	}
	e.Select(p, Pos{p.Row, p.Col + len(e.search)})
}

// ---------- input ----------

func (e *Editor) InputHandler() func(event *tcell.EventKey, setFocus func(p tview.Primitive)) {
	return e.WrapInputHandler(func(ev *tcell.EventKey, setFocus func(p tview.Primitive)) {
		if e.doc == nil {
			return
		}
		e.layout()
		if e.vi.enabled && e.vi.Handle(ev) {
			return
		}
		e.handleKey(ev)
	})
}

func (e *Editor) handleKey(ev *tcell.EventKey) {
	mod := ev.Modifiers()
	shift := mod&tcell.ModShift != 0
	ctrl := mod&tcell.ModCtrl != 0
	alt := mod&tcell.ModAlt != 0
	d := e.doc
	keepGoal := false
	switch ev.Key() {
	case tcell.KeyLeft:
		if a, _, ok := e.selRange(); ok && !shift {
			e.moveTo(a, false)
		} else if ctrl || alt {
			e.moveTo(e.wordLeft(d.Cursor), shift)
		} else if d.Cursor.Col > 0 {
			e.moveTo(Pos{d.Cursor.Row, d.Cursor.Col - 1}, shift)
		} else if d.Cursor.Row > 0 {
			e.moveTo(Pos{d.Cursor.Row - 1, e.buf().LineLen(d.Cursor.Row - 1)}, shift)
		}
	case tcell.KeyRight:
		if _, b, ok := e.selRange(); ok && !shift {
			e.moveTo(b, false)
		} else if ctrl || alt {
			e.moveTo(e.wordRight(d.Cursor), shift)
		} else if d.Cursor.Col < e.buf().LineLen(d.Cursor.Row) {
			e.moveTo(Pos{d.Cursor.Row, d.Cursor.Col + 1}, shift)
		} else if d.Cursor.Row+1 < e.buf().LineCount() {
			e.moveTo(Pos{d.Cursor.Row + 1, 0}, shift)
		}
	case tcell.KeyUp:
		if alt {
			e.MoveLines(-1)
		} else {
			e.verticalMove(-1, shift)
			keepGoal = true
		}
	case tcell.KeyDown:
		if alt {
			e.MoveLines(1)
		} else {
			e.verticalMove(1, shift)
			keepGoal = true
		}
	case tcell.KeyPgUp:
		e.verticalMove(-(e.textH - 1), shift)
		keepGoal = true
	case tcell.KeyPgDn:
		e.verticalMove(e.textH-1, shift)
		keepGoal = true
	case tcell.KeyHome:
		if ctrl {
			e.moveTo(Pos{0, 0}, shift)
		} else {
			line := e.buf().Lines[d.Cursor.Row]
			first := len(leadingWS(string(line)))
			first = len([]rune(string(line)[:first]))
			col := first
			if d.Cursor.Col == first {
				col = 0
			}
			e.moveTo(Pos{d.Cursor.Row, col}, shift)
		}
	case tcell.KeyEnd:
		if ctrl {
			e.moveTo(e.buf().End(), shift)
		} else {
			e.moveTo(Pos{d.Cursor.Row, e.buf().LineLen(d.Cursor.Row)}, shift)
		}
	case tcell.KeyEnter:
		e.newline()
	case tcell.KeyTab:
		if r1, r2 := e.selectedRows(); r1 != r2 {
			e.Indent()
		} else {
			e.InsertText(e.cfg.IndentUnit(), "type")
		}
	case tcell.KeyBacktab:
		e.Unindent()
	case tcell.KeyBackspace, tcell.KeyBackspace2:
		e.backspace(alt || ctrl)
	case tcell.KeyDelete:
		e.deleteForward(ctrl || alt)
	case tcell.KeyCtrlA:
		e.SelectAll()
	case tcell.KeyCtrlC:
		e.Copy()
	case tcell.KeyCtrlX:
		e.Cut()
	case tcell.KeyCtrlV:
		e.Paste()
	case tcell.KeyCtrlZ:
		e.Undo()
	case tcell.KeyCtrlY:
		e.Redo()
	case tcell.KeyCtrlD:
		e.DuplicateLine()
	case tcell.KeyCtrlK:
		e.DeleteLines()
	case tcell.KeyF3:
		if !e.FindNext(shift, false) && len(e.search) > 0 {
			e.errMsg("Not found: %s", string(e.search))
		}
	case tcell.KeyRune:
		if alt {
			return
		}
		e.InsertText(string(ev.Rune()), "type")
	default:
		return
	}
	if !keepGoal {
		e.goalX = -1
	}
}

func (e *Editor) PasteHandler() func(text string, setFocus func(p tview.Primitive)) {
	return e.WrapPasteHandler(func(text string, setFocus func(p tview.Primitive)) {
		if e.doc == nil {
			return
		}
		text = strings.ReplaceAll(text, "\r\n", "\n")
		text = strings.ReplaceAll(text, "\r", "\n")
		if e.vi.enabled && e.vi.mode != viInsert {
			e.vi.exitVisual()
		}
		e.InsertText(text, "other")
	})
}

func (e *Editor) MouseHandler() func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (bool, tview.Primitive) {
	return e.WrapMouseHandler(func(action tview.MouseAction, event *tcell.EventMouse, setFocus func(p tview.Primitive)) (bool, tview.Primitive) {
		mx, my := event.Position()
		inside := e.InRect(mx, my)
		if e.doc == nil {
			if inside && action == tview.MouseLeftDown {
				setFocus(e)
				return true, nil
			}
			return false, nil
		}
		switch action {
		case tview.MouseLeftDown:
			if !inside {
				return false, nil
			}
			setFocus(e)
			p := e.posAt(mx, my)
			if event.Modifiers()&tcell.ModShift != 0 {
				e.moveTo(p, true)
			} else {
				if e.vi.inVisual() {
					e.vi.exitVisual()
				}
				e.doc.HasSel = false
				e.doc.Cursor = e.buf().Clamp(p)
				e.doc.Anchor = e.doc.Cursor
			}
			e.goalX = -1
			e.dragging = true
			return true, e
		case tview.MouseMove:
			if !e.dragging {
				return false, nil
			}
			if my < e.textY {
				e.scroll(-1)
			} else if my >= e.textY+e.textH {
				e.scroll(1)
			}
			p := e.posAt(mx, max(e.textY, min(my, e.textY+e.textH-1)))
			e.doc.Cursor = p
			e.doc.HasSel = e.doc.Cursor != e.doc.Anchor
			if e.vi.enabled && e.doc.HasSel && e.vi.mode == viNormal {
				e.vi.mode = viVisual
			}
			return true, e
		case tview.MouseLeftUp:
			if e.dragging {
				e.dragging = false
				return true, nil
			}
		case tview.MouseLeftDoubleClick:
			if !inside {
				return false, nil
			}
			a, b := e.wordAt(e.posAt(mx, my))
			e.Select(a, b)
			if e.vi.enabled && a != b {
				e.vi.mode = viVisual
				e.doc.Cursor = Pos{b.Row, b.Col - 1}
			}
			return true, nil
		case tview.MouseRightDown:
			return inside, nil
		case tview.MouseRightClick:
			if !inside {
				return false, nil
			}
			setFocus(e)
			p := e.posAt(mx, my)
			a, b, ok := e.selRange()
			if !ok || !inRange(p, a, b) {
				e.vi.exitVisual()
				e.SetCursor(p)
			}
			if e.OnContextMenu != nil {
				e.OnContextMenu(mx, my)
			}
			return true, nil
		case tview.MouseScrollUp:
			if inside {
				e.scroll(-3)
				return true, nil
			}
		case tview.MouseScrollDown:
			if inside {
				e.scroll(3)
				return true, nil
			}
		}
		return false, nil
	})
}

func (e *Editor) scroll(n int) {
	e.layout()
	d := e.doc
	d.TopRow, d.TopSeg = e.stepVisual(d.TopRow, d.TopSeg, n)
}

// CursorInfo returns 1-based line and column for the status bar.
func (e *Editor) CursorInfo() (int, int) {
	if e.doc == nil {
		return 0, 0
	}
	c := e.doc.Cursor
	return c.Row + 1, c.Col + 1
}
