package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// cleanName validates a name typed by the user (may contain sub-folders).
func cleanName(name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", errors.New("name is empty")
	}
	if filepath.IsAbs(name) {
		return "", errors.New("use a name relative to the folder, not an absolute path")
	}
	clean := filepath.Clean(name)
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", errors.New("name can't leave the notes folder")
	}
	return clean, nil
}

// createNote creates an empty file (adding the default extension when the
// name has none) and returns its path. An existing file is just returned.
func createNote(dir, name, defExt string) (string, error) {
	clean, err := cleanName(name)
	if err != nil {
		return "", err
	}
	if filepath.Ext(clean) == "" && defExt != "" {
		clean += defExt
	}
	path := filepath.Join(dir, clean)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return "", err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if errors.Is(err, os.ErrExist) {
		return path, nil
	}
	if err != nil {
		return "", err
	}
	return path, f.Close()
}

func createFolder(dir, name string) (string, error) {
	clean, err := cleanName(name)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, clean)
	return path, os.MkdirAll(path, 0o755)
}

func renamePath(old, newName string) (string, error) {
	clean, err := cleanName(newName)
	if err != nil {
		return "", err
	}
	target := filepath.Join(filepath.Dir(old), clean)
	if target == old {
		return old, nil
	}
	if _, err := os.Lstat(target); err == nil {
		return "", fmt.Errorf("%s already exists", clean)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return "", err
	}
	return target, os.Rename(old, target)
}

// moveToTrash follows the freedesktop.org trash spec (~/.local/share/Trash).
func moveToTrash(path string) error {
	dataHome := os.Getenv("XDG_DATA_HOME")
	if dataHome == "" {
		home, _ := os.UserHomeDir()
		dataHome = filepath.Join(home, ".local", "share")
	}
	trash := filepath.Join(dataHome, "Trash")
	filesDir, infoDir := filepath.Join(trash, "files"), filepath.Join(trash, "info")
	if err := os.MkdirAll(filesDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(infoDir, 0o700); err != nil {
		return err
	}
	base := filepath.Base(path)
	name := base
	var info *os.File
	for i := 1; ; i++ {
		f, err := os.OpenFile(filepath.Join(infoDir, name+".trashinfo"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err == nil {
			info = f
			break
		}
		if !errors.Is(err, os.ErrExist) || i > 1000 {
			return err
		}
		ext := filepath.Ext(base)
		name = fmt.Sprintf("%s.%d%s", strings.TrimSuffix(base, ext), i, ext)
	}
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	fmt.Fprintf(info, "[Trash Info]\nPath=%s\nDeletionDate=%s\n", strings.Join(segs, "/"), time.Now().Format("2006-01-02T15:04:05"))
	info.Close()
	dest := filepath.Join(filesDir, name)
	err := os.Rename(path, dest)
	if errors.Is(err, syscall.EXDEV) {
		// different filesystem: copy, then remove the original
		if err = copyTree(path, dest); err == nil {
			err = os.RemoveAll(path)
		} else {
			os.RemoveAll(dest)
		}
	}
	if err != nil {
		os.Remove(filepath.Join(infoDir, name+".trashinfo"))
		return err
	}
	return nil
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		switch {
		case d.IsDir():
			return os.MkdirAll(target, info.Mode().Perm()|0o700)
		case d.Type()&os.ModeSymlink != 0:
			link, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(link, target)
		default:
			in, err := os.Open(p)
			if err != nil {
				return err
			}
			defer in.Close()
			out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, info.Mode().Perm())
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, in); err != nil {
				out.Close()
				return err
			}
			return out.Close()
		}
	})
}
