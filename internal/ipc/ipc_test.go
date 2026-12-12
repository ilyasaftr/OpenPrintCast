package ipc

import "testing"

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
}
