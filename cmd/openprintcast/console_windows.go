//go:build windows

package main

import (
	"os"

	"golang.org/x/sys/windows"
)

// attachConsole makes CLI output visible when the GUI-subsystem exe is
// launched from a terminal: it attaches to the parent console and
// reopens the standard streams on it. Streams that are already valid —
// redirected to a file or piped — are left untouched, so redirection
// keeps working exactly as the shell set it up.
func attachConsole() {
	// ATTACH_PARENT_PROCESS is ^uint32(0); x/sys/windows has no constant.
	const attachParentProcess = ^uint32(0)
	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	attach := kernel32.NewProc("AttachConsole")
	if r, _, _ := attach.Call(uintptr(attachParentProcess)); r == 0 {
		return // no parent console (double-clicked, service, redirected)
	}
	reopen := func(file **os.File, name string, flag int) {
		if stdHandleValid(*file) {
			return
		}
		if f, err := os.OpenFile(name, flag, 0); err == nil {
			*file = f
		}
	}
	reopen(&os.Stdin, "CONIN$", os.O_RDONLY)
	reopen(&os.Stdout, "CONOUT$", os.O_WRONLY)
	reopen(&os.Stderr, "CONOUT$", os.O_WRONLY)
}

// stdHandleValid reports whether f is a usable handle. A GUI-subsystem
// process started from a terminal inherits invalid standard handles;
// one started with redirection inherits the file or pipe.
func stdHandleValid(f *os.File) bool {
	if f == nil {
		return false
	}
	_, err := f.Stat()
	return err == nil
}
