package main

import (
	"bufio"
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type hit struct {
	path string
	line int // -1 for a file-name match
	col  int // rune column
	text string
}

// searchNotes finds query in file names and contents (case-insensitive unless
// the query has upper-case letters).
func searchNotes(root, query string, showHidden bool, limit int) []hit {
	fold := strings.ToLower(query) == query
	q := []rune(query)
	var names, lines []hit
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		name := d.Name()
		if p != root && !showHidden && strings.HasPrefix(name, ".") {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if containsFold([]rune(rel), q, fold) >= 0 {
			names = append(names, hit{path: p, line: -1})
		}
		if len(lines) >= limit {
			return nil
		}
		info, err := d.Info()
		if err != nil || info.Size() > 4<<20 {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil || bytes.IndexByte(data[:min(len(data), 8000)], 0) >= 0 || !utf8.Valid(data) {
			return nil
		}
		sc := bufio.NewScanner(bytes.NewReader(data))
		sc.Buffer(make([]byte, 64*1024), 4<<20)
		for n := 0; sc.Scan(); n++ {
			line := []rune(strings.TrimRight(sc.Text(), "\r"))
			if c := containsFold(line, q, fold); c >= 0 {
				lines = append(lines, hit{path: p, line: n, col: c, text: string(line)})
				if len(lines) >= limit {
					break
				}
			}
		}
		return nil
	})
	return append(names, lines...)
}

func containsFold(s, q []rune, fold bool) int {
	if len(q) == 0 {
		return -1
	}
	for i := 0; i+len(q) <= len(s); i++ {
		ok := true
		for k, r := range q {
			c := s[i+k]
			if c != r && !(fold && unicode.ToLower(c) == r) {
				ok = false
				break
			}
		}
		if ok {
			return i
		}
	}
	return -1
}

// snippet renders a result line with the match highlighted, trimmed to width.
func snippet(text string, col, qlen, width int) string {
	rs := []rune(strings.ReplaceAll(text, "\t", " "))
	start := 0
	if len(rs) > width && col > width/3 {
		// long line: scroll so the match sits a third of the way in
		start = min(col-width/3, len(rs)-width)
	}
	end := min(len(rs), start+width)
	col = max(col, start)
	mEnd := min(col+qlen, end)
	pre := strings.TrimLeft(string(rs[start:col]), " ")
	if start > 0 {
		pre = "…" + pre
	}
	return tview.Escape(pre) + "[black:yellow]" + tview.Escape(string(rs[col:mEnd])) + "[-:-]" + tview.Escape(string(rs[mEnd:end]))
}

// openSearchAll shows the "search all notes" dialog.
func (a *App) openSearchAll() {
	input := tview.NewInputField().SetLabel(" Search notes: ").
		SetFieldBackgroundColor(tcell.NewRGBColor(0x30, 0x30, 0x30))
	list := tview.NewList().ShowSecondaryText(false).SetHighlightFullLine(true).
		SetSelectedBackgroundColor(colSelection).SetSelectedTextColor(tcell.ColorWhite)
	info := tview.NewTextView().SetDynamicColors(true).
		SetText(" [gray]Type to search names and contents · ↑↓ choose · Enter open · Esc close")
	box := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(input, 1, 0, true).
		AddItem(list, 0, 1, false).
		AddItem(info, 1, 0, false)
	box.SetBorder(true).SetTitle(" Search all notes ").SetTitleAlign(tview.AlignLeft)

	var results []hit
	var gen atomic.Int64
	query := ""
	_, _, sw, sh := a.pages.GetRect()
	w, h := max(60, sw*4/5), max(12, sh*4/5)

	open := func() {
		idx := list.GetCurrentItem()
		if idx < 0 || idx >= len(results) {
			return
		}
		r := results[idx]
		a.closeSearchAll()
		a.open(r.path)
		if r.line >= 0 && a.editor.Doc() != nil && a.editor.Doc().Path == r.path {
			a.editor.SetSearch(query)
			a.editor.Select(Pos{r.line, r.col}, Pos{r.line, r.col + len([]rune(query))})
			a.editor.vi.exitVisual()
		}
	}
	fill := func(res []hit) {
		results = res
		list.Clear()
		root := a.root
		for _, r := range res {
			rel, _ := filepath.Rel(root, r.path)
			if r.line < 0 {
				list.AddItem("[::b]"+tview.Escape(rel)+"[::-]  [gray](file name)", "", 0, nil)
				continue
			}
			prefix := tview.Escape(rel) + "[gray]:" + itoa(r.line+1) + "[-]  "
			list.AddItem(prefix+snippet(r.text, r.col, len([]rune(query)), w-len(rel)-12), "", 0, nil)
		}
		switch {
		case query == "":
			info.SetText(" [gray]Type to search names and contents · ↑↓ choose · Enter open · Esc close")
		case len(res) == 0:
			info.SetText(" [gray]No matches")
		default:
			info.SetText(" [gray]" + itoa(len(res)) + " matches · ↑↓ choose · Enter open · Esc close")
		}
	}
	list.SetSelectedFunc(func(int, string, string, rune) { open() })
	input.SetChangedFunc(func(text string) {
		query = text
		g := gen.Add(1)
		if strings.TrimSpace(text) == "" {
			fill(nil)
			return
		}
		go func() {
			time.Sleep(120 * time.Millisecond)
			if gen.Load() != g {
				return
			}
			res := searchNotes(a.root, text, a.cfg.ShowHidden, 500)
			a.tv.QueueUpdateDraw(func() {
				if gen.Load() == g {
					fill(res)
				}
			})
		}()
	})
	input.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Key() {
		case tcell.KeyDown, tcell.KeyUp, tcell.KeyPgDn, tcell.KeyPgUp:
			list.InputHandler()(ev, func(tview.Primitive) {})
			return nil
		case tcell.KeyEnter:
			open()
			return nil
		}
		return ev
	})
	ov := newOverlay(box, w, h)
	ov.onEsc = a.closeSearchAll
	ov.onOutside = a.closeSearchAll
	a.prevFocus = a.tv.GetFocus()
	a.pages.AddPage("search", ov, true, true)
	a.tv.SetFocus(input)
	if sel := a.editor.SelectedText(); sel != "" && !strings.Contains(sel, "\n") {
		input.SetText(sel)
	}
}

func (a *App) closeSearchAll() {
	if a.pages.HasPage("search") {
		a.pages.RemovePage("search")
		a.restoreFocus()
	}
}

func itoa(n int) string { return strconv.Itoa(n) }
