package main

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Clipboard talks to the system clipboard via wl-clipboard or xclip/xsel,
// falling back to OSC 52 (copy only) and an in-memory copy.
type Clipboard struct {
	internal string
	osc52    func(data []byte) // set by the app: screen.SetClipboard
}

func have(cmd string) bool {
	_, err := exec.LookPath(cmd)
	return err == nil
}

func (c *Clipboard) copyCmd() []string {
	switch {
	case os.Getenv("WAYLAND_DISPLAY") != "" && have("wl-copy"):
		return []string{"wl-copy"}
	case os.Getenv("DISPLAY") != "" && have("xclip"):
		return []string{"xclip", "-selection", "clipboard", "-in"}
	case os.Getenv("DISPLAY") != "" && have("xsel"):
		return []string{"xsel", "--clipboard", "--input"}
	}
	return nil
}

func (c *Clipboard) pasteCmd() []string {
	switch {
	case os.Getenv("WAYLAND_DISPLAY") != "" && have("wl-paste"):
		return []string{"wl-paste", "--no-newline"}
	case os.Getenv("DISPLAY") != "" && have("xclip"):
		return []string{"xclip", "-selection", "clipboard", "-out"}
	case os.Getenv("DISPLAY") != "" && have("xsel"):
		return []string{"xsel", "--clipboard", "--output"}
	}
	return nil
}

func (c *Clipboard) Copy(text string) {
	c.internal = text
	if args := c.copyCmd(); args != nil {
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Stdin = strings.NewReader(text)
		// wl-copy forks a daemon that keeps serving the selection; don't wait on it forever.
		if err := cmd.Start(); err == nil {
			done := make(chan struct{})
			go func() { cmd.Wait(); close(done) }()
			select {
			case <-done:
			case <-time.After(time.Second):
			}
			return
		}
	}
	if c.osc52 != nil {
		c.osc52([]byte(text))
	}
}

func (c *Clipboard) Paste() string {
	if args := c.pasteCmd(); args != nil {
		var out bytes.Buffer
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Stdout = &out
		if err := runWithTimeout(cmd, time.Second); err == nil {
			return strings.ReplaceAll(out.String(), "\r\n", "\n")
		}
	}
	return c.internal
}

func runWithTimeout(cmd *exec.Cmd, d time.Duration) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		return err
	case <-time.After(d):
		cmd.Process.Kill()
		return <-done
	}
}
