//go:build windows

package ipc

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unsafe"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

// PipeName is the named pipe the engine serves and clients dial.
// Named pipes are local-only and ACL'd by Windows, which is exactly the
// trust boundary the control channel needs.
const PipeName = `\\.\pipe\OpenPrintCast`

// PipeSDDL grants full access to SYSTEM and Administrators, and
// read/write to authenticated users (view status, cancel jobs), and
// denies network logons so the pipe stays a local-only channel even
// though authenticated users would otherwise include remote SMB
// sessions. Whether a mutating call is allowed is decided per-request
// by Authorize using the client token, not by the pipe ACL alone.
const PipeSDDL = "D:P(D;;GA;;;NU)(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;AU)"

// Listen creates the named pipe server.
func Listen() (net.Listener, error) {
	return winio.ListenPipe(PipeName, &winio.PipeConfig{
		SecurityDescriptor: PipeSDDL,
		MessageMode:        false,
		InputBufferSize:    64 * 1024,
		OutputBufferSize:   64 * 1024,
	})
}

// dialConn connects to the engine's named pipe and verifies the
// server process before trusting it. The pipe name is fixed, so any
// local user could squat it before the service starts and pose as the
// engine; the ACL on our own pipe does not prevent that. A server is
// trusted when it is this same executable (headless engine, or the
// installed tray talking to the installed service), an OpenPrintCast
// executable under Program Files (a standalone CLI talking to the
// installed service), or a process running as SYSTEM or the service
// account. Anything else is refused.
func dialConn(timeout time.Duration) (net.Conn, error) {
	conn, err := winio.DialPipe(PipeName, &timeout)
	if err != nil {
		return nil, err
	}
	if err := verifyPipeServer(conn); err != nil {
		conn.Close()
		return nil, err
	}
	return conn, nil
}

var (
	procGetNamedPipeServerProcessID = windows.NewLazySystemDLL("kernel32.dll").
					NewProc("GetNamedPipeServerProcessId")
	procQueryFullProcessImageName = windows.NewLazySystemDLL("kernel32.dll").
					NewProc("QueryFullProcessImageNameW")
)

func verifyPipeServer(conn net.Conn) error {
	file, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		return fmt.Errorf("ipc pipe server cannot be verified")
	}
	var pid uint32
	r1, _, _ := procGetNamedPipeServerProcessID.Call(
		file.Fd(), uintptr(unsafe.Pointer(&pid)))
	if r1 == 0 || pid == 0 {
		return fmt.Errorf("ipc pipe server cannot be verified")
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return fmt.Errorf("ipc pipe server cannot be verified: %w", err)
	}
	defer windows.CloseHandle(process)
	image, err := processImagePath(process)
	if err != nil {
		return fmt.Errorf("ipc pipe server cannot be verified: %w", err)
	}
	if self, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(self); err == nil {
			self = real
		}
		if strings.EqualFold(filepath.Clean(image), filepath.Clean(self)) {
			return nil
		}
	}
	if strings.EqualFold(filepath.Base(image), "OpenPrintCast.exe") {
		for _, env := range []string{"ProgramFiles", "ProgramW6432", "ProgramFiles(x86)"} {
			if dir := os.Getenv(env); dir != "" &&
				strings.HasPrefix(strings.ToLower(filepath.Clean(image)),
					strings.ToLower(filepath.Clean(dir))+`\`) {
				return nil
			}
		}
	}
	if serverRunsAsService(process) {
		return nil
	}
	return fmt.Errorf("ipc pipe is served by an unexpected process (%s); refusing to trust it", image)
}

func processImagePath(process windows.Handle) (string, error) {
	buf := make([]uint16, 32768)
	size := uint32(len(buf))
	r1, _, err := procQueryFullProcessImageName.Call(
		uintptr(process), 0,
		uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)))
	if r1 == 0 {
		return "", err
	}
	return windows.UTF16ToString(buf[:size]), nil
}

// serverRunsAsService reports whether the pipe server process runs as
// SYSTEM or the OpenPrintCast virtual service account.
func serverRunsAsService(process windows.Handle) bool {
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return false
	}
	defer token.Close()
	user, err := token.GetTokenUser()
	if err != nil {
		return false
	}
	if user.User.Sid.String() == "S-1-5-18" { // SYSTEM
		return true
	}
	sid, _, _, err := windows.LookupSID("", `NT SERVICE\OpenPrintCast`)
	return err == nil && user.User.Sid.Equals(sid)
}

var procGetNamedPipeClientProcessID = windows.NewLazySystemDLL("kernel32.dll").
	NewProc("GetNamedPipeClientProcessId")

// IdentifyClient reports whether the process on the other end of the
// pipe runs with an administrator token. It resolves the client PID from
// the pipe handle, opens that process's token, and checks elevation or
// membership in the built-in Administrators group.
//
// This is best-effort by design and cannot be verified without a Windows
// machine: any failure reports Known=false, and Authorize then
// refuses mutating calls (fail closed) rather than guessing. Read and
// cancel calls never depend on it.
func IdentifyClient(conn net.Conn) ClientInfo {
	unknown := ClientInfo{}
	file, ok := conn.(interface{ Fd() uintptr })
	if !ok {
		return unknown
	}
	var pid uint32
	r1, _, _ := procGetNamedPipeClientProcessID.Call(
		file.Fd(), uintptr(unsafe.Pointer(&pid)))
	if r1 == 0 || pid == 0 {
		return unknown
	}
	process, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return unknown
	}
	defer windows.CloseHandle(process)
	var token windows.Token
	if err := windows.OpenProcessToken(process, windows.TOKEN_QUERY, &token); err != nil {
		return unknown
	}
	defer token.Close()
	if token.IsElevated() {
		return ClientInfo{Admin: true, Known: true}
	}
	admins, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return unknown
	}
	member, err := token.IsMember(admins)
	if err != nil {
		return unknown
	}
	// A non-elevated token of an admin user still lists Administrators
	// as a deny-only group; IsMember reports false for those, which is
	// the intent: mutations need an elevated process.
	return ClientInfo{Admin: member, Known: true}
}
