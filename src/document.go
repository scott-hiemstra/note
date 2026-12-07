package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gdamore/tcell/v2"
)

const maxFileSize = 20 << 20

type snapshot struct {
	text   string
	cursor Pos
}

// Document is an open file plus its editing state.
type Document struct {
	Path     string
	Buf      *Buffer
	CRLF     bool
	BOM      bool
	ReadOnly bool
	Note     string // why it is read-only, etc.

	Dirty      bool
	DirtySince time.Time
	LastEdit   time.Time
	LastSave   time.Time
	SaveErr    error
	ModTime    time.Time
	Size       int64
	Missing    bool // deleted on disk

	// editor state, kept so switching files restores it
	Cursor  Pos
	Anchor  Pos
	HasSel  bool
	TopRow  int
	TopSeg  int
	LeftCol int

	undo, redo   []snapshot
	lastUndoKind string
	lastUndoAt   time.Time
	undoMerged   int

	hlVersion int
	hlWidth   int
	hl        [][]tcell.Style
	hlOK      bool
}

var errBinary = errors.New("looks like a binary file")

func LoadDocument(path string) (*Document, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if st.IsDir() {
		return nil, fmt.Errorf("%s is a folder", filepath.Base(path))
	}
	if st.Size() > maxFileSize {
		return nil, fmt.Errorf("%s is too large (%d MB)", filepath.Base(path), st.Size()>>20)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	probe := data
	if len(probe) > 8000 {
		probe = probe[:8000]
	}
	if bytes.IndexByte(probe, 0) >= 0 {
		return nil, errBinary
	}
	d := &Document{Path: path, ModTime: st.ModTime(), Size: st.Size(), hlVersion: -1}
	if bytes.HasPrefix(data, []byte("\xef\xbb\xbf")) {
		d.BOM = true
		data = data[3:]
	}
	if !utf8.Valid(data) {
		d.ReadOnly = true
		d.Note = "not UTF-8, opened read-only"
	}
	if st.Mode().Perm()&0o200 == 0 {
		d.ReadOnly = true
		d.Note = "file is not writable"
	}
	text := string(data)
	if strings.Contains(text, "\r\n") {
		d.CRLF = true
		text = strings.ReplaceAll(text, "\r\n", "\n")
	}
	d.Buf = NewBuffer(text)
	return d, nil
}

func (d *Document) Name() string { return filepath.Base(d.Path) }

func (d *Document) Bytes() []byte {
	text := d.Buf.Text()
	if d.CRLF {
		text = strings.ReplaceAll(text, "\n", "\r\n")
	}
	if d.BOM {
		text = "\xef\xbb\xbf" + text
	}
	return []byte(text)
}

// Save writes the document to disk atomically.
func (d *Document) Save() error {
	if d.ReadOnly {
		return nil
	}
	target := d.Path
	if real, err := filepath.EvalSymlinks(d.Path); err == nil {
		target = real // write through symlinks instead of replacing them
	}
	mode := os.FileMode(0o644)
	if st, err := os.Stat(target); err == nil {
		mode = st.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		d.SaveErr = err
		return err
	}
	if err := atomicWrite(target, d.Bytes(), mode); err != nil {
		d.SaveErr = err
		return err
	}
	if st, err := os.Stat(d.Path); err == nil {
		d.ModTime, d.Size = st.ModTime(), st.Size()
	}
	d.Dirty = false
	d.Missing = false
	d.SaveErr = nil
	d.LastSave = time.Now()
	return nil
}

// ChangedOnDisk reports whether someone else modified (or removed) the file.
func (d *Document) ChangedOnDisk() (changed, missing bool) {
	st, err := os.Stat(d.Path)
	if err != nil {
		return false, os.IsNotExist(err)
	}
	return !st.ModTime().Equal(d.ModTime) || st.Size() != d.Size, false
}

// Reload re-reads the file, keeping the cursor where possible.
func (d *Document) Reload() error {
	nd, err := LoadDocument(d.Path)
	if err != nil {
		return err
	}
	d.pushUndo(snapshot{d.Buf.Text(), d.Cursor})
	d.Buf.SetText(nd.Buf.Text())
	d.CRLF, d.BOM, d.ReadOnly, d.Note = nd.CRLF, nd.BOM, nd.ReadOnly, nd.Note
	d.ModTime, d.Size = nd.ModTime, nd.Size
	d.Dirty, d.Missing = false, false
	d.Cursor = d.Buf.Clamp(d.Cursor)
	d.HasSel = false
	return nil
}

func (d *Document) pushUndo(s snapshot) {
	d.undo = append(d.undo, s)
	if len(d.undo) > 1000 {
		d.undo = d.undo[len(d.undo)-1000:]
	}
	d.redo = nil
}

func atomicWrite(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	cleanup := func() { os.Remove(name) }
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Chmod(name, mode); err != nil {
		cleanup()
		return err
	}
	if err := os.Rename(name, path); err != nil {
		cleanup()
		return err
	}
	return nil
}
