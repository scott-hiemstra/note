package main

import "strings"

// Pos is a position in a buffer: row (line index) and column (rune index).
type Pos struct{ Row, Col int }

// Less reports whether p comes before q.
func (p Pos) Less(q Pos) bool {
	return p.Row < q.Row || (p.Row == q.Row && p.Col < q.Col)
}

func orderPos(a, b Pos) (Pos, Pos) {
	if b.Less(a) {
		return b, a
	}
	return a, b
}

// Buffer is a simple line-based text buffer. It always has at least one line.
type Buffer struct {
	Lines   [][]rune
	Version int // bumped on every change
}

func NewBuffer(text string) *Buffer {
	b := &Buffer{}
	b.SetText(text)
	return b
}

func (b *Buffer) SetText(text string) {
	parts := strings.Split(text, "\n")
	b.Lines = make([][]rune, len(parts))
	for i, p := range parts {
		b.Lines[i] = []rune(p)
	}
	b.Version++
}

func (b *Buffer) Text() string {
	var sb strings.Builder
	for i, l := range b.Lines {
		if i > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(string(l))
	}
	return sb.String()
}

func (b *Buffer) LineCount() int { return len(b.Lines) }

func (b *Buffer) LineLen(row int) int { return len(b.Lines[row]) }

// End is the position after the last character.
func (b *Buffer) End() Pos {
	r := len(b.Lines) - 1
	return Pos{r, len(b.Lines[r])}
}

// Clamp keeps p inside the buffer.
func (b *Buffer) Clamp(p Pos) Pos {
	if p.Row < 0 {
		return Pos{0, 0}
	}
	if p.Row >= len(b.Lines) {
		return b.End()
	}
	if p.Col < 0 {
		p.Col = 0
	}
	if p.Col > len(b.Lines[p.Row]) {
		p.Col = len(b.Lines[p.Row])
	}
	return p
}

// TextRange returns the text between a and c (in any order).
func (b *Buffer) TextRange(a, c Pos) string {
	a, c = orderPos(b.Clamp(a), b.Clamp(c))
	if a.Row == c.Row {
		return string(b.Lines[a.Row][a.Col:c.Col])
	}
	var sb strings.Builder
	sb.WriteString(string(b.Lines[a.Row][a.Col:]))
	for r := a.Row + 1; r < c.Row; r++ {
		sb.WriteByte('\n')
		sb.WriteString(string(b.Lines[r]))
	}
	sb.WriteByte('\n')
	sb.WriteString(string(b.Lines[c.Row][:c.Col]))
	return sb.String()
}

// Delete removes the text between a and c.
func (b *Buffer) Delete(a, c Pos) {
	a, c = orderPos(b.Clamp(a), b.Clamp(c))
	if a == c {
		return
	}
	first := b.Lines[a.Row]
	last := b.Lines[c.Row]
	joined := make([]rune, 0, a.Col+len(last)-c.Col)
	joined = append(joined, first[:a.Col]...)
	joined = append(joined, last[c.Col:]...)
	b.Lines[a.Row] = joined
	if c.Row > a.Row {
		b.Lines = append(b.Lines[:a.Row+1], b.Lines[c.Row+1:]...)
	}
	b.Version++
}

// Insert puts text at p and returns the position just after it.
func (b *Buffer) Insert(p Pos, text string) Pos {
	p = b.Clamp(p)
	if text == "" {
		return p
	}
	parts := strings.Split(text, "\n")
	line := b.Lines[p.Row]
	tail := append([]rune(nil), line[p.Col:]...)
	head := line[:p.Col:p.Col]
	if len(parts) == 1 {
		ins := []rune(parts[0])
		nl := make([]rune, 0, len(head)+len(ins)+len(tail))
		nl = append(append(append(nl, head...), ins...), tail...)
		b.Lines[p.Row] = nl
		b.Version++
		return Pos{p.Row, p.Col + len(ins)}
	}
	newLines := make([][]rune, len(parts))
	newLines[0] = append(append([]rune(nil), head...), []rune(parts[0])...)
	for i := 1; i < len(parts)-1; i++ {
		newLines[i] = []rune(parts[i])
	}
	lastIns := []rune(parts[len(parts)-1])
	newLines[len(parts)-1] = append(append([]rune(nil), lastIns...), tail...)
	rest := append([][]rune(nil), b.Lines[p.Row+1:]...)
	b.Lines = append(append(b.Lines[:p.Row], newLines...), rest...)
	b.Version++
	return Pos{p.Row + len(parts) - 1, len(lastIns)}
}
