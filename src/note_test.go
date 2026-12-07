package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"
)

func TestFormatJSON(t *testing.T) {
	out, kind, err := FormatText(`{"b":1,"a":[1,2,{"x":null}]}`, KindAuto, 4)
	if err != nil || kind != KindJSON {
		t.Fatalf("err=%v kind=%s", err, kind)
	}
	want := "{\n    \"b\": 1,\n    \"a\": [\n        1,\n        2,\n        {\n            \"x\": null\n        }\n    ]\n}"
	if out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
}

func TestFormatKeepsIndentAndNewline(t *testing.T) {
	out, _, err := FormatText("  {\"a\":1}\n", KindAuto, 4)
	if err != nil {
		t.Fatal(err)
	}
	if out != "  {\n      \"a\": 1\n  }\n" {
		t.Fatalf("got %q", out)
	}
}

func TestFormatJSONError(t *testing.T) {
	_, _, err := FormatText(`{"a":1,}`, KindJSON, 4)
	if err == nil || !strings.Contains(err.Error(), "JSON") {
		t.Fatalf("want JSON error, got %v", err)
	}
}

func TestFormatXML(t *testing.T) {
	in := `<?xml version="1.0"?><root xmlns:x="urn:x"><x:item id="1" name="a &amp; b">hello</x:item><empty/><!-- note --><list><i>1</i><i>2</i></list></root>`
	out, kind, err := FormatText(in, KindAuto, 4)
	if err != nil || kind != KindXML {
		t.Fatalf("err=%v kind=%s", err, kind)
	}
	want := `<?xml version="1.0"?>
<root xmlns:x="urn:x">
    <x:item id="1" name="a &amp; b">hello</x:item>
    <empty/>
    <!-- note -->
    <list>
        <i>1</i>
        <i>2</i>
    </list>
</root>`
	if out != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
}

func TestFormatXMLMismatch(t *testing.T) {
	if _, _, err := FormatText(`<a><b></a>`, KindXML, 4); err == nil {
		t.Fatal("want error")
	}
}

func TestFormatYAML(t *testing.T) {
	in := "name: x\nitems: [1, 2]\nmap: {a: 1, b: {c: 2}}\n# comment\nother: true\n"
	out, kind, err := FormatText(in, KindAuto, 4)
	if err != nil || kind != KindYAML {
		t.Fatalf("err=%v kind=%s", err, kind)
	}
	for _, want := range []string{"items:\n    - 1\n    - 2", "map:\n    a: 1\n    b:\n        c: 2", "# comment"} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %q in\n%s", want, out)
		}
	}
}

func TestFormatPlainTextRejected(t *testing.T) {
	if _, _, err := FormatText("just some words here", KindAuto, 4); err == nil {
		t.Fatal("plain text should not format")
	}
}

func TestMinify(t *testing.T) {
	out, err := MinifyJSON("{\n  \"a\": [1, 2]\n}")
	if err != nil || out != `{"a":[1,2]}` {
		t.Fatalf("%q %v", out, err)
	}
}

func TestBuffer(t *testing.T) {
	b := NewBuffer("hello\nworld")
	end := b.Insert(Pos{0, 5}, " there\nnew")
	if b.Text() != "hello there\nnew\nworld" || end != (Pos{1, 3}) {
		t.Fatalf("%q %v", b.Text(), end)
	}
	b.Delete(Pos{0, 5}, Pos{2, 0})
	if b.Text() != "helloworld" {
		t.Fatalf("%q", b.Text())
	}
	if got := b.TextRange(Pos{0, 2}, Pos{0, 7}); got != "llowo" {
		t.Fatal(got)
	}
}

func TestEmbeddedBlocks(t *testing.T) {
	b := NewBuffer("Meeting notes\n\n{\"a\": 1,\n \"b\": 2}\n\nsome text\n\n<a><b/></a>\n\nkey: value\nlist:\n  - one\n\n```sql\nselect 1;\n```")
	got := map[string]bool{}
	for _, r := range findEmbeddedBlocks(b) {
		got[r.lang] = true
	}
	for _, want := range []string{"json", "xml", "yaml", "sql"} {
		if !got[want] {
			t.Errorf("missing %s block: %v", want, got)
		}
	}
}

// ---------- editor & vi ----------

func newTestEditor(t *testing.T, text string, vi bool) *Editor {
	t.Helper()
	cfg := defaultConfig()
	cfg.ViMode = vi
	e := NewEditor(cfg, NewHighlighter("monokai"), &Clipboard{})
	e.SetRect(0, 0, 80, 20)
	e.SetDocument(&Document{Path: "/tmp/x.txt", Buf: NewBuffer(text), hlVersion: -1})
	if !vi {
		e.vi.mode = viInsert
	}
	return e
}

func keys(e *Editor, s string) {
	h := e.InputHandler()
	for _, r := range s {
		var ev *tcell.EventKey
		switch r {
		case '\x1b':
			ev = tcell.NewEventKey(tcell.KeyEscape, 0, tcell.ModNone)
		case '\n':
			ev = tcell.NewEventKey(tcell.KeyEnter, 0, tcell.ModNone)
		default:
			ev = tcell.NewEventKey(tcell.KeyRune, r, tcell.ModNone)
		}
		h(ev, nil)
	}
}

func key(e *Editor, k tcell.Key, mod tcell.ModMask) {
	e.InputHandler()(tcell.NewEventKey(k, 0, mod), nil)
}

func TestEditorTypingUndo(t *testing.T) {
	e := newTestEditor(t, "", false)
	keys(e, "hello\n  world")
	if got := e.doc.Buf.Text(); got != "hello\n  world" {
		t.Fatalf("%q", got)
	}
	key(e, tcell.KeyEnter, 0)
	keys(e, "x")
	if got := e.doc.Buf.Text(); got != "hello\n  world\n  x" {
		t.Fatalf("auto-indent: %q", got)
	}
	for i := 0; i < 5; i++ { // hello | Enter | "  world" | Enter | x
		e.Undo()
	}
	if got := e.doc.Buf.Text(); got != "" {
		t.Fatalf("undo: %q", got)
	}
	e.Redo()
	if !e.doc.Dirty {
		t.Fatal("should be dirty")
	}
}

func TestEditorSelectionAndFormat(t *testing.T) {
	e := newTestEditor(t, "notes\n\n{\"a\":1}\n\nmore", false)
	e.SetCursor(Pos{2, 3})
	e.Format(KindAuto)
	if got := e.doc.Buf.Text(); got != "notes\n\n{\n    \"a\": 1\n}\n\nmore" {
		t.Fatalf("%q", got)
	}
	e.Undo()
	if got := e.doc.Buf.Text(); got != "notes\n\n{\"a\":1}\n\nmore" {
		t.Fatalf("undo format: %q", got)
	}
	// shift-select a word then type over it
	e.SetCursor(Pos{0, 0})
	for i := 0; i < 5; i++ {
		key(e, tcell.KeyRight, tcell.ModShift)
	}
	if e.SelectedText() != "notes" {
		t.Fatalf("sel %q", e.SelectedText())
	}
	keys(e, "N")
	if !strings.HasPrefix(e.doc.Buf.Text(), "N\n") {
		t.Fatalf("%q", e.doc.Buf.Text())
	}
}

func TestEditorWrapAndVertical(t *testing.T) {
	e := newTestEditor(t, strings.Repeat("word ", 40)+"\nshort", false)
	e.layout()
	if n := len(e.segments(0)); n < 3 {
		t.Fatalf("expected wrapping, got %d segments", n)
	}
	e.SetCursor(Pos{0, 2})
	key(e, tcell.KeyDown, 0)
	if e.doc.Cursor.Row != 0 {
		t.Fatalf("down should stay in wrapped line, got %v", e.doc.Cursor)
	}
}

func TestViBasics(t *testing.T) {
	e := newTestEditor(t, "one two three\nfour five\nsix", true)
	keys(e, "dw")
	if got := e.doc.Buf.Text(); got != "two three\nfour five\nsix" {
		t.Fatalf("dw: %q", got)
	}
	keys(e, "jdd")
	if got := e.doc.Buf.Text(); got != "two three\nsix" {
		t.Fatalf("dd: %q", got)
	}
	keys(e, "P")
	if got := e.doc.Buf.Text(); got != "two three\nfour five\nsix" {
		t.Fatalf("P: %q", got)
	}
	keys(e, "ggcwTWO\x1b")
	if got := e.doc.Buf.Text(); got != "TWO three\nfour five\nsix" {
		t.Fatalf("cw: %q", got)
	}
	keys(e, "A!\x1b")
	if got := strings.Split(e.doc.Buf.Text(), "\n")[0]; got != "TWO three!" {
		t.Fatalf("A: %q", got)
	}
	keys(e, "u")
	if got := strings.Split(e.doc.Buf.Text(), "\n")[0]; got != "TWO three" {
		t.Fatalf("u: %q", got)
	}
	keys(e, "Gx")
	if got := e.doc.Buf.Text(); got != "TWO three\nfour five\nix" {
		t.Fatalf("Gx: %q", got)
	}
	keys(e, "gg$")
	if e.doc.Cursor != (Pos{0, 8}) {
		t.Fatalf("$: %v", e.doc.Cursor)
	}
	keys(e, "0wdiw")
	if got := strings.Split(e.doc.Buf.Text(), "\n")[0]; got != "TWO " {
		t.Fatalf("diw: %q", got)
	}
	keys(e, "2dd")
	if got := e.doc.Buf.Text(); got != "ix" {
		t.Fatalf("2dd: %q", got)
	}
}

func TestViVisualAndTextObjects(t *testing.T) {
	e := newTestEditor(t, `say "hello world" (a (b) c)`, true)
	keys(e, `fhci"bye`+"\x1b")
	if got := e.doc.Buf.Text(); got != `say "bye" (a (b) c)` {
		t.Fatalf("ci\": %q", got)
	}
	keys(e, "fbda(")
	if got := e.doc.Buf.Text(); got != `say "bye" (a  c)` {
		t.Fatalf("da(: %q", got)
	}
	keys(e, "0vey")
	if e.vi.reg != "say" {
		t.Fatalf("visual yank: %q", e.vi.reg)
	}
	keys(e, "Vd")
	if got := e.doc.Buf.Text(); got != "" {
		t.Fatalf("Vd: %q", got)
	}
}

func TestViFormatVisual(t *testing.T) {
	e := newTestEditor(t, "x\n{\"a\":1}\ny", true)
	keys(e, "jV=")
	if got := e.doc.Buf.Text(); got != "x\n{\n    \"a\": 1\n}\ny" {
		t.Fatalf("V=: %q", got)
	}
}

func TestDocumentRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "crlf.txt")
	os.WriteFile(p, []byte("\xef\xbb\xbfa\r\nb\r\n"), 0o600)
	d, err := LoadDocument(p)
	if err != nil {
		t.Fatal(err)
	}
	if d.Buf.Text() != "a\nb\n" || !d.CRLF || !d.BOM {
		t.Fatalf("%q crlf=%v bom=%v", d.Buf.Text(), d.CRLF, d.BOM)
	}
	d.Buf.Insert(Pos{0, 1}, "!")
	d.Dirty = true
	if err := d.Save(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(p)
	if string(got) != "\xef\xbb\xbfa!\r\nb\r\n" {
		t.Fatalf("%q", got)
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode changed: %v", st.Mode())
	}
	// no temp files left behind
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Fatalf("leftover files: %v", ents)
	}
}

func TestBinaryRefused(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bin")
	os.WriteFile(p, []byte{1, 0, 2}, 0o644)
	if _, err := LoadDocument(p); err == nil {
		t.Fatal("want error")
	}
}

func TestSearchNotes(t *testing.T) {
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "work"), 0o755)
	os.WriteFile(filepath.Join(dir, "work", "todo.txt"), []byte("buy Milk\ncall bob"), 0o644)
	os.WriteFile(filepath.Join(dir, "milk-recipes.txt"), []byte("nothing"), 0o644)
	hits := searchNotes(dir, "milk", false, 100)
	if len(hits) != 2 || hits[0].line != -1 || hits[1].line != 0 || hits[1].col != 4 {
		t.Fatalf("%+v", hits)
	}
}

func TestCreateNoteDefaultExt(t *testing.T) {
	dir := t.TempDir()
	p, err := createNote(dir, "sub/idea", ".txt")
	if err != nil || p != filepath.Join(dir, "sub", "idea.txt") {
		t.Fatalf("%s %v", p, err)
	}
	p, _ = createNote(dir, "data.json", ".txt")
	if filepath.Ext(p) != ".json" {
		t.Fatal(p)
	}
	if _, err := createNote(dir, "../escape", ".txt"); err == nil {
		t.Fatal("should refuse ..")
	}
}

func TestTreeRefreshToEmpty(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "test.txt")
	os.WriteFile(p, []byte("x"), 0o644)
	tr := NewFileTree(dir, false)
	if n := len(tr.GetRoot().GetChildren()); n != 1 {
		t.Fatalf("want 1 child, got %d", n)
	}
	os.Remove(p)
	tr.Invalidate()
	tr.Refresh()
	if n := len(tr.GetRoot().GetChildren()); n != 0 {
		t.Fatalf("removed file still listed (%d children)", n)
	}
	// periodic refresh (no Invalidate) must also notice
	os.WriteFile(p, []byte("x"), 0o644)
	tr.Refresh()
	os.Remove(p)
	tr.Refresh()
	if n := len(tr.GetRoot().GetChildren()); n != 0 {
		t.Fatalf("periodic refresh missed removal (%d children)", n)
	}
}

func TestSnippetKeepsShortLines(t *testing.T) {
	got := snippet("Sam: reviewing the rate-limit proposal", 19, 4, 80)
	if !strings.HasPrefix(got, "Sam: reviewing the ") {
		t.Fatalf("short line was trimmed: %q", got)
	}
	long := strings.Repeat("x", 200) + "needle" + strings.Repeat("y", 50)
	got = snippet(long, 200, 6, 60)
	if !strings.HasPrefix(got, "…") || !strings.Contains(got, "needle") {
		t.Fatalf("long line not scrolled to match: %q", got)
	}
}

func TestViDoubleEqualsFormatsBlock(t *testing.T) {
	e := newTestEditor(t, "intro\n\n{\"a\":\n1}\n\nend", true)
	keys(e, "jj==")
	if got := e.doc.Buf.Text(); got != "intro\n\n{\n    \"a\": 1\n}\n\nend" {
		t.Fatalf("==: %q", got)
	}
}
