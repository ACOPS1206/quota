//go:build windows

package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

var kernel = syscall.NewLazyDLL("kernel32.dll")
var getMode = kernel.NewProc("GetConsoleMode")
var setMode = kernel.NewProc("SetConsoleMode")
var getInfo = kernel.NewProc("GetConsoleScreenBufferInfo")
var lockProc = kernel.NewProc("LockFileEx")
var unlockProc = kernel.NewProc("UnlockFileEx")
var getCP = kernel.NewProc("GetConsoleCP")
var getOutputCP = kernel.NewProc("GetConsoleOutputCP")
var setCP = kernel.NewProc("SetConsoleCP")
var setOutputCP = kernel.NewProc("SetConsoleOutputCP")

type coord struct{ X, Y int16 }
type rect struct{ Left, Top, Right, Bottom int16 }
type consoleInfo struct {
	Size, Cursor coord
	Attributes   uint16
	Window       rect
	Max          coord
}
type terminal struct {
	in, out                      *os.File
	inMode, outMode, inCP, outCP uint32
}

func mode(f *os.File) (uint32, error) {
	var m uint32
	r, _, e := getMode.Call(f.Fd(), uintptr(unsafe.Pointer(&m)))
	if r == 0 {
		return 0, e
	}
	return m, nil
}
func changeMode(f *os.File, m uint32) error {
	r, _, e := setMode.Call(f.Fd(), uintptr(m))
	if r == 0 {
		return e
	}
	return nil
}
func openTerminal() (*terminal, error) {
	in, e := os.OpenFile("CONIN$", os.O_RDWR, 0)
	if e != nil {
		return nil, e
	}
	out, e := os.OpenFile("CONOUT$", os.O_RDWR, 0)
	if e != nil {
		in.Close()
		return nil, e
	}
	im, e := mode(in)
	if e != nil {
		in.Close()
		out.Close()
		return nil, e
	}
	om, e := mode(out)
	if e != nil {
		in.Close()
		out.Close()
		return nil, e
	}
	ic, _, _ := getCP.Call()
	oc, _, _ := getOutputCP.Call()
	t := &terminal{in, out, im, om, uint32(ic), uint32(oc)}
	// VT input, disable line/echo/processed input, quick edit and mouse/window events.
	if e = changeMode(in, (im&^(0x0001|0x0002|0x0004|0x0008|0x0010|0x0040))|0x0080|0x0200); e != nil {
		t.Close()
		return nil, e
	}
	// Processed output and VT sequences; existing wrapping remains intact.
	if e = changeMode(out, om|0x0001|0x0004); e != nil {
		t.Close()
		return nil, e
	}
	setCP.Call(65001)
	setOutputCP.Call(65001)
	return t, nil
}
func (t *terminal) Read(b []byte) (int, error)  { return t.in.Read(b) }
func (t *terminal) Write(b []byte) (int, error) { return t.out.Write(b) }
func (t *terminal) Close() error {
	_ = changeMode(t.in, t.inMode)
	_ = changeMode(t.out, t.outMode)
	if t.inCP != 0 {
		setCP.Call(uintptr(t.inCP))
	}
	if t.outCP != 0 {
		setOutputCP.Call(uintptr(t.outCP))
	}
	_ = t.in.Close()
	return t.out.Close()
}
func (t *terminal) Size() (int, int) {
	var i consoleInfo
	r, _, _ := getInfo.Call(t.out.Fd(), uintptr(unsafe.Pointer(&i)))
	if r != 0 {
		w, h := int(i.Window.Right-i.Window.Left)+1, int(i.Window.Bottom-i.Window.Top)+1
		if w > 0 && h > 0 {
			return w, h
		}
	}
	return 100, 30
}
func platformSignals() []os.Signal { return []os.Signal{os.Interrupt} }
func lockFile(f *os.File) (func(), error) {
	var ov syscall.Overlapped
	r, _, e := lockProc.Call(f.Fd(), 2, 0, 1, 0, uintptr(unsafe.Pointer(&ov)))
	if r == 0 {
		return nil, e
	}
	return func() { unlockProc.Call(f.Fd(), 0, 1, 0, uintptr(unsafe.Pointer(&ov))) }, nil
}
func providerCommand(ctx context.Context, name string, args ...string) *exec.Cmd {
	path, e := exec.LookPath(name)
	if e != nil {
		return exec.CommandContext(ctx, name, args...)
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != ".cmd" && ext != ".bat" {
		return exec.CommandContext(ctx, path, args...)
	}
	// Only internally defined CLI commands/arguments; no user input through cmd.exe.
	// Fail closed on shell expansion characters in wrapper paths.
	if strings.ContainsAny(path, "%!\"\r\n") {
		return exec.CommandContext(ctx, path, args...)
	}
	for _, a := range args {
		if strings.ContainsAny(a, " %!\"&|<>^()\r\n") {
			return exec.CommandContext(ctx, path, args...)
		}
	}
	shell := filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe")
	c := exec.CommandContext(ctx, shell)
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: fmt.Sprintf(`"%s" /d /v:off /s /c ""%s" %s"`, shell, path, strings.Join(args, " "))}
	return c
}
