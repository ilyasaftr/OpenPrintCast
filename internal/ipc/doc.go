// Package ipc is the contract between the OpenPrintCast engine (the
// Windows service, or a headless debug process) and its clients: the
// tray management UI and the CLI. Wire format is newline-delimited
// JSON, versioned by ProtocolVersion. Windows transport is a named
// pipe with an ACL; other platforms use an owner-only unix socket.
package ipc
