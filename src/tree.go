package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"
)

type nodeRef struct {
	path string
	dir  bool
}

// FileTree shows the notes folder.
type FileTree struct {
	*tview.TreeView
	root       string
	showHidden bool
	expanded   map[string]bool
	current    string // path of the open file, highlighted
	sig        string
	stale      bool

	OnOpen        func(path string)
	OnContextMenu func(x, y int, ref *nodeRef)
}

var (
	colDir     = tcell.NewRGBColor(0x6c, 0xa8, 0xe0)
	colFile    = tcell.ColorDefault
	colCurrent = tcell.NewRGBColor(0xe6, 0xc0, 0x5c)
)

func NewFileTree(root string, showHidden bool) *FileTree {
	t := &FileTree{TreeView: tview.NewTreeView(), root: root, showHidden: showHidden, expanded: map[string]bool{}}
	t.SetBorder(true).SetTitle(" " + prettyPath(root) + " ").SetTitleAlign(tview.AlignLeft)
	t.SetGraphics(true).SetGraphicsColor(tcell.NewRGBColor(0x50, 0x50, 0x50))
	t.SetSelectedFunc(func(n *tview.TreeNode) {
		ref, _ := n.GetReference().(*nodeRef)
		if ref == nil {
			return
		}
		if ref.dir {
			t.toggle(n, ref)
		} else if t.OnOpen != nil {
			t.OnOpen(ref.path)
		}
	})
	t.SetInputCapture(t.keys)
	t.SetMouseCapture(t.mouse)
	t.Refresh()
	return t
}

func prettyPath(p string) string {
	home, _ := os.UserHomeDir()
	if home != "" && strings.HasPrefix(p, home) {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}

func (t *FileTree) toggle(n *tview.TreeNode, ref *nodeRef) {
	if ref.path == t.root {
		return
	}
	t.expanded[ref.path] = !n.IsExpanded()
	n.SetExpanded(!n.IsExpanded())
	t.label(n, ref)
}

func (t *FileTree) label(n *tview.TreeNode, ref *nodeRef) {
	// applied last: SetColor would otherwise turn the highlight into the text colour
	defer n.SetSelectedTextStyle(tcell.StyleDefault.Background(colSelection).Foreground(tcell.ColorWhite))
	name := filepath.Base(ref.path)
	if ref.path == t.root {
		n.SetText("Notes").SetColor(colDir)
		return
	}
	if ref.dir {
		icon := "▸ "
		if n.IsExpanded() {
			icon = "▾ "
		}
		n.SetText(icon + name).SetColor(colDir)
		return
	}
	n.SetText(name)
	if ref.path == t.current {
		n.SetColor(colCurrent)
	} else {
		n.SetColor(colFile)
	}
}

type entry struct {
	path string
	dir  bool
}

func (t *FileTree) list(dir string) []entry {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []entry
	for _, e := range ents {
		name := e.Name()
		if !t.showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		p := filepath.Join(dir, name)
		isDir := e.IsDir()
		if e.Type()&os.ModeSymlink != 0 {
			if st, err := os.Stat(p); err == nil {
				isDir = st.IsDir()
			}
		}
		out = append(out, entry{p, isDir})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].dir != out[j].dir {
			return out[i].dir
		}
		return strings.ToLower(filepath.Base(out[i].path)) < strings.ToLower(filepath.Base(out[j].path))
	})
	return out
}

// signature is a cheap fingerprint of the tree, so refreshes only rebuild on change.
func (t *FileTree) signature() string {
	var sb strings.Builder
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		if depth > 12 {
			return
		}
		for _, e := range t.list(dir) {
			sb.WriteString(e.path)
			sb.WriteByte('\n')
			if e.dir {
				walk(e.path, depth+1)
			}
		}
	}
	walk(t.root, 0)
	return sb.String()
}

// Invalidate makes the next Refresh rebuild even if nothing seems changed.
func (t *FileTree) Invalidate() { t.stale = true }

// Refresh rebuilds the tree if anything changed on disk.
func (t *FileTree) Refresh() {
	sig := t.signature()
	if sig == t.sig && !t.stale && t.GetRoot() != nil {
		return
	}
	t.sig, t.stale = sig, false
	t.rebuild()
}

func (t *FileTree) rebuild() {
	var selPath string
	if cur := t.GetCurrentNode(); cur != nil {
		if ref, ok := cur.GetReference().(*nodeRef); ok {
			selPath = ref.path
		}
	}
	rootRef := &nodeRef{path: t.root, dir: true}
	root := tview.NewTreeNode("").SetReference(rootRef).SetSelectable(true)
	t.label(root, rootRef)
	var sel *tview.TreeNode
	var add func(parent *tview.TreeNode, dir string, depth int)
	add = func(parent *tview.TreeNode, dir string, depth int) {
		if depth > 12 {
			return
		}
		for _, e := range t.list(dir) {
			ref := &nodeRef{path: e.path, dir: e.dir}
			n := tview.NewTreeNode("").SetReference(ref).SetSelectable(true)
			if e.dir {
				n.SetExpanded(t.expanded[e.path])
				add(n, e.path, depth+1)
			}
			t.label(n, ref)
			parent.AddChild(n)
			if e.path == selPath {
				sel = n
			}
		}
	}
	add(root, t.root, 0)
	t.SetRoot(root)
	if sel == nil {
		sel = root
		if kids := root.GetChildren(); len(kids) > 0 {
			sel = kids[0]
		}
	}
	t.SetCurrentNode(sel)
}

// SetCurrentFile highlights the open file and reveals it.
func (t *FileTree) SetCurrentFile(path string) {
	t.current = path
	for dir := filepath.Dir(path); strings.HasPrefix(dir, t.root) && dir != t.root; dir = filepath.Dir(dir) {
		t.expanded[dir] = true
	}
	t.rebuild()
	if n := t.find(path); n != nil {
		t.SetCurrentNode(n)
	}
}

func (t *FileTree) find(path string) *tview.TreeNode {
	var found *tview.TreeNode
	t.GetRoot().Walk(func(n, _ *tview.TreeNode) bool {
		if ref, ok := n.GetReference().(*nodeRef); ok && ref.path == path {
			found = n
			return false
		}
		return true
	})
	return found
}

// Selected returns the selected entry.
func (t *FileTree) Selected() *nodeRef {
	if n := t.GetCurrentNode(); n != nil {
		ref, _ := n.GetReference().(*nodeRef)
		return ref
	}
	return nil
}

// TargetDir is the folder new items go into, based on the selection.
func (t *FileTree) TargetDir() string {
	ref := t.Selected()
	if ref == nil {
		return t.root
	}
	if ref.dir {
		return ref.path
	}
	return filepath.Dir(ref.path)
}

func (t *FileTree) keys(ev *tcell.EventKey) *tcell.EventKey {
	n := t.GetCurrentNode()
	if n == nil {
		return ev
	}
	ref, _ := n.GetReference().(*nodeRef)
	switch ev.Key() {
	case tcell.KeyRight:
		if ref != nil && ref.dir && !n.IsExpanded() {
			t.toggle(n, ref)
			return nil
		}
	case tcell.KeyLeft:
		if ref != nil && ref.dir && n.IsExpanded() && ref.path != t.root {
			t.toggle(n, ref)
			return nil
		}
		if parent := t.parentOf(n); parent != nil {
			t.SetCurrentNode(parent)
		}
		return nil
	case tcell.KeyRune:
		switch ev.Rune() {
		case 'l':
			return tcell.NewEventKey(tcell.KeyRight, 0, tcell.ModNone)
		case 'h':
			return tcell.NewEventKey(tcell.KeyLeft, 0, tcell.ModNone)
		}
	}
	return ev
}

func (t *FileTree) parentOf(target *tview.TreeNode) *tview.TreeNode {
	var parent *tview.TreeNode
	t.GetRoot().Walk(func(n, p *tview.TreeNode) bool {
		if n == target {
			parent = p
			return false
		}
		return true
	})
	return parent
}

// visibleNodes lists nodes in display order (as TreeView draws them).
func (t *FileTree) visibleNodes() []*tview.TreeNode {
	var out []*tview.TreeNode
	var walk func(n *tview.TreeNode)
	walk = func(n *tview.TreeNode) {
		out = append(out, n)
		if n.IsExpanded() {
			for _, c := range n.GetChildren() {
				walk(c)
			}
		}
	}
	if r := t.GetRoot(); r != nil {
		walk(r)
	}
	return out
}

func (t *FileTree) mouse(action tview.MouseAction, ev *tcell.EventMouse) (tview.MouseAction, *tcell.EventMouse) {
	if action != tview.MouseRightClick && action != tview.MouseRightDown {
		return action, ev
	}
	mx, my := ev.Position()
	if !t.InRect(mx, my) {
		return action, ev
	}
	if action == tview.MouseRightDown {
		return action, nil
	}
	_, y, _, _ := t.GetInnerRect()
	row := my - y + t.GetScrollOffset()
	nodes := t.visibleNodes()
	var ref *nodeRef
	if row >= 0 && row < len(nodes) {
		t.SetCurrentNode(nodes[row])
		ref, _ = nodes[row].GetReference().(*nodeRef)
	}
	if t.OnContextMenu != nil {
		t.OnContextMenu(mx, my, ref)
	}
	return action, nil
}
