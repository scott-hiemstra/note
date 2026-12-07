// note is a terminal notes editor: a file list on the left, an autosaving
// editor on the right, JSON/XML/YAML formatting, highlighting and vi keys.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

// version is set at build time (-ldflags "-X main.version=...").
var version = "dev"

func main() {
	showVersion := flag.Bool("version", false, "print the version and exit")
	vi := flag.Bool("vi", false, "start in vi mode (saved to settings)")
	noVi := flag.Bool("novi", false, "turn vi mode off (saved to settings)")
	dirFlag := flag.String("dir", "", "notes folder (default from settings, normally ~/Notes)")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "usage: note [--dir DIR] [--vi|--novi] [--version] [file]\n\n")
		flag.PrintDefaults()
		fmt.Fprintf(os.Stderr, "\nSettings: %s\n", configPath())
	}
	flag.Parse()
	if *showVersion {
		fmt.Println("note", version)
		return
	}

	cfg, err := LoadConfig()
	if err != nil {
		fmt.Fprintf(os.Stderr, "note: settings file problem (%v); using defaults\n", err)
	}
	if *vi || *noVi {
		cfg.ViMode = *vi
		cfg.Save()
	}
	dir := cfg.NotesDir
	if *dirFlag != "" {
		dir = *dirFlag
	}
	dir, err = filepath.Abs(ExpandHome(dir))
	if err != nil {
		fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		fatal(err)
	}

	var openPath string
	if flag.NArg() > 0 {
		p := flag.Arg(0)
		if !filepath.IsAbs(p) {
			if _, err := os.Stat(p); err != nil {
				p = filepath.Join(dir, p) // "note todo.txt" means ~/Notes/todo.txt
			}
		}
		openPath, _ = filepath.Abs(p)
		if _, err := os.Stat(openPath); os.IsNotExist(err) {
			if openPath, err = createNote(filepath.Dir(openPath), filepath.Base(openPath), cfg.DefaultExtension); err != nil {
				fatal(err)
			}
		}
	}

	app, err := NewApp(cfg, dir)
	if err != nil {
		fatal(err)
	}
	if err := app.Run(openPath); err != nil {
		fatal(err)
	}
}

func fatal(err error) {
	fmt.Fprintln(os.Stderr, "note:", err)
	os.Exit(1)
}
