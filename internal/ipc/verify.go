package ipc

import (
	"fmt"
	"path"
	"strings"
)

// pipeServerFacts is everything verification learned about the process
// serving the pipe. Any field may be missing: a non-elevated client
// cannot open the service process (Session 0, virtual service account),
// so image is empty and imageErr is set in the normal installed case,
// while the service PID from the SCM is still readable.
type pipeServerFacts struct {
	pid           uint32 // pipe server PID from the pipe handle
	servicePID    uint32 // OpenPrintCast service PID from the SCM, 0 if unknown
	image         string // server executable path, "" if unreadable
	imageErr      error  // why image is unreadable, if it is
	self          string // this process's executable path
	programDirs   []string
	runsAsService bool // server token is SYSTEM or the service account
}

// decidePipeServerTrust is the pure trust decision. The SCM PID match
// is authoritative: only the real service process has that PID, and a
// squatter cannot fake it. Image checks cover a headless/dev engine
// where no service is installed. Access denied alone never trusts:
// without a PID or image match the server is refused, so squatting
// stays closed.
func decidePipeServerTrust(f pipeServerFacts) (bool, string) {
	if f.pid != 0 && f.servicePID != 0 && f.pid == f.servicePID {
		return true, "pipe server pid matches the OpenPrintCast service"
	}
	if f.image != "" {
		if f.self != "" && strings.EqualFold(cleanWinPath(f.image), cleanWinPath(f.self)) {
			return true, "pipe server is this executable"
		}
		if strings.EqualFold(path.Base(cleanWinPath(f.image)), "OpenPrintCast.exe") {
			for _, dir := range f.programDirs {
				if dir != "" && strings.HasPrefix(
					strings.ToLower(cleanWinPath(f.image)),
					strings.ToLower(cleanWinPath(dir))+`/`) {
					return true, "pipe server is OpenPrintCast under Program Files"
				}
			}
		}
	}
	if f.runsAsService {
		return true, "pipe server runs as SYSTEM or the service account"
	}
	reason := fmt.Sprintf("pipe server pid %d does not match service pid %d", f.pid, f.servicePID)
	if f.image != "" {
		reason += fmt.Sprintf(", unexpected executable %s", f.image)
	} else if f.imageErr != nil {
		reason += fmt.Sprintf(", executable unreadable: %v", f.imageErr)
	}
	return false, reason
}

// cleanWinPath normalizes a Windows path with forward slashes so the
// decision logic behaves the same in tests on any OS.
func cleanWinPath(p string) string {
	return path.Clean(strings.ReplaceAll(p, `\`, "/"))
}
