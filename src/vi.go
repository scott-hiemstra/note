package main

import (
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
)

type viMode int

const (
	viNormal viMode = iota
	viInsert
	viVisual
	viVisualLine
)

// Vi implements a practical subset of vi/vim keys on top of the Editor.
type Vi struct {
	e       *Editor
	enabled bool
	mode    viMode
	pending []rune

	reg     string
	regLine bool

	lastFind     rune
	lastFindKind rune

	// OnPrompt is called for ':', '/' and '?'.
	OnPrompt func(prefix rune)
}

func NewVi(e *Editor) *Vi { return &Vi{e: e} }

func (v *Vi) reset() {
	v.mode = viNormal
	v.pending = nil
}

func (v *Vi) inVisual() bool {
	return v.enabled && (v.mode == viVisual || v.mode == viVisualLine)
}

func (v *Vi) exitVisual() {
	if v.inVisual() {
		v.mode = viNormal
		v.e.doc.HasSel = false
	}
}

func (v *Vi) ModeName() string {
	if !v.enabled {
		return ""
	}
	switch v.mode {
	case viInsert:
		return "INSERT"
	case viVisual:
		return "VISUAL"
	case viVisualLine:
		return "V-LINE"
	}
	if len(v.pending) > 0 {
		return "NORMAL " + string(v.pending)
	}
	return "NORMAL"
}

func (v *Vi) SetEnabled(on bool) {
	v.enabled = on
	v.mode = viNormal
	if !on {
		v.mode = viInsert
	}
	v.pending = nil
	if v.e.doc != nil {
		v.e.doc.HasSel = false
	}
}

func (v *Vi) startInsert() {
	v.mode = viInsert
	v.e.doc.HasSel = false
	v.e.breakUndo()
}

func (v *Vi) clampNormal() {
	d := v.e.doc
	if d == nil || v.mode == viInsert {
		return
	}
	n := d.Buf.LineLen(d.Cursor.Row)
	if d.Cursor.Col >= n {
		d.Cursor.Col = max(0, n-1)
	}
}

// Handle processes a key; it returns false to let the normal editor handle it.
func (v *Vi) Handle(ev *tcell.EventKey) bool {
	e := v.e
	if v.mode == viInsert {
		if ev.Key() == tcell.KeyEscape {
			v.mode = viNormal
			e.breakUndo()
			e.doc.HasSel = false
			if e.doc.Cursor.Col > 0 {
				e.doc.Cursor.Col--
			}
			e.needScroll = true
			return true
		}
		return false
	}
	defer func() {
		v.clampNormal()
		e.needScroll = true
	}()
	var key rune
	switch ev.Key() {
	case tcell.KeyEscape:
		v.pending = nil
		v.exitVisual()
		return true
	case tcell.KeyRune:
		if ev.Modifiers()&tcell.ModAlt != 0 {
			return false
		}
		key = ev.Rune()
	case tcell.KeyLeft, tcell.KeyBackspace, tcell.KeyBackspace2:
		key = 'h'
	case tcell.KeyRight:
		key = 'l'
	case tcell.KeyUp:
		key = 'k'
	case tcell.KeyDown, tcell.KeyEnter:
		key = 'j'
	case tcell.KeyHome:
		key = '0'
	case tcell.KeyEnd:
		key = '$'
	case tcell.KeyDelete:
		key = 'x'
	case tcell.KeyCtrlR:
		e.Redo()
		return true
	case tcell.KeyCtrlD:
		e.verticalMove(e.textH/2, v.inVisual())
		return true
	case tcell.KeyCtrlU:
		e.verticalMove(-e.textH/2, v.inVisual())
		return true
	case tcell.KeyPgDn:
		e.verticalMove(e.textH-1, v.inVisual())
		return true
	case tcell.KeyPgUp:
		e.verticalMove(-(e.textH - 1), v.inVisual())
		return true
	default:
		return false
	}
	v.pending = append(v.pending, key)
	if v.exec(v.pending) {
		v.pending = nil
	}
	return true
}

// ---------- buffer walking ----------

func (v *Vi) b() *Buffer { return v.e.doc.Buf }

func (v *Vi) charAt(p Pos) rune {
	line := v.b().Lines[p.Row]
	if p.Col >= len(line) {
		return '\n'
	}
	return line[p.Col]
}

func (v *Vi) next(p Pos) (Pos, bool) {
	if p.Col < v.b().LineLen(p.Row) {
		return Pos{p.Row, p.Col + 1}, true
	}
	if p.Row+1 < v.b().LineCount() {
		return Pos{p.Row + 1, 0}, true
	}
	return p, false
}

func (v *Vi) prev(p Pos) (Pos, bool) {
	if p.Col > 0 {
		return Pos{p.Row, p.Col - 1}, true
	}
	if p.Row > 0 {
		return Pos{p.Row - 1, v.b().LineLen(p.Row - 1)}, true
	}
	return p, false
}

func charClass(r rune, big bool) int {
	switch {
	case r == '\n' || unicode.IsSpace(r):
		return 0
	case big || isWordRune(r):
		return 1
	}
	return 2
}

func (v *Vi) wordForward(p Pos, big bool) Pos {
	c := charClass(v.charAt(p), big)
	ok := true
	if c != 0 {
		for ok && charClass(v.charAt(p), big) == c && v.charAt(p) != '\n' {
			p, ok = v.next(p)
		}
	}
	for ok {
		ch := v.charAt(p)
		if ch == '\n' {
			p, ok = v.next(p)
			if ok && v.b().LineLen(p.Row) == 0 {
				return p
			}
			continue
		}
		if unicode.IsSpace(ch) {
			p, ok = v.next(p)
			continue
		}
		break
	}
	return p
}

func (v *Vi) wordEnd(p Pos, big bool) Pos {
	p, ok := v.next(p)
	for ok && charClass(v.charAt(p), big) == 0 {
		p, ok = v.next(p)
	}
	c := charClass(v.charAt(p), big)
	for {
		n, ok := v.next(p)
		if !ok || charClass(v.charAt(n), big) != c || v.charAt(n) == '\n' {
			return p
		}
		p = n
	}
}

func (v *Vi) wordBack(p Pos, big bool) Pos {
	p, ok := v.prev(p)
	for ok && charClass(v.charAt(p), big) == 0 {
		if v.charAt(p) == '\n' && v.b().LineLen(p.Row) == 0 {
			return p
		}
		p, ok = v.prev(p)
	}
	c := charClass(v.charAt(p), big)
	for {
		n, ok := v.prev(p)
		if !ok || charClass(v.charAt(n), big) != c || v.charAt(n) == '\n' {
			return p
		}
		p = n
	}
}

func (v *Vi) firstNonBlank(row int) int {
	line := v.b().Lines[row]
	for i, r := range line {
		if r != ' ' && r != '\t' {
			return i
		}
	}
	return 0
}

// ---------- motions ----------

type motion struct {
	to        Pos
	linewise  bool
	inclusive bool
}

const (
	mOK = iota
	mMore
	mBad
)

// motion parses a motion at the start of keys and returns how many keys it used.
func (v *Vi) motion(keys []rune, n int, hasCount bool, op rune) (motion, int, int) {
	d := v.e.doc
	c := d.Cursor
	if len(keys) == 0 {
		return motion{}, 0, mMore
	}
	switch k := keys[0]; k {
	case 'h':
		return motion{to: Pos{c.Row, max(0, c.Col-n)}}, 1, mOK
	case 'l', ' ':
		lim := v.b().LineLen(c.Row)
		if op == 0 {
			lim = max(0, lim-1)
		}
		return motion{to: Pos{c.Row, min(lim, c.Col+n)}}, 1, mOK
	case 'j', 'k':
		if op == 0 && !v.inVisual() || v.mode == viVisual {
			dir := n
			if k == 'k' {
				dir = -n
			}
			// visual rows when wrapping, like gj/gk feels natural for notes
			r := min(max(0, c.Row+dir), v.b().LineCount()-1)
			if v.e.goalX < 0 {
				v.e.goalX = c.Col
			}
			return motion{to: Pos{r, min(v.e.goalX, v.b().LineLen(r))}, linewise: true}, 1, mOK
		}
		r := c.Row + n
		if k == 'k' {
			r = c.Row - n
		}
		r = min(max(0, r), v.b().LineCount()-1)
		return motion{to: Pos{r, c.Col}, linewise: true}, 1, mOK
	case 'w', 'W':
		p := c
		for i := 0; i < n; i++ {
			p = v.wordForward(p, k == 'W')
		}
		if op != 0 && p.Row > c.Row && p.Col <= v.firstNonBlank(p.Row) {
			// dw on the last word of a line stops at the line end
			r := p.Row - 1
			p = Pos{r, v.b().LineLen(r)}
		}
		return motion{to: p}, 1, mOK
	case 'e', 'E':
		p := c
		for i := 0; i < n; i++ {
			p = v.wordEnd(p, k == 'E')
		}
		return motion{to: p, inclusive: true}, 1, mOK
	case 'b', 'B':
		p := c
		for i := 0; i < n; i++ {
			p = v.wordBack(p, k == 'B')
		}
		return motion{to: p}, 1, mOK
	case '0':
		return motion{to: Pos{c.Row, 0}}, 1, mOK
	case '^':
		return motion{to: Pos{c.Row, v.firstNonBlank(c.Row)}}, 1, mOK
	case '$':
		r := min(c.Row+n-1, v.b().LineCount()-1)
		col := v.b().LineLen(r)
		if op == 0 || col > 0 {
			col = max(0, col-1)
		}
		if op != 0 && v.b().LineLen(r) == 0 {
			return motion{to: Pos{r, 0}}, 1, mOK
		}
		return motion{to: Pos{r, col}, inclusive: true}, 1, mOK
	case 'G':
		r := v.b().LineCount() - 1
		if hasCount {
			r = min(n-1, r)
		}
		return motion{to: Pos{r, v.firstNonBlank(r)}, linewise: true}, 1, mOK
	case 'g':
		if len(keys) < 2 {
			return motion{}, 0, mMore
		}
		if keys[1] == 'g' {
			r := 0
			if hasCount {
				r = min(n-1, v.b().LineCount()-1)
			}
			return motion{to: Pos{r, v.firstNonBlank(r)}, linewise: true}, 2, mOK
		}
		if keys[1] == 'e' {
			p := c
			for i := 0; i < n; i++ {
				p = v.wordBack(p, false)
			}
			return motion{to: p, inclusive: true}, 2, mOK
		}
		return motion{}, 0, mBad
	case 'f', 't', 'F', 'T':
		if len(keys) < 2 {
			return motion{}, 0, mMore
		}
		v.lastFind, v.lastFindKind = keys[1], k
		p, ok := v.findChar(k, keys[1], n, false)
		if !ok {
			return motion{}, 0, mBad
		}
		return motion{to: p, inclusive: k == 'f' || k == 't'}, 2, mOK
	case ';', ',':
		if v.lastFindKind == 0 {
			return motion{}, 0, mBad
		}
		kind := v.lastFindKind
		if k == ',' {
			kind = map[rune]rune{'f': 'F', 'F': 'f', 't': 'T', 'T': 't'}[kind]
		}
		p, ok := v.findChar(kind, v.lastFind, n, true)
		if !ok {
			return motion{}, 0, mBad
		}
		return motion{to: p, inclusive: kind == 'f' || kind == 't'}, 1, mOK
	case '}', '{':
		r := c.Row
		blank := func(r int) bool { return strings.TrimSpace(string(v.b().Lines[r])) == "" }
		for i := 0; i < n; i++ {
			if k == '}' {
				for r < v.b().LineCount()-1 && blank(r) {
					r++
				}
				for r < v.b().LineCount()-1 && !blank(r) {
					r++
				}
			} else {
				for r > 0 && blank(r) {
					r--
				}
				for r > 0 && !blank(r) {
					r--
				}
			}
		}
		return motion{to: Pos{r, 0}}, 1, mOK
	case '%':
		p, ok := v.matchBracket(c)
		if !ok {
			return motion{}, 0, mBad
		}
		return motion{to: p, inclusive: true}, 1, mOK
	case 'H', 'M', 'L':
		d := v.e.doc
		off := 0
		switch k {
		case 'M':
			off = v.e.textH / 2
		case 'L':
			off = v.e.textH - 1
		}
		r, _ := v.e.stepVisual(d.TopRow, d.TopSeg, off)
		return motion{to: Pos{r, v.firstNonBlank(r)}, linewise: true}, 1, mOK
	}
	return motion{}, 0, mBad
}

func (v *Vi) findChar(kind, ch rune, n int, repeat bool) (Pos, bool) {
	c := v.e.doc.Cursor
	line := v.b().Lines[c.Row]
	col := c.Col
	for k := 0; k < n; k++ {
		found := -1
		switch kind {
		case 'f', 't':
			start := col + 1
			if kind == 't' && (repeat || k > 0) {
				start = col + 2
			}
			for j := start; j < len(line); j++ {
				if line[j] == ch {
					found = j
					break
				}
			}
			if found >= 0 && kind == 't' {
				found--
			}
		case 'F', 'T':
			start := col - 1
			if kind == 'T' && (repeat || k > 0) {
				start = col - 2
			}
			for j := start; j >= 0; j-- {
				if line[j] == ch {
					found = j
					break
				}
			}
			if found >= 0 && kind == 'T' {
				found++
			}
		}
		if found < 0 {
			return c, false
		}
		col = found
	}
	return Pos{c.Row, col}, true
}

var bracketPairs = map[rune]rune{'(': ')', '[': ']', '{': '}', '<': '>'}

func (v *Vi) matchBracket(p Pos) (Pos, bool) {
	line := v.b().Lines[p.Row]
	// find the first bracket at or after the cursor on this line
	col := -1
	for j := p.Col; j < len(line); j++ {
		if strings.ContainsRune("()[]{}", line[j]) {
			col = j
			break
		}
	}
	if col < 0 {
		return p, false
	}
	ch := line[col]
	start := Pos{p.Row, col}
	for open, close := range bracketPairs {
		if ch == open {
			return v.scanBracket(start, open, close, true)
		}
		if ch == close {
			return v.scanBracket(start, open, close, false)
		}
	}
	return p, false
}

// scanBracket finds the partner of the bracket at p.
func (v *Vi) scanBracket(p Pos, open, close rune, forward bool) (Pos, bool) {
	depth := 0
	ok := true
	for ok {
		ch := v.charAt(p)
		if ch == open {
			if forward {
				depth++
			} else {
				depth--
			}
		} else if ch == close {
			if forward {
				depth--
			} else {
				depth++
			}
		}
		if depth == 0 {
			return p, true
		}
		if forward {
			p, ok = v.next(p)
		} else {
			p, ok = v.prev(p)
		}
	}
	return p, false
}

// textObject returns the range for iw, aw, i", a(, etc.
func (v *Vi) textObject(kind, obj rune) (Pos, Pos, bool) {
	c := v.e.doc.Cursor
	line := v.b().Lines[c.Row]
	switch obj {
	case 'w', 'W':
		a, b := v.e.wordAt(c)
		if obj == 'W' && len(line) > 0 {
			a.Col, b.Col = c.Col, c.Col
			for a.Col > 0 && !unicode.IsSpace(line[a.Col-1]) {
				a.Col--
			}
			for b.Col < len(line) && !unicode.IsSpace(line[b.Col]) {
				b.Col++
			}
		}
		if kind == 'a' {
			for b.Col < len(line) && unicode.IsSpace(line[b.Col]) {
				b.Col++
			}
		}
		return a, b, a != b
	case '"', '\'', '`':
		var qs []int
		for j, r := range line {
			if r == obj && (j == 0 || line[j-1] != '\\') {
				qs = append(qs, j)
			}
		}
		for k := 0; k+1 < len(qs); k += 2 {
			if c.Col <= qs[k+1] {
				if c.Col < qs[k] && k > 0 {
					return Pos{}, Pos{}, false
				}
				if kind == 'i' {
					return Pos{c.Row, qs[k] + 1}, Pos{c.Row, qs[k+1]}, true
				}
				return Pos{c.Row, qs[k]}, Pos{c.Row, qs[k+1] + 1}, true
			}
		}
		return Pos{}, Pos{}, false
	}
	open, close := obj, rune(0)
	switch obj {
	case '(', ')', 'b':
		open, close = '(', ')'
	case '{', '}', 'B':
		open, close = '{', '}'
	case '[', ']':
		open, close = '[', ']'
	case '<', '>':
		open, close = '<', '>'
	default:
		return Pos{}, Pos{}, false
	}
	// walk back to the unmatched opener
	p, ok := c, true
	depth := 0
	if v.charAt(p) == close {
		depth = 1
		p, ok = v.prev(p)
	}
	for ok {
		ch := v.charAt(p)
		if ch == close {
			depth++
		} else if ch == open {
			if depth == 0 {
				break
			}
			depth--
		}
		p, ok = v.prev(p)
	}
	if !ok {
		return Pos{}, Pos{}, false
	}
	end, found := v.scanBracket(p, open, close, true)
	if !found {
		return Pos{}, Pos{}, false
	}
	if kind == 'a' {
		return p, Pos{end.Row, end.Col + 1}, true
	}
	a, _ := v.next(p)
	return a, end, true
}

// ---------- commands ----------

func parseCount(keys []rune, i *int) (int, bool) {
	n := 0
	has := false
	for *i < len(keys) {
		r := keys[*i]
		if r >= '1' && r <= '9' || (r == '0' && has) {
			n = n*10 + int(r-'0')
			has = true
			*i++
			continue
		}
		break
	}
	if n > 10000 {
		n = 10000
	}
	return n, has
}

// yank stores text in the register and the system clipboard (like vim's
// clipboard=unnamedplus), so yanks and deletes can be pasted anywhere.
func (v *Vi) yank(text string, linewise bool) {
	v.reg, v.regLine = text, linewise
	v.e.clip.Copy(text)
}

// register returns what p/P should paste: the system clipboard if something
// else was copied since, otherwise the last yank/delete.
func (v *Vi) register() (string, bool) {
	sys := v.e.clip.Paste()
	if sys != "" && sys != v.reg {
		return sys, false
	}
	return v.reg, v.regLine
}

// exec runs the pending keys; it returns true once they form a complete
// (or invalid) command.
func (v *Vi) exec(keys []rune) bool {
	e := v.e
	d := e.doc
	idx := 0
	count, hasCount := parseCount(keys, &idx)
	if idx >= len(keys) {
		return false
	}
	n := max(count, 1)
	k := keys[idx]
	if v.inVisual() {
		return v.execVisual(keys[idx:], n, hasCount)
	}
	line := v.b().Lines[d.Cursor.Row]
	switch k {
	case 'i':
		v.startInsert()
	case 'a':
		if len(line) > 0 {
			d.Cursor.Col++
		}
		v.startInsert()
	case 'I':
		d.Cursor.Col = v.firstNonBlank(d.Cursor.Row)
		v.startInsert()
	case 'A':
		v.startInsert()
		d.Cursor.Col = len(line)
	case 'o', 'O':
		ind := leadingWS(string(line))
		v.startInsert()
		if k == 'o' {
			e.replace(Pos{d.Cursor.Row, len(line)}, Pos{d.Cursor.Row, len(line)}, "\n"+ind, "other")
		} else {
			r := d.Cursor.Row
			e.replace(Pos{r, 0}, Pos{r, 0}, ind+"\n", "other")
			d.Cursor = Pos{r, len([]rune(ind))}
		}
	case 'x', 'X', 's':
		if len(line) == 0 && k != 's' {
			return true
		}
		a, b := d.Cursor, Pos{d.Cursor.Row, min(len(line), d.Cursor.Col+n)}
		if k == 'X' {
			a, b = Pos{d.Cursor.Row, max(0, d.Cursor.Col-n)}, d.Cursor
		}
		if a != b {
			e.breakUndo()
			v.yank(v.b().TextRange(a, b), false)
			e.replace(a, b, "", "other")
		}
		if k == 's' {
			v.startInsert()
		}
	case 'S':
		return v.exec([]rune(string(keys[:idx]) + "cc"))
	case 'C':
		return v.exec([]rune(string(keys[:idx]) + "c$"))
	case 'D':
		return v.exec([]rune(string(keys[:idx]) + "d$"))
	case 'Y':
		return v.exec([]rune(string(keys[:idx]) + "yy"))
	case 'p', 'P':
		v.put(k == 'P', n)
	case 'u':
		for j := 0; j < n; j++ {
			e.Undo()
		}
	case 'J':
		v.join(d.Cursor.Row, d.Cursor.Row+max(n, 2)-1)
	case 'r':
		if idx+1 >= len(keys) {
			return false
		}
		if d.Cursor.Col+n > len(line) {
			return true
		}
		e.breakUndo()
		c := d.Cursor
		e.replace(c, Pos{c.Row, c.Col + n}, strings.Repeat(string(keys[idx+1]), n), "other")
		d.Cursor = Pos{c.Row, c.Col + n - 1}
	case '~':
		if len(line) == 0 {
			return true
		}
		c := d.Cursor
		end := Pos{c.Row, min(len(line), c.Col+n)}
		e.breakUndo()
		e.replace(c, end, toggleCase(v.b().TextRange(c, end)), "other")
		d.Cursor = Pos{c.Row, min(end.Col, len(line)-1)}
	case 'v':
		v.mode = viVisual
		d.Anchor = d.Cursor
		d.HasSel = true
	case 'V':
		v.mode = viVisualLine
		d.Anchor = d.Cursor
		d.HasSel = true
	case 'n', 'N':
		if !e.FindNext(k == 'N', false) {
			e.errMsg("Pattern not found: %s", e.SearchTerm())
		}
	case '*', '#':
		a, b := e.wordAt(d.Cursor)
		if a != b {
			e.SetSearch(v.b().TextRange(a, b))
			e.FindNext(k == '#', false)
		}
	case '/', '?', ':':
		if v.OnPrompt != nil {
			v.OnPrompt(k)
		}
	case 'z':
		if idx+1 >= len(keys) {
			return false
		}
		switch keys[idx+1] {
		case 'z', '.':
			d.TopRow, d.TopSeg = e.stepVisual(d.Cursor.Row, 0, -e.textH/2)
		case 't', '\r':
			d.TopRow, d.TopSeg = d.Cursor.Row, 0
		case 'b', '-':
			d.TopRow, d.TopSeg = e.stepVisual(d.Cursor.Row, 0, -(e.textH - 1))
		}
		e.needScroll = false
		return true
	case '.':
		e.errMsg("'.' (repeat) is not supported")
	case 'd', 'c', 'y', '>', '<', '=':
		return v.operator(keys, idx, n, count, hasCount)
	default:
		m, _, st := v.motion(keys[idx:], n, hasCount, 0)
		if st == mMore {
			return false
		}
		if st == mOK {
			goal := e.goalX
			e.moveTo(m.to, false)
			if k == 'j' || k == 'k' {
				e.goalX = goal
			} else {
				e.goalX = -1
			}
		}
	}
	return true
}

func (v *Vi) operator(keys []rune, idx, n, count int, hasCount bool) bool {
	e := v.e
	d := e.doc
	op := keys[idx]
	j := idx + 1
	if j >= len(keys) {
		return false
	}
	count2, has2 := parseCount(keys, &j)
	if j >= len(keys) {
		return false
	}
	total := max(count, 1) * max(count2, 1)
	hasAny := hasCount || has2
	k := keys[j]
	var a, b Pos
	linewise := false
	switch {
	case k == op:
		r2 := min(d.Cursor.Row+total-1, v.b().LineCount()-1)
		a, b, linewise = Pos{d.Cursor.Row, 0}, Pos{r2, 0}, true
	case k == 'i' || k == 'a':
		if j+1 >= len(keys) {
			return false
		}
		var ok bool
		a, b, ok = v.textObject(k, keys[j+1])
		if !ok {
			return true
		}
	default:
		mk := keys[j:]
		if op == 'c' && (k == 'w' || k == 'W') && charClass(v.charAt(d.Cursor), false) != 0 {
			mk = append([]rune{k + ('e' - 'w')}, mk[1:]...)
		}
		m, _, st := v.motion(mk, total, hasAny, op)
		if st == mMore {
			return false
		}
		if st == mBad {
			return true
		}
		a, b = orderPos(d.Cursor, m.to)
		linewise = m.linewise
		if m.inclusive && !linewise {
			b, _ = v.next(b)
			if b.Row > max(d.Cursor.Row, m.to.Row) {
				// stay on the line
				r := b.Row - 1
				b = Pos{r, v.b().LineLen(r)}
			}
		}
	}
	e.breakUndo()
	if linewise {
		v.lineOp(op, a.Row, b.Row)
		return true
	}
	text := v.b().TextRange(a, b)
	switch op {
	case 'y':
		v.yank(text, false)
		e.SetCursor(a)
	case 'd', 'c':
		v.yank(text, false)
		e.replace(a, b, "", "other")
		if op == 'c' {
			v.startInsert()
		}
	case '>', '<', '=':
		v.lineOp(op, a.Row, b.Row)
	}
	return true
}

func (v *Vi) lineOp(op rune, r1, r2 int) {
	e := v.e
	b := v.b()
	text := b.TextRange(Pos{r1, 0}, Pos{r2, b.LineLen(r2)}) + "\n"
	switch op {
	case 'y':
		v.yank(text, true)
		e.SetCursor(Pos{r1, e.doc.Cursor.Col})
	case 'd':
		v.yank(text, true)
		v.deleteRows(r1, r2)
		e.SetCursor(Pos{e.doc.Cursor.Row, v.firstNonBlank(e.doc.Cursor.Row)})
	case 'c':
		v.yank(text, true)
		ind := leadingWS(string(b.Lines[r1]))
		e.replace(Pos{r1, 0}, Pos{r2, b.LineLen(r2)}, ind, "other")
		v.startInsert()
	case '>', '<':
		e.Select(Pos{r1, 0}, Pos{r2, b.LineLen(r2)})
		if op == '>' {
			e.Indent()
		} else {
			e.Unindent()
		}
		e.SetCursor(Pos{r1, v.firstNonBlank(r1)})
	case '=':
		if r1 != r2 {
			e.Select(Pos{r1, 0}, Pos{r2, b.LineLen(r2)})
		} // a single line (==) formats the whole block under the cursor
		e.Format(KindAuto)
		e.doc.HasSel = false
	}
}

func (v *Vi) deleteRows(r1, r2 int) {
	e := v.e
	b := v.b()
	switch {
	case r2+1 < b.LineCount():
		e.replace(Pos{r1, 0}, Pos{r2 + 1, 0}, "", "other")
	case r1 > 0:
		e.replace(Pos{r1 - 1, b.LineLen(r1 - 1)}, Pos{r2, b.LineLen(r2)}, "", "other")
		e.doc.Cursor = Pos{r1 - 1, 0}
	default:
		e.replace(Pos{0, 0}, b.End(), "", "other")
	}
}

func (v *Vi) put(before bool, n int) {
	e := v.e
	d := e.doc
	text, linewise := v.register()
	if text == "" {
		return
	}
	e.breakUndo()
	if linewise {
		body := strings.TrimSuffix(text, "\n")
		body = strings.Repeat(body+"\n", n)
		body = strings.TrimSuffix(body, "\n")
		r := d.Cursor.Row
		if before {
			e.replace(Pos{r, 0}, Pos{r, 0}, body+"\n", "other")
			e.SetCursor(Pos{r, v.firstNonBlank(r)})
		} else {
			end := Pos{r, v.b().LineLen(r)}
			e.replace(end, end, "\n"+body, "other")
			e.SetCursor(Pos{r + 1, v.firstNonBlank(r + 1)})
		}
		return
	}
	text = strings.Repeat(text, n)
	p := d.Cursor
	if !before && v.b().LineLen(p.Row) > 0 {
		p.Col++
	}
	end := e.replace(p, p, text, "other")
	if end.Col > 0 {
		end.Col--
	}
	e.SetCursor(end)
}

func (v *Vi) join(r1, r2 int) {
	e := v.e
	b := v.b()
	r2 = min(r2, b.LineCount()-1)
	if r2 <= r1 {
		return
	}
	e.breakUndo()
	parts := []string{strings.TrimRight(string(b.Lines[r1]), " \t")}
	for r := r1 + 1; r <= r2; r++ {
		t := strings.TrimSpace(string(b.Lines[r]))
		if t != "" {
			parts = append(parts, t)
		}
	}
	col := len([]rune(parts[0]))
	e.replace(Pos{r1, 0}, Pos{r2, b.LineLen(r2)}, strings.Join(parts, " "), "other")
	e.SetCursor(Pos{r1, col})
}

func toggleCase(s string) string {
	rs := []rune(s)
	for i, r := range rs {
		if unicode.IsUpper(r) {
			rs[i] = unicode.ToLower(r)
		} else {
			rs[i] = unicode.ToUpper(r)
		}
	}
	return string(rs)
}

func (v *Vi) execVisual(keys []rune, n int, hasCount bool) bool {
	e := v.e
	d := e.doc
	k := keys[0]
	a, b, _ := e.selRange()
	finish := func() {
		v.mode = viNormal
		d.HasSel = false
	}
	switch k {
	case 'v', 'V':
		target := viVisual
		if k == 'V' {
			target = viVisualLine
		}
		if v.mode == target {
			finish()
		} else {
			v.mode = target
		}
	case 'o':
		d.Anchor, d.Cursor = d.Cursor, d.Anchor
	case 'y':
		v.yank(v.b().TextRange(a, b), v.mode == viVisualLine)
		finish()
		e.SetCursor(a)
	case 'd', 'x', 'X', 'D':
		e.breakUndo()
		line := v.mode == viVisualLine
		v.yank(v.b().TextRange(a, b), line)
		finish()
		if line {
			v.deleteRows(a.Row, max(a.Row, b.Row-1))
			if b.Col > 0 { // last line of buffer selected to its end
				e.SetCursor(Pos{min(a.Row, v.b().LineCount()-1), 0})
			}
		} else {
			e.replace(a, b, "", "other")
		}
	case 'c', 's':
		e.breakUndo()
		line := v.mode == viVisualLine
		v.yank(v.b().TextRange(a, b), line)
		finish()
		if line {
			last := max(a.Row, b.Row-1)
			if b.Col > 0 {
				last = b.Row
			}
			v.lineOp('c', a.Row, last)
			return true
		}
		e.replace(a, b, "", "other")
		v.startInsert()
	case '>', '<':
		if k == '>' {
			e.Indent()
		} else {
			e.Unindent()
		}
		finish()
		e.SetCursor(Pos{a.Row, v.firstNonBlank(a.Row)})
	case '=':
		e.Format(KindAuto)
		finish()
	case 'J':
		finish()
		v.join(a.Row, max(a.Row+1, b.Row-boolInt(b.Col == 0)))
	case '~', 'u', 'U':
		text := v.b().TextRange(a, b)
		switch k {
		case '~':
			text = toggleCase(text)
		case 'u':
			text = strings.ToLower(text)
		default:
			text = strings.ToUpper(text)
		}
		finish()
		e.breakUndo()
		e.replace(a, b, text, "other")
		e.SetCursor(a)
	case 'p', 'P':
		text, _ := v.register()
		finish()
		e.breakUndo()
		e.replace(a, b, text, "other")
	case 'i', 'a':
		if len(keys) < 2 {
			return false
		}
		if oa, ob, ok := v.textObject(k, keys[1]); ok {
			d.Anchor = oa
			d.Cursor = ob
			if ob.Col > 0 {
				d.Cursor.Col--
			}
			v.mode = viVisual
		}
	case ':', '/', '?':
		if v.OnPrompt != nil {
			v.OnPrompt(k)
		}
	case 'n', 'N':
		e.FindNext(k == 'N', false)
	default:
		m, _, st := v.motion(keys, n, hasCount, 0)
		if st == mMore {
			return false
		}
		if st == mOK {
			goal := e.goalX
			d.Cursor = v.b().Clamp(m.to)
			if k == 'j' || k == 'k' {
				e.goalX = goal
			} else {
				e.goalX = -1
			}
		}
	}
	return true
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
