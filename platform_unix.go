//go:build linux || darwin

package main

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

type terminal struct {
	*os.File
	old string
}

func openTerminal() (*terminal, error) {
	f, e := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if e != nil {
		return nil, e
	}
	old, e := stty(f, "-g")
	if e != nil {
		f.Close()
		return nil, e
	}
	if _, e = stty(f, "raw", "-echo"); e != nil {
		stty(f, old)
		f.Close()
		return nil, e
	}
	return &terminal{f, old}, nil
}
func (t *terminal) Close() error     { _, _ = stty(t.File, t.old); return t.File.Close() }
func (t *terminal) Size() (int, int) { return size(t.File) }
func platformSignals() []os.Signal   { return []os.Signal{os.Interrupt, syscall.SIGTERM, syscall.SIGHUP} }
func lockFile(f *os.File) (func(), error) {
	if e := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); e != nil {
		return nil, e
	}
	return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }, nil
}
func providerCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	return exec.CommandContext(ctx, name, args...)
}
func stty(tty *os.File, args ...string) (string, error) {
	cmd := exec.Command("stty", args...)
	cmd.Stdin = tty
	b, e := cmd.Output()
	return strings.TrimSpace(string(b)), e
}
func size(tty *os.File) (int, int) {
	s, e := stty(tty, "size")
	if e == nil {
		f := strings.Fields(s)
		if len(f) == 2 {
			h, _ := strconv.Atoi(f[0])
			w, _ := strconv.Atoi(f[1])
			if h > 0 && w > 0 {
				return w, h
			}
		}
	}
	return 100, 30
}
