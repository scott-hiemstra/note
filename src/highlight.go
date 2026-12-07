package main

import (
	"path/filepath"
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/gdamore/tcell/v2"
)

const maxHighlightBytes = 1 << 20

// Highlighter turns text into per-rune styles using Chroma.
type Highlighter struct {
	style *chroma.Style
	cache map[chroma.TokenType]tcell.Style
}

func NewHighlighter(theme string) *Highlighter {
	st := styles.Get(theme)
	if st == nil {
		st = styles.Fallback
	}
	return &Highlighter{style: st, cache: map[chroma.TokenType]tcell.Style{}}
}

func (h *Highlighter) tokenStyle(tt chroma.TokenType) tcell.Style {
	if s, ok := h.cache[tt]; ok {
		return s
	}
	e := h.style.Get(tt)
	s := tcell.StyleDefault
	// Keep the terminal's own foreground for plain text so it matches the UI.
	if e.Colour.IsSet() && tt != chroma.Text && tt != chroma.TextWhitespace && tt != chroma.Background {
		s = s.Foreground(tcell.NewRGBColor(int32(e.Colour.Red()), int32(e.Colour.Green()), int32(e.Colour.Blue())))
	}
	if e.Bold == chroma.Yes {
		s = s.Bold(true)
	}
	if e.Italic == chroma.Yes {
		s = s.Italic(true)
	}
	h.cache[tt] = s
	return s
}

// LanguageFor returns the lexer name for a file, or "" for plain text
// (which gets embedded-block highlighting instead).
func LanguageFor(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case "", ".txt", ".text", ".log", ".note", ".notes":
		return ""
	}
	l := lexers.Match(filepath.Base(path))
	if l == nil {
		return ""
	}
	name := l.Config().Name
	if name == "plaintext" || name == "Plaintext" {
		return ""
	}
	return name
}

// Highlight computes styles for every rune of the buffer.
func (h *Highlighter) Highlight(buf *Buffer, lang string) [][]tcell.Style {
	out := make([][]tcell.Style, len(buf.Lines))
	for i, l := range buf.Lines {
		out[i] = make([]tcell.Style, len(l))
	}
	if lang != "" {
		if lx := lexers.Get(lang); lx != nil {
			h.paint(out, buf, 0, len(buf.Lines), lx)
		}
		return out
	}
	for _, r := range findEmbeddedBlocks(buf) {
		if lx := lexers.Get(r.lang); lx != nil {
			h.paint(out, buf, r.start, r.end, lx)
		}
	}
	return out
}

func (h *Highlighter) paint(out [][]tcell.Style, buf *Buffer, start, end int, lx chroma.Lexer) {
	var sb strings.Builder
	for r := start; r < end; r++ {
		if r > start {
			sb.WriteByte('\n')
		}
		sb.WriteString(string(buf.Lines[r]))
	}
	it, err := chroma.Coalesce(lx).Tokenise(nil, sb.String())
	if err != nil {
		return
	}
	row, col := start, 0
	for tok := it(); tok != chroma.EOF; tok = it() {
		st := h.tokenStyle(tok.Type)
		for _, ch := range tok.Value {
			if ch == '\n' {
				row++
				col = 0
				if row >= end {
					return
				}
				continue
			}
			if row < end && col < len(out[row]) {
				out[row][col] = st
			}
			col++
		}
	}
}

type region struct {
	start, end int // rows, end exclusive
	lang       string
}

var fenceLangs = map[string]string{
	"json": "json", "xml": "xml", "html": "html", "yaml": "yaml", "yml": "yaml",
	"sh": "bash", "bash": "bash", "shell": "bash", "sql": "sql", "go": "go",
	"python": "python", "py": "python", "js": "javascript", "javascript": "javascript",
	"ts": "typescript", "toml": "toml", "ini": "ini", "diff": "diff", "dockerfile": "docker",
}

// findEmbeddedBlocks looks for JSON, XML and YAML inside plain-text notes:
// ``` fenced blocks, and blank-line-separated paragraphs that look like data.
func findEmbeddedBlocks(buf *Buffer) []region {
	var out []region
	n := len(buf.Lines)
	r := 0
	for r < n {
		line := strings.TrimSpace(string(buf.Lines[r]))
		if strings.HasPrefix(line, "```") {
			lang := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(line, "```")))
			end := r + 1
			for end < n && !strings.HasPrefix(strings.TrimSpace(string(buf.Lines[end])), "```") {
				end++
			}
			if lx, ok := fenceLangs[lang]; ok {
				out = append(out, region{r + 1, end, lx})
			} else if lang == "" && end > r+1 {
				if k := DetectKind(buf.TextRange(Pos{r + 1, 0}, Pos{end - 1, buf.LineLen(end - 1)})); k != "" {
					out = append(out, region{r + 1, end, strings.ToLower(k)})
				}
			}
			r = end + 1
			continue
		}
		if line == "" {
			r++
			continue
		}
		// paragraph
		end := r
		for end < n && strings.TrimSpace(string(buf.Lines[end])) != "" {
			end++
		}
		first := line[0]
		if first == '{' || first == '[' || first == '<' || end-r >= 2 {
			text := buf.TextRange(Pos{r, 0}, Pos{end - 1, buf.LineLen(end - 1)})
			if len(text) < maxHighlightBytes {
				if k := highlightKind(text); k != "" {
					out = append(out, region{r, end, k})
				}
			}
		}
		r = end
	}
	return out
}

// highlightKind is a looser DetectKind: half-typed JSON/XML still gets colour.
func highlightKind(text string) string {
	t := strings.TrimSpace(text)
	if t == "" {
		return ""
	}
	last := t[len(t)-1]
	switch {
	case t[0] == '{' && last == '}', t[0] == '[' && last == ']':
		return "json"
	case t[0] == '<' && last == '>':
		return "xml"
	case looksLikeYAML(t):
		return "yaml"
	}
	return ""
}
