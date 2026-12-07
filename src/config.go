package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Config holds user settings, stored in ~/.config/note/config.yaml.
type Config struct {
	NotesDir         string `yaml:"notes_dir"`
	DefaultExtension string `yaml:"default_extension"`
	ViMode           bool   `yaml:"vi_mode"`
	TabWidth         int    `yaml:"tab_width"`
	ExpandTabs       bool   `yaml:"expand_tabs"`
	FormatIndent     int    `yaml:"format_indent"`
	WordWrap         bool   `yaml:"word_wrap"`
	LineNumbers      bool   `yaml:"line_numbers"`
	AutosaveDelayMS  int    `yaml:"autosave_delay_ms"`
	Theme            string `yaml:"theme"`
	ShowHidden       bool   `yaml:"show_hidden"`
	SidebarWidth     int    `yaml:"sidebar_width"`

	path string
}

const configHeader = `# note — settings. Edit while note is closed; changes apply on next start.
# theme: any Chroma style, e.g. monokai, dracula, nord, onedark, github-dark,
#        solarized-dark, gruvbox, catppuccin-mocha (light terminals: github, vs).
`

func defaultConfig() *Config {
	return &Config{
		NotesDir:         "~/Notes",
		DefaultExtension: ".txt",
		TabWidth:         4,
		ExpandTabs:       true,
		FormatIndent:     4,
		WordWrap:         true,
		LineNumbers:      true,
		AutosaveDelayMS:  1500,
		Theme:            "monokai",
		SidebarWidth:     30,
	}
}

func configPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		dir = filepath.Join(os.Getenv("HOME"), ".config")
	}
	return filepath.Join(dir, "note", "config.yaml")
}

// LoadConfig reads the config file, creating it with defaults if missing.
func LoadConfig() (*Config, error) {
	c := defaultConfig()
	c.path = configPath()
	data, err := os.ReadFile(c.path)
	if os.IsNotExist(err) {
		return c, c.Save()
	}
	if err != nil {
		return c, err
	}
	if err := yaml.Unmarshal(data, c); err != nil {
		return defaultConfig(), err
	}
	c.normalize()
	return c, nil
}

func (c *Config) normalize() {
	d := defaultConfig()
	if c.TabWidth < 1 || c.TabWidth > 16 {
		c.TabWidth = d.TabWidth
	}
	if c.FormatIndent < 1 || c.FormatIndent > 16 {
		c.FormatIndent = d.FormatIndent
	}
	if c.AutosaveDelayMS < 200 {
		c.AutosaveDelayMS = d.AutosaveDelayMS
	}
	if c.SidebarWidth < 10 {
		c.SidebarWidth = d.SidebarWidth
	}
	if c.NotesDir == "" {
		c.NotesDir = d.NotesDir
	}
	if c.DefaultExtension != "" && !strings.HasPrefix(c.DefaultExtension, ".") {
		c.DefaultExtension = "." + c.DefaultExtension
	}
	if c.Theme == "" {
		c.Theme = d.Theme
	}
}

// Save writes the config back to disk.
func (c *Config) Save() error {
	if c.path == "" {
		c.path = configPath()
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return err
	}
	var buf bytes.Buffer
	buf.WriteString(configHeader)
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		return err
	}
	enc.Close()
	return atomicWrite(c.path, buf.Bytes(), 0o644)
}

// ExpandHome turns a leading ~ into the home directory.
func ExpandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		return filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	return p
}

// IndentUnit is what Tab inserts.
func (c *Config) IndentUnit() string {
	if c.ExpandTabs {
		return strings.Repeat(" ", c.TabWidth)
	}
	return "\t"
}
