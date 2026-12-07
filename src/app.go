package main

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type App struct {
	tv     *tview.Application
	screen tcell.Screen
	cfg    *Config
	root   string

	pages  *tview.Pages
	body   *tview.Flex
	tree   *FileTree
	editor *Editor
	bottom *tview.Pages
	status *StatusBar
	clip   *Clipboard

	docs      map[string]*Document
	prevFocus tview.Primitive

	message    string
	messageErr bool
	messageAt  time.Time

	findInput  *tview.InputField
	findOrigin Pos
	findVi     bool
	cmdInput   *tview.InputField
	cmdRange   [2]int // vi :'<,'> rows, -1 when unused

	lastExternalCheck time.Time
	lastTreeRefresh   time.Time
	quitting          bool
}

func NewApp(cfg *Config, root string) (*App, error) {
	fixLocale()
	screen, err := tcell.NewScreen()
	if err != nil && os.Getenv("TERM") != "xterm-256color" {
		// Unknown terminal type: common over SSH from newer terminals (e.g.
		// Ghostty's xterm-ghostty on Debian 12). They all speak xterm.
		if strings.Contains(os.Getenv("TERM"), "ghostty") || strings.Contains(os.Getenv("TERM"), "kitty") {
			os.Setenv("COLORTERM", "truecolor")
		}
		os.Setenv("TERM", "xterm-256color")
		screen, err = tcell.NewScreen()
	}
	if err != nil {
		return nil, err
	}
	// use the terminal's own background everywhere
	tview.Styles.PrimitiveBackgroundColor = tcell.ColorDefault
	a := &App{
		tv:     tview.NewApplication(),
		screen: screen,
		cfg:    cfg,
		root:   root,
		docs:   map[string]*Document{},
		clip:   &Clipboard{},
	}
	a.clip.osc52 = screen.SetClipboard
	a.tv.SetScreen(screen).EnableMouse(true).EnablePaste(true)

	a.editor = NewEditor(cfg, NewHighlighter(cfg.Theme), a.clip)
	a.editor.SetBorder(true).SetTitleAlign(tview.AlignLeft)
	a.editor.OnMessage = a.setMessage
	a.editor.OnContextMenu = a.editorMenu
	a.editor.vi.OnPrompt = a.viPrompt
	if !cfg.ViMode {
		a.editor.vi.mode = viInsert
	}

	a.tree = NewFileTree(root, cfg.ShowHidden)
	a.tree.OnOpen = a.open
	a.tree.OnContextMenu = a.treeMenu
	a.tree.SetInputCapture(a.treeKeys(a.tree.GetInputCapture()))

	a.status = NewStatusBar(a.statusLeft, a.statusRight)
	a.findInput = tview.NewInputField().SetLabel(" Find: ").
		SetFieldBackgroundColor(tcell.NewRGBColor(0x30, 0x30, 0x30))
	a.setupFind()
	a.cmdInput = tview.NewInputField().SetLabel(":").
		SetFieldBackgroundColor(tcell.NewRGBColor(0x30, 0x30, 0x30))
	a.setupCmd()

	a.bottom = tview.NewPages().
		AddPage("status", a.status, true, true).
		AddPage("find", a.findInput, true, false).
		AddPage("cmd", a.cmdInput, true, false)

	a.body = tview.NewFlex().
		AddItem(a.tree, cfg.SidebarWidth, 0, false).
		AddItem(a.editor, 0, 1, true)
	main := tview.NewFlex().SetDirection(tview.FlexRow).
		AddItem(a.body, 0, 1, true).
		AddItem(a.bottom, 1, 0, false)
	a.pages = tview.NewPages().AddPage("main", main, true, true)
	a.tv.SetRoot(a.pages, true)
	a.tv.SetInputCapture(a.globalKeys)
	a.tv.SetBeforeDrawFunc(func(tcell.Screen) bool { a.refreshChrome(); return false })
	return a, nil
}

// Run starts the UI and blocks until quit.
func (a *App) Run(openPath string) error {
	if openPath != "" {
		a.open(openPath)
	} else if last := readLastFile(); last != "" && strings.HasPrefix(last, a.root+string(os.PathSeparator)) {
		if _, err := os.Stat(last); err == nil {
			a.open(last)
		}
	}
	if a.editor.Doc() == nil {
		a.tv.SetFocus(a.tree)
	}
	sigs := make(chan os.Signal, 1)
	signal.Notify(sigs, syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT)
	go func() {
		<-sigs
		a.tv.QueueUpdate(func() {
			a.saveAll()
			a.tv.Stop()
		})
	}()
	stop := make(chan struct{})
	go func() {
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stop:
				return
			case <-t.C:
				a.tv.QueueUpdateDraw(a.tick)
			}
		}
	}()
	defer close(stop)
	defer a.saveAll() // last chance, also after a panic in the UI loop
	return a.tv.Run()
}

// fixLocale makes the terminal library assume UTF-8 when the account has no
// UTF-8 locale (C/POSIX). Every terminal people actually use is UTF-8.
func fixLocale() {
	cs := ""
	for _, v := range []string{"LC_ALL", "LC_CTYPE", "LANG"} {
		if cs = os.Getenv(v); cs != "" {
			break
		}
	}
	u := strings.ToUpper(cs)
	if !strings.Contains(u, "UTF-8") && !strings.Contains(u, "UTF8") {
		os.Setenv("LC_ALL", "C.UTF-8")
	}
}

// ---------- documents ----------

func (a *App) open(path string) {
	if cur := a.editor.Doc(); cur != nil {
		if cur.Path == path {
			a.tv.SetFocus(a.editor)
			return
		}
		a.saveDoc(cur)
	}
	d := a.docs[path]
	if d == nil {
		var err error
		d, err = LoadDocument(path)
		if err != nil {
			a.setMessage(fmt.Sprintf("Can't open %s: %v", filepath.Base(path), err), true)
			return
		}
		a.docs[path] = d
	} else if !d.Dirty {
		if changed, _ := d.ChangedOnDisk(); changed {
			d.Reload()
		}
	}
	a.editor.SetDocument(d)
	if !a.cfg.ViMode {
		a.editor.vi.mode = viInsert
	}
	a.tree.SetCurrentFile(path)
	a.tv.SetFocus(a.editor)
	if d.Note != "" {
		a.setMessage(d.Name()+": "+d.Note, true)
	}
	writeLastFile(path)
}

// closeCurrent saves and closes the open note, returning focus to the file list.
func (a *App) closeCurrent() {
	d := a.editor.Doc()
	if d == nil {
		return
	}
	if !a.saveDoc(d) {
		return // keep it open so the edits aren't lost
	}
	delete(a.docs, d.Path)
	a.editor.SetDocument(nil)
	a.tree.current = ""
	a.tree.rebuild()
	if n := a.tree.find(d.Path); n != nil {
		a.tree.SetCurrentNode(n)
	}
	writeLastFile("")
	a.tv.SetFocus(a.tree)
	a.setMessage("Closed "+d.Name(), false)
}

func (a *App) saveDoc(d *Document) bool {
	if d == nil || !d.Dirty || d.ReadOnly {
		return true
	}
	if err := d.Save(); err != nil {
		a.setMessage(fmt.Sprintf("Save failed for %s: %v", d.Name(), err), true)
		return false
	}
	return true
}

func (a *App) saveAll() bool {
	ok := true
	for _, d := range a.docs {
		if !a.saveDoc(d) {
			ok = false
		}
	}
	return ok
}

// tick runs twice a second: autosave, external changes, tree refresh.
func (a *App) tick() {
	now := time.Now()
	delay := time.Duration(a.cfg.AutosaveDelayMS) * time.Millisecond
	for _, d := range a.docs {
		if d.Dirty && !d.ReadOnly && (now.Sub(d.LastEdit) >= delay || now.Sub(d.DirtySince) >= 30*time.Second) {
			if d.SaveErr != nil && now.Sub(d.LastEdit) < 5*time.Second {
				continue // don't spam failing saves
			}
			a.saveDoc(d)
		}
	}
	if now.Sub(a.lastExternalCheck) >= 2*time.Second {
		a.lastExternalCheck = now
		a.checkExternal()
	}
	if now.Sub(a.lastTreeRefresh) >= 3*time.Second {
		a.lastTreeRefresh = now
		a.tree.Refresh()
	}
}

func (a *App) checkExternal() {
	d := a.editor.Doc()
	if d == nil || a.modalOpen() {
		return
	}
	changed, missing := d.ChangedOnDisk()
	switch {
	case missing && !d.Missing:
		d.Missing = true
		a.setMessage(d.Name()+" was deleted outside note; it will be re-saved if you edit it", true)
	case changed && !d.Dirty:
		if err := d.Reload(); err == nil {
			a.setMessage(d.Name()+" changed on disk and was reloaded (Ctrl+Z to undo)", false)
		}
	case changed && d.Dirty:
		a.confirm(d.Name()+" was changed by another program, and you have unsaved edits.",
			[]string{"Keep mine", "Load from disk"}, func(label string) {
				if label == "Load from disk" {
					d.Reload()
				} else {
					d.ModTime, d.Size = time.Time{}, -1
					a.saveDoc(d)
				}
			})
	}
}

func (a *App) quit() {
	if a.saveAll() {
		a.tv.Stop()
		return
	}
	a.confirm("Some notes could not be saved (see status bar). Quit anyway and lose those changes?",
		[]string{"Cancel", "Quit anyway"}, func(label string) {
			if label == "Quit anyway" {
				for _, d := range a.docs {
					d.Dirty = false
				}
				a.tv.Stop()
			}
		})
}

// ---------- messages & chrome ----------

func (a *App) setMessage(msg string, isErr bool) {
	a.message, a.messageErr, a.messageAt = msg, isErr, time.Now()
}

func (a *App) refreshChrome() {
	d := a.editor.Doc()
	title := " no file "
	if d != nil {
		rel, err := filepath.Rel(a.root, d.Path)
		if err != nil || strings.HasPrefix(rel, "..") {
			rel = prettyPath(d.Path)
		}
		title = " " + tview.Escape(rel)
		if d.Dirty {
			title += " [yellow]●[-]"
		}
		if d.ReadOnly {
			title += " [red][RO][-]"
		}
		title += " "
	}
	a.editor.SetTitle(title)
	focusCol := tcell.NewRGBColor(0x6c, 0xa8, 0xe0)
	dim := tcell.NewRGBColor(0x50, 0x50, 0x50)
	if a.editor.HasFocus() {
		a.editor.SetBorderColor(focusCol)
		a.tree.SetBorderColor(dim)
	} else if a.tree.HasFocus() {
		a.tree.SetBorderColor(focusCol)
		a.editor.SetBorderColor(dim)
	} else {
		a.tree.SetBorderColor(dim)
		a.editor.SetBorderColor(dim)
	}
}

func (a *App) statusLeft() string {
	if a.message != "" && time.Since(a.messageAt) < 6*time.Second {
		if a.messageErr {
			return "[#ff7070]" + tview.Escape(a.message)
		}
		return "[#a0e0a0]" + tview.Escape(a.message)
	}
	d := a.editor.Doc()
	if d == nil {
		return "[gray]F1 help · F10 menu · Ctrl+N new note · Ctrl+P search notes · Ctrl+Q quit"
	}
	switch {
	case d.SaveErr != nil:
		return "[#ff7070]not saved: " + tview.Escape(d.SaveErr.Error())
	case d.Dirty:
		return "[yellow]● editing…"
	case !d.LastSave.IsZero():
		return "[gray]saved " + d.LastSave.Format("15:04:05")
	}
	return "[gray]F1 help · F10 menu · right-click for format menu"
}

func (a *App) statusRight() string {
	var parts []string
	if m := a.editor.vi.ModeName(); m != "" {
		col := "#80c0ff"
		if a.editor.vi.mode == viInsert {
			col = "#a0e0a0"
		} else if a.editor.vi.inVisual() {
			col = "#e0a0e0"
		}
		parts = append(parts, "["+col+"::b]"+tview.Escape(m)+"[-::-]")
	}
	d := a.editor.Doc()
	if d != nil {
		if t := a.editor.SelectedText(); t != "" {
			parts = append(parts, fmt.Sprintf("%d selected", len([]rune(t))))
		}
		ln, col := a.editor.CursorInfo()
		parts = append(parts, fmt.Sprintf("Ln %d, Col %d", ln, col))
		lang := LanguageFor(d.Path)
		if lang == "" {
			lang = "Text"
		}
		parts = append(parts, lang)
		if d.CRLF {
			parts = append(parts, "CRLF")
		}
		if !a.cfg.WordWrap {
			parts = append(parts, "no-wrap")
		}
	}
	return strings.Join(parts, " [gray]│[-] ")
}

// ---------- keys ----------

func (a *App) globalKeys(ev *tcell.EventKey) *tcell.EventKey {
	if a.modalOpen() {
		if ev.Key() == tcell.KeyCtrlC {
			return nil
		}
		if ev.Key() == tcell.KeyCtrlQ {
			a.quit()
			return nil
		}
		return ev
	}
	inFind := a.findInput.HasFocus() || a.cmdInput.HasFocus()
	switch ev.Key() {
	case tcell.KeyCtrlQ:
		a.quit()
		return nil
	case tcell.KeyCtrlS:
		if d := a.editor.Doc(); d != nil {
			if d.ReadOnly {
				a.setMessage("Read-only: "+d.Note, true)
			} else if err := d.Save(); err != nil {
				a.setMessage("Save failed: "+err.Error(), true)
			} else {
				a.setMessage("Saved "+d.Name(), false)
			}
		}
		return nil
	case tcell.KeyCtrlN:
		a.newNote()
		return nil
	case tcell.KeyCtrlW:
		a.closeFind()
		a.closeCurrent()
		return nil
	case tcell.KeyCtrlP:
		a.closeFind()
		a.openSearchAll()
		return nil
	case tcell.KeyCtrlF:
		if a.editor.Doc() != nil {
			a.openFind(false, false)
		}
		return nil
	case tcell.KeyCtrlG:
		a.gotoLine()
		return nil
	case tcell.KeyCtrlE, tcell.KeyCtrlB: // Ctrl+B is tmux's prefix, so Ctrl+E is the main key
		a.closeFind()
		if a.tree.HasFocus() {
			a.tv.SetFocus(a.editor)
		} else {
			a.tv.SetFocus(a.tree)
		}
		return nil
	case tcell.KeyF1:
		a.showHelp()
		return nil
	case tcell.KeyF10:
		a.appMenu()
		return nil
	case tcell.KeyF5:
		a.tree.Invalidate()
		a.tree.Refresh()
		return nil
	case tcell.KeyCtrlC:
		if inFind {
			a.closeFind()
			return nil
		}
		// return a copy: tview quits on the original Ctrl+C event
		return tcell.NewEventKey(ev.Key(), ev.Rune(), ev.Modifiers())
	case tcell.KeyRune:
		if ev.Modifiers()&tcell.ModAlt != 0 && !inFind {
			switch ev.Rune() {
			case 'f', 'F':
				a.editor.Format(KindAuto)
				return nil
			case 'z', 'Z':
				a.toggleWrap()
				return nil
			case 'v', 'V':
				a.toggleVi()
				return nil
			case 'n', 'N':
				a.toggleLineNumbers()
				return nil
			}
		}
	}
	return ev
}

func (a *App) treeKeys(prev func(*tcell.EventKey) *tcell.EventKey) func(*tcell.EventKey) *tcell.EventKey {
	return func(ev *tcell.EventKey) *tcell.EventKey {
		ref := a.tree.Selected()
		switch ev.Key() {
		case tcell.KeyEscape:
			if a.editor.Doc() != nil {
				a.tv.SetFocus(a.editor)
			}
			return nil
		case tcell.KeyF2:
			a.renameEntry(ref)
			return nil
		case tcell.KeyDelete:
			a.deleteEntry(ref)
			return nil
		case tcell.KeyRune:
			switch ev.Rune() {
			case 'n':
				a.newNote()
				return nil
			case 'N':
				a.newFolder()
				return nil
			case 'r':
				a.renameEntry(ref)
				return nil
			case 'd':
				a.deleteEntry(ref)
				return nil
			case '.':
				a.toggleHidden()
				return nil
			}
		}
		return prev(ev)
	}
}

// ---------- menus ----------

func (a *App) editorMenu(x, y int) {
	ed := a.editor
	items := []menuItem{
		{"Format (auto-detect)", "Alt+F", func() { ed.Format(KindAuto) }},
		{"Format as JSON", "", func() { ed.Format(KindJSON) }},
		{"Format as XML", "", func() { ed.Format(KindXML) }},
		{"Format as YAML", "", func() { ed.Format(KindYAML) }},
		{"Minify JSON", "", ed.Minify},
		{menuSep, "", nil},
		{"Cut", "Ctrl+X", ed.Cut},
		{"Copy", "Ctrl+C", func() { ed.Copy() }},
		{"Paste", "Ctrl+V", ed.Paste},
		{"Select all", "Ctrl+A", ed.SelectAll},
		{menuSep, "", nil},
		{"Find in note…", "Ctrl+F", func() { a.openFind(false, false) }},
		{"Search all notes…", "Ctrl+P", a.openSearchAll},
	}
	title := "Format block"
	if _, _, ok := ed.selRange(); ok {
		title = "Format selection"
	}
	a.showMenu(x, y+1, title, items)
}

func (a *App) treeMenu(x, y int, ref *nodeRef) {
	var items []menuItem
	if ref != nil && !ref.dir {
		items = append(items, menuItem{"Open", "Enter", func() { a.open(ref.path) }})
		if d := a.editor.Doc(); d != nil && d.Path == ref.path {
			items = append(items, menuItem{"Close", "Ctrl+W", a.closeCurrent})
		}
	}
	items = append(items,
		menuItem{"New note…", "n", a.newNote},
		menuItem{"New folder…", "N", a.newFolder},
	)
	if ref != nil && ref.path != a.root {
		items = append(items,
			menuItem{"Rename…", "r / F2", func() { a.renameEntry(ref) }},
			menuItem{"Move to trash…", "d / Del", func() { a.deleteEntry(ref) }},
		)
	}
	hidden := "Show hidden files"
	if a.cfg.ShowHidden {
		hidden = "Hide hidden files"
	}
	items = append(items, menuItem{menuSep, "", nil},
		menuItem{hidden, ".", a.toggleHidden},
		menuItem{"Refresh", "F5", func() { a.tree.Invalidate(); a.tree.Refresh() }})
	a.prevFocus = a.tree
	a.showMenu(x, y+1, "", items)
}

func (a *App) appMenu() {
	check := func(b bool) string {
		if b {
			return "[x] "
		}
		return "[ ] "
	}
	items := []menuItem{
		{"New note…", "Ctrl+N", a.newNote},
		{"New folder…", "", a.newFolder},
		{"Save now", "Ctrl+S", func() { a.saveDoc(a.editor.Doc()) }},
		{"Close note", "Ctrl+W", a.closeCurrent},
		{"Search all notes…", "Ctrl+P", a.openSearchAll},
		{"Find in note…", "Ctrl+F", func() { a.openFind(false, false) }},
		{"Go to line…", "Ctrl+G", a.gotoLine},
		{"Format block/selection", "Alt+F", func() { a.editor.Format(KindAuto) }},
		{menuSep, "", nil},
		{check(a.cfg.ViMode) + "Vi mode", "Alt+V", a.toggleVi},
		{check(a.cfg.WordWrap) + "Word wrap", "Alt+Z", a.toggleWrap},
		{check(a.cfg.LineNumbers) + "Line numbers", "Alt+N", a.toggleLineNumbers},
		{check(a.cfg.ShowHidden) + "Show hidden files", "", a.toggleHidden},
		{"Open settings file", "", func() { a.openSettings() }},
		{menuSep, "", nil},
		{"Help", "F1", a.showHelp},
		{"Quit", "Ctrl+Q", a.quit},
	}
	_, _, w, _ := a.pages.GetRect()
	a.showMenu(w/2-20, 2, "Menu", items)
}

// ---------- toggles ----------

func (a *App) saveConfig() {
	if err := a.cfg.Save(); err != nil {
		a.setMessage("Couldn't save settings: "+err.Error(), true)
	}
}

func (a *App) toggleVi() {
	a.cfg.ViMode = !a.cfg.ViMode
	a.editor.vi.SetEnabled(a.cfg.ViMode)
	a.saveConfig()
	if a.cfg.ViMode {
		a.setMessage("Vi mode on (Esc = normal, i = insert, :w :q work)", false)
	} else {
		a.setMessage("Vi mode off", false)
	}
}

func (a *App) toggleWrap() {
	a.cfg.WordWrap = !a.cfg.WordWrap
	a.editor.needScroll = true
	a.saveConfig()
}

func (a *App) toggleLineNumbers() {
	a.cfg.LineNumbers = !a.cfg.LineNumbers
	a.saveConfig()
}

func (a *App) toggleHidden() {
	a.cfg.ShowHidden = !a.cfg.ShowHidden
	a.tree.showHidden = a.cfg.ShowHidden
	a.tree.Invalidate()
	a.tree.Refresh()
	a.saveConfig()
}

func (a *App) openSettings() {
	a.saveConfig()
	a.setMessage("Settings file: "+prettyPath(a.cfg.path)+" (restart note after editing)", false)
	a.open(a.cfg.path)
}

// ---------- file operations ----------

func (a *App) newNote() {
	dir := a.tree.TargetDir()
	rel, _ := filepath.Rel(a.root, dir)
	where := "Notes"
	if rel != "." {
		where = rel
	}
	a.prompt("New note in "+where, "Name: ", "", func(name string) {
		if strings.TrimSpace(name) == "" {
			name = time.Now().Format("2006-01-02 1504")
		}
		path, err := createNote(dir, name, a.cfg.DefaultExtension)
		if err != nil {
			a.setMessage("Can't create note: "+err.Error(), true)
			return
		}
		a.tree.Invalidate()
		a.tree.Refresh()
		a.open(path)
	})
}

func (a *App) newFolder() {
	dir := a.tree.TargetDir()
	a.prompt("New folder", "Name: ", "", func(name string) {
		path, err := createFolder(dir, name)
		if err != nil {
			a.setMessage("Can't create folder: "+err.Error(), true)
			return
		}
		a.tree.expanded[path] = true
		a.tree.Invalidate()
		a.tree.Refresh()
		if n := a.tree.find(path); n != nil {
			a.tree.SetCurrentNode(n)
		}
		a.tv.SetFocus(a.tree)
	})
}

func (a *App) renameEntry(ref *nodeRef) {
	if ref == nil || ref.path == a.root {
		return
	}
	old := ref.path
	a.prompt("Rename", "New name: ", filepath.Base(old), func(name string) {
		a.saveAll()
		target, err := renamePath(old, name)
		if err != nil {
			a.setMessage("Rename failed: "+err.Error(), true)
			return
		}
		// move open documents along
		for p, d := range a.docs {
			if p == old || strings.HasPrefix(p, old+string(os.PathSeparator)) {
				np := target + strings.TrimPrefix(p, old)
				delete(a.docs, p)
				d.Path = np
				d.hlOK = false
				a.docs[np] = d
			}
		}
		if a.tree.expanded[old] {
			a.tree.expanded[target] = true
		}
		a.tree.Invalidate()
		if d := a.editor.Doc(); d != nil {
			a.tree.SetCurrentFile(d.Path)
		} else {
			a.tree.Refresh()
		}
		if n := a.tree.find(target); n != nil {
			a.tree.SetCurrentNode(n)
		}
		a.setMessage("Renamed to "+filepath.Base(target), false)
	})
}

func (a *App) deleteEntry(ref *nodeRef) {
	if ref == nil || ref.path == a.root {
		return
	}
	kind := "note"
	if ref.dir {
		kind = "folder and everything in it"
	}
	a.confirm(fmt.Sprintf("Move %s \"%s\" to the trash?", kind, filepath.Base(ref.path)),
		[]string{"Move to trash", "Cancel"}, func(label string) {
			if label != "Move to trash" {
				return
			}
			p := ref.path
			for dp, d := range a.docs {
				if dp == p || strings.HasPrefix(dp, p+string(os.PathSeparator)) {
					d.Save() // so the trashed copy has the latest text
				}
			}
			if err := moveToTrash(p); err != nil {
				a.setMessage("Couldn't move to trash: "+err.Error(), true)
				return
			}
			for dp := range a.docs {
				if dp == p || strings.HasPrefix(dp, p+string(os.PathSeparator)) {
					if cur := a.editor.Doc(); cur != nil && cur.Path == dp {
						a.editor.SetDocument(nil)
					}
					delete(a.docs, dp)
				}
			}
			a.tree.Invalidate()
			a.tree.Refresh()
			a.setMessage("Moved "+filepath.Base(p)+" to the trash", false)
			a.tv.SetFocus(a.tree)
		})
}

// ---------- find bar ----------

func (a *App) openFind(viMode, backward bool) {
	d := a.editor.Doc()
	if d == nil {
		return
	}
	a.findVi = viMode
	a.findOrigin = d.Cursor
	if aPos, _, ok := a.editor.selRange(); ok {
		a.findOrigin = aPos
	}
	label := " Find: "
	if viMode {
		label = "/"
		if backward {
			label = "?"
		}
	}
	a.findInput.SetLabel(label)
	init := a.editor.SearchTerm()
	if sel := a.editor.SelectedText(); sel != "" && !strings.Contains(sel, "\n") && !viMode {
		init = sel
	}
	if viMode {
		init = ""
	}
	a.findInput.SetText(init)
	a.bottom.SwitchToPage("find")
	a.tv.SetFocus(a.findInput)
}

func (a *App) closeFind() {
	if name, _ := a.bottom.GetFrontPage(); name != "status" {
		a.bottom.SwitchToPage("status")
		a.tv.SetFocus(a.editor)
	}
}

func (a *App) setupFind() {
	a.findInput.SetChangedFunc(func(text string) {
		if a.editor.Doc() == nil {
			return
		}
		a.editor.SetSearch(text)
		if text == "" {
			return
		}
		a.editor.SetCursor(a.findOrigin)
		backward := a.findInput.GetLabel() == "?"
		if !a.editor.FindNext(backward, true) {
			a.setMessage("Not found: "+text, true)
		}
	})
	a.findInput.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		switch ev.Key() {
		case tcell.KeyEnter:
			if a.findVi {
				a.closeFind()
				return nil
			}
			fallthrough
		case tcell.KeyDown, tcell.KeyF3:
			if !a.editor.FindNext(ev.Modifiers()&tcell.ModShift != 0, false) {
				a.setMessage("Not found: "+a.editor.SearchTerm(), true)
			}
			return nil
		case tcell.KeyUp:
			a.editor.FindNext(true, false)
			return nil
		case tcell.KeyEscape:
			if !a.findVi {
				a.editor.SetSearch("")
			}
			a.closeFind()
			return nil
		}
		return ev
	})
}

func (a *App) gotoLine() {
	d := a.editor.Doc()
	if d == nil {
		return
	}
	a.prompt("Go to line", fmt.Sprintf("Line (1-%d): ", d.Buf.LineCount()), "", func(s string) {
		n, err := strconv.Atoi(strings.TrimSpace(s))
		if err != nil {
			return
		}
		a.editor.SetCursor(Pos{n - 1, 0})
		a.tv.SetFocus(a.editor)
	})
}

// ---------- vi command line ----------

func (a *App) viPrompt(prefix rune) {
	switch prefix {
	case '/', '?':
		a.openFind(true, prefix == '?')
	case ':':
		a.cmdRange = [2]int{-1, -1}
		init := ""
		if a.editor.vi.inVisual() {
			r1, r2 := a.editor.selectedRows()
			a.cmdRange = [2]int{r1, r2}
			init = "'<,'>"
		}
		a.cmdInput.SetText(init)
		a.bottom.SwitchToPage("cmd")
		a.tv.SetFocus(a.cmdInput)
	}
}

func (a *App) setupCmd() {
	a.cmdInput.SetDoneFunc(func(k tcell.Key) {
		cmd := a.cmdInput.GetText()
		a.closeFind()
		if k == tcell.KeyEnter {
			a.runCommand(cmd)
		}
	})
}

// parseSub splits "s/pat/rep/flags" (any delimiter; \/ escapes it).
func parseSub(cmd string) (pat, rep, flags string, ok bool) {
	if len(cmd) < 3 || cmd[0] != 's' {
		return
	}
	rs := []rune(cmd[1:])
	delim := rs[0]
	if delim == ' ' || (delim >= 'a' && delim <= 'z') || (delim >= 'A' && delim <= 'Z') {
		return
	}
	var parts []string
	var cur []rune
	for i := 1; i < len(rs); i++ {
		if rs[i] == '\\' && i+1 < len(rs) && rs[i+1] == delim {
			cur = append(cur, delim)
			i++
			continue
		}
		if rs[i] == delim {
			parts = append(parts, string(cur))
			cur = nil
			continue
		}
		cur = append(cur, rs[i])
	}
	parts = append(parts, string(cur))
	if len(parts) < 2 || len(parts) > 3 {
		return
	}
	if len(parts) == 3 {
		flags = parts[2]
		if strings.Trim(flags, "gi") != "" {
			return
		}
	}
	return parts[0], parts[1], flags, true
}

func (a *App) runCommand(cmd string) {
	ed := a.editor
	cmd = strings.TrimSpace(cmd)
	rng := a.cmdRange
	a.cmdRange = [2]int{-1, -1}
	if strings.HasPrefix(cmd, "'<,'>") {
		cmd = cmd[5:]
	} else {
		rng = [2]int{-1, -1}
	}
	whole := false
	if strings.HasPrefix(cmd, "%") {
		whole = true
		cmd = cmd[1:]
	}
	ed.vi.exitVisual()
	switch cmd {
	case "w", "write":
		if d := ed.Doc(); d != nil {
			if err := d.Save(); err != nil {
				a.setMessage("Save failed: "+err.Error(), true)
			} else {
				a.setMessage(fmt.Sprintf("\"%s\" written", d.Name()), false)
			}
		}
		return
	case "bd", "bdelete", "close", "clo":
		a.closeCurrent()
		return
	case "q", "quit", "wq", "x", "q!", "qa", "wqa", "xa", "qa!":
		a.quit()
		return
	case "noh", "nohlsearch":
		ed.SetSearch("")
		return
	case "set wrap":
		a.cfg.WordWrap = false
		a.toggleWrap()
		return
	case "set nowrap":
		a.cfg.WordWrap = true
		a.toggleWrap()
		return
	case "set nu", "set number":
		a.cfg.LineNumbers = false
		a.toggleLineNumbers()
		return
	case "set nonu", "set nonumber":
		a.cfg.LineNumbers = true
		a.toggleLineNumbers()
		return
	case "fmt", "format", "fmt json", "fmt xml", "fmt yaml", "format json", "format xml", "format yaml":
		kind := KindAuto
		switch {
		case strings.HasSuffix(cmd, "json"):
			kind = KindJSON
		case strings.HasSuffix(cmd, "xml"):
			kind = KindXML
		case strings.HasSuffix(cmd, "yaml"):
			kind = KindYAML
		}
		if d := ed.Doc(); d != nil && rng[0] >= 0 {
			ed.Select(Pos{rng[0], 0}, Pos{rng[1], d.Buf.LineLen(rng[1])})
		} else if whole && ed.Doc() != nil {
			ed.SelectAll()
		}
		ed.Format(kind)
		return
	case "":
		return
	}
	if n, err := strconv.Atoi(cmd); err == nil {
		if ed.Doc() != nil {
			ed.SetCursor(Pos{n - 1, ed.vi.firstNonBlank(max(0, min(n-1, ed.Doc().Buf.LineCount()-1)))})
		}
		return
	}
	if pat, rep, flags, ok := parseSub(cmd); ok && ed.Doc() != nil {
		a.substitute(pat, rep, flags, whole, rng)
		return
	}
	a.setMessage("Unknown command: "+cmd, true)
}

func (a *App) substitute(pat, rep, flags string, whole bool, rng [2]int) {
	ed := a.editor
	d := ed.Doc()
	if pat == "" {
		pat = regexp.QuoteMeta(ed.SearchTerm())
	}
	if strings.Contains(flags, "i") {
		pat = "(?i)" + pat
	}
	re, err := regexp.Compile(pat)
	if err != nil {
		a.setMessage("Bad pattern: "+err.Error(), true)
		return
	}
	// vim-style \1 → Go ${1}
	rep = regexp.MustCompile(`\\(\d)`).ReplaceAllString(rep, `$${$1}`)
	r1, r2 := d.Cursor.Row, d.Cursor.Row
	if whole {
		r1, r2 = 0, d.Buf.LineCount()-1
	} else if rng[0] >= 0 {
		r1, r2 = rng[0], rng[1]
	}
	count := 0
	global := strings.Contains(flags, "g")
	ed.breakUndo()
	ed.replaceLines(r1, r2, func(ls []string) []string {
		for i, l := range ls {
			if global {
				count += len(re.FindAllStringIndex(l, -1))
				ls[i] = re.ReplaceAllString(l, rep)
			} else if loc := re.FindStringSubmatchIndex(l); loc != nil {
				count++
				var dst []byte
				dst = re.ExpandString(dst, rep, l, loc)
				ls[i] = l[:loc[0]] + string(dst) + l[loc[1]:]
			}
		}
		return ls
	}, false)
	ed.SetCursor(Pos{r1, 0})
	a.setMessage(fmt.Sprintf("%d substitution(s)", count), count == 0)
}

// ---------- help ----------

const helpText = `[::b]note[::-] — notes in %s (autosaved %.1fs after you stop typing)

[yellow::b]Files[-::-]
  Ctrl+N          new note (".txt" added unless you type an extension; "work/todo" makes folders)
  Ctrl+E          switch between file list and editor (or Ctrl+B)   Esc  back to editor
  In the list:    Enter open · n new note · N new folder · r/F2 rename · d/Del trash · . hidden files
  Right-click     file list menu (new, rename, trash…)
  Ctrl+W          close the note (it's saved first)
  Ctrl+S          save now (not needed: notes save themselves)

[yellow::b]Editing[-::-]
  Ctrl+C / X / V  copy / cut / paste      (Ctrl+Shift+V pastes from the terminal too)
  Ctrl+Z / Y      undo / redo             Ctrl+A select all
  Shift+arrows    select                  Ctrl+←/→ word left/right
  Ctrl+D          duplicate line(s)       Ctrl+K delete line(s)
  Alt+↑/↓         move line(s)            Tab / Shift+Tab indent / unindent
  Mouse           click, drag to select, double-click a word, wheel to scroll

[yellow::b]Format JSON / XML / YAML[-::-]
  Select text, or just put the cursor in a block (paragraph), then right-click → Format,
  or press Alt+F to auto-detect. Data files (.json/.xml/.yaml) format the whole file.

[yellow::b]Find[-::-]
  Ctrl+F          find in this note (Enter/↓ next, ↑ previous, Esc close)   F3 / Shift+F3 next/prev
  Ctrl+P          search all notes (names and contents)
  Ctrl+G          go to line

[yellow::b]View[-::-]
  F10 menu · Alt+Z word wrap · Alt+N line numbers · Alt+V vi mode · F5 refresh list · Ctrl+Q quit

[yellow::b]Vi mode[-::-] (Alt+V)
  Normal: hjkl w b e 0 ^ $ gg G f/t/F/T ; , %% { } H M L · counts (3dd, 5j)
  Edit:   i a I A o O x X s S C D r J ~ p P u Ctrl+R · d c y > < = with motions or iw aw i" i( i{ …
  Visual: v V then d y c > < = J ~ u U p o
  Search: / ? n N * #      Command: :w :q :wq :bd (close) :42 :noh :set wrap/nowrap/nu/nonu
          :s/old/new/g  :%%s/old/new/g  :'<,'>s/…  :fmt [json|xml|yaml]
  '=' formats (visual selection or ==); yanks and deletes go to the system clipboard.

Settings: %s
[gray]Press Esc or F1 to close.`

func (a *App) showHelp() {
	if a.pages.HasPage("help") {
		a.pages.RemovePage("help")
		a.restoreFocus()
		return
	}
	tv := tview.NewTextView().SetDynamicColors(true).SetScrollable(true).SetWrap(false)
	tv.SetText(fmt.Sprintf(helpText, prettyPath(a.root), float64(a.cfg.AutosaveDelayMS)/1000, prettyPath(a.cfg.path)))
	tv.SetBorder(true).SetTitle(" Help ").SetBorderPadding(0, 0, 1, 1)
	closeHelp := func() {
		a.pages.RemovePage("help")
		a.restoreFocus()
	}
	tv.SetInputCapture(func(ev *tcell.EventKey) *tcell.EventKey {
		if ev.Key() == tcell.KeyF1 || ev.Rune() == 'q' {
			closeHelp()
			return nil
		}
		return ev
	})
	ov := newOverlay(tv, 104, 44)
	ov.onEsc = closeHelp
	ov.onOutside = closeHelp
	a.prevFocus = a.tv.GetFocus()
	a.pages.AddPage("help", ov, true, true)
	a.tv.SetFocus(ov)
}

// ---------- last file ----------

func stateFile() string {
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "note", "last-file")
}

func readLastFile() string {
	f := stateFile()
	if f == "" {
		return ""
	}
	b, _ := os.ReadFile(f)
	return strings.TrimSpace(string(b))
}

func writeLastFile(path string) {
	f := stateFile()
	if f == "" {
		return
	}
	os.MkdirAll(filepath.Dir(f), 0o755)
	os.WriteFile(f, []byte(path+"\n"), 0o644)
}
