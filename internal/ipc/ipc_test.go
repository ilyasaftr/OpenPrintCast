package ipc

import (
	"bufio"
	"strings"
	"testing"
)

func TestAuthorizeIPC(t *testing.T) {
	admin := ClientInfo{Admin: true, Known: true}
	user := ClientInfo{Admin: false, Known: true}
	unknown := ClientInfo{}
	for _, method := range []string{"status", "printers", "jobs", "config.get", "jobs.cancel", "events"} {
		if err := Authorize(method, unknown); err != nil {
			t.Errorf("%s must be open to any local user: %v", method, err)
		}
	}
	for _, method := range []string{"pause", "resume", "printers.share", "printers.set",
		"printers.rescan", "config.set", "config.set_key", "jobs.clear_finished"} {
		if err := Authorize(method, admin); err != nil {
			t.Errorf("%s must allow admin: %v", method, err)
		}
		if err := Authorize(method, user); err == nil {
			t.Errorf("%s must refuse non-admin", method)
		}
		if err := Authorize(method, unknown); err == nil {
			t.Errorf("%s must fail closed when client is unknown", method)
		}
	}
	// The one-shot legacy import is for the unelevated original user,
	// but only from an identified local client; the engine's pending
	// gate does the rest.
	if err := Authorize("config.import_legacy", user); err != nil {
		t.Errorf("import_legacy must allow identified non-admin: %v", err)
	}
	if err := Authorize("config.import_legacy", unknown); err == nil {
		t.Error("import_legacy must fail closed when client is unknown")
	}
}

func TestReadLineCapsUnboundedLine(t *testing.T) {
	reader := bufio.NewReader(strings.NewReader(strings.Repeat("x", maxLineBytes+1)))
	if _, err := readLine(reader); err == nil {
		t.Fatal("oversized line accepted")
	}
	reader = bufio.NewReader(strings.NewReader("{\"v\":1}\nnext\n"))
	line, err := readLine(reader)
	if err != nil || string(line) != "{\"v\":1}\n" {
		t.Fatalf("normal line = %q, %v", line, err)
	}
}
