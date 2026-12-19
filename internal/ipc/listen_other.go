//go:build !windows

package ipc

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"time"
)

// SocketPath is the unix socket the engine serves off Windows. It
// lives in the temp dir, keyed by uid, so the tray, CLI and a headless
// engine of the same user find each other and other users do not.
func SocketPath() string {
	return filepath.Join(os.TempDir(),
		fmt.Sprintf("openprintcast-%d.sock", os.Getuid()))
}

// Listen creates the unix socket server, removing a stale socket
// left by a crashed engine. A live engine's socket refuses the probe
// dial check and is left alone: the bind then fails and the caller
// logs the conflict instead of stealing the channel.
func Listen() (net.Listener, error) {
	path := SocketPath()
	if conn, err := net.DialTimeout("unix", path, 200*time.Millisecond); err == nil {
		conn.Close()
		return nil, fmt.Errorf("ipc socket %s already served by another engine", path)
	}
	_ = os.Remove(path) // stale socket from a crashed engine, if any
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	// Owner-only: the socket is the authorization boundary off Windows.
	if err := os.Chmod(path, 0o600); err != nil {
		listener.Close()
		return nil, err
	}
	// No wrapper removing the path on close: net.UnixListener already
	// unlinks the socket file it created, and a second os.Remove here
	// races the next engine binding the same path — it can delete the
	// new socket file after the new bind succeeds.
	return listener, nil
}

// dialConn connects to the engine's unix socket.
func dialConn(timeout time.Duration) (net.Conn, error) {
	return net.DialTimeout("unix", SocketPath(), timeout)
}

// IdentifyClient off Windows: the socket is owner-only (0600), so
// whoever connected is the same user who runs the engine and may mutate.
// There is no separate admin concept to check.
func IdentifyClient(net.Conn) ClientInfo {
	return ClientInfo{Admin: true, Known: true}
}
