//go:build windows

package ipc

import (
	"net"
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
// read/write to authenticated users (view status, cancel jobs). Whether
// a mutating call is allowed is decided per-request by Authorize
// using the client token, not by the pipe ACL alone.
const PipeSDDL = "D:P(A;;GA;;;SY)(A;;GA;;;BA)(A;;GRGW;;;AU)"

// Listen creates the named pipe server.
func Listen() (net.Listener, error) {
	return winio.ListenPipe(PipeName, &winio.PipeConfig{
		SecurityDescriptor: PipeSDDL,
		MessageMode:        false,
		InputBufferSize:    64 * 1024,
		OutputBufferSize:   64 * 1024,
	})
}

// dialConn connects to the engine's named pipe.
func dialConn(timeout time.Duration) (net.Conn, error) {
	return winio.DialPipe(PipeName, &timeout)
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
