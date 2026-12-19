package engine

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/ipc"
	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

func testEngineWithPrinter(t *testing.T, paths Paths) *Engine {
	t.Helper()
	return New(Options{
		Paths: paths, Host: "TESTPC",
		Backend: descriptorBackend{descriptors: []winspool.PrinterDescriptor{
			{Name: "Office Laser", DriverName: "LaserDrv", PortName: "USB001", IsDefault: true},
		}},
	})
}

func ipcErrorCode(t *testing.T, err error) string {
	t.Helper()
	var ipcErr *ipc.Error
	if !errors.As(err, &ipcErr) {
		t.Fatalf("error = %v, want ipc.Error", err)
	}
	return ipcErr.Code
}

// A disable whose erasure failed must be retryable by repeating the
// same explicit disable, even though the setting already saved off.
func TestHistoryDisableRetriesErasureWhenAlreadyDisabled(t *testing.T) {
	eng := testEngineWithPrinter(t, testDataPaths(t))
	store := &fakeHistoryStore{clearErr: errFakeClear}
	eng.history = NewHistoryRecorder(store, eng.cfg.KeepJobHistory)
	off := false

	// First disable: setting saves off, erasure fails.
	err := eng.ApplyConfigPatch(ipc.ConfigPatch{KeepJobHistory: &off})
	if code := ipcErrorCode(t, err); code != "history_clear_failed" {
		t.Fatalf("first disable code = %q, want history_clear_failed", code)
	}
	if eng.cfg.KeepJobHistory {
		t.Fatal("setting should be off after the first disable")
	}
	if store.clears != 1 {
		t.Fatalf("clears = %d, want 1", store.clears)
	}

	// Repeated disable while still failing: erasure is retried and
	// the failure is reported again, not swallowed as success.
	err = eng.ApplyConfigPatch(ipc.ConfigPatch{KeepJobHistory: &off})
	if code := ipcErrorCode(t, err); code != "history_clear_failed" {
		t.Fatalf("repeated disable code = %q, want history_clear_failed", code)
	}
	if store.clears != 2 {
		t.Fatalf("clears = %d, want 2 (erasure retried)", store.clears)
	}

	// Once the file is removable the same request succeeds, and
	// repeating it with the file absent stays a safe success.
	store.clearErr = nil
	if err := eng.ApplyConfigPatch(ipc.ConfigPatch{KeepJobHistory: &off}); err != nil {
		t.Fatalf("retry after recovery: %v", err)
	}
	if err := eng.ApplyConfigPatch(ipc.ConfigPatch{KeepJobHistory: &off}); err != nil {
		t.Fatalf("repeated successful disable: %v", err)
	}
	if store.clears != 4 {
		t.Fatalf("clears = %d, want 4", store.clears)
	}
}

// unwritablePaths points the config under a regular file, so every
// save fails while the engine otherwise works.
func unwritablePaths(t *testing.T) Paths {
	t.Helper()
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	return Paths{
		Config:  filepath.Join(blocker, ConfigFileName),
		LogDir:  dir,
		History: filepath.Join(dir, "jobs.jsonl"),
	}
}

// Mutations that cannot persist must say so instead of reporting
// success for a change that reverts on restart. The live state still
// changes; the error is the partial-result report.
func TestPersistenceFailuresReachMutationCallers(t *testing.T) {
	eng := testEngineWithPrinter(t, unwritablePaths(t))

	err := eng.SetPrinterShared("Office Laser", false)
	if code := ipcErrorCode(t, err); code != "persist_failed" {
		t.Fatalf("SetPrinterShared code = %q, want persist_failed", code)
	}
	if eng.printers[0].Enabled {
		t.Error("live state should still reflect the applied change")
	}

	err = eng.ApplyPrinterEntries([]core.PrinterEntry{{WindowsName: "Office Laser", Enabled: true}})
	if code := ipcErrorCode(t, err); code != "persist_failed" {
		t.Fatalf("ApplyPrinterEntries code = %q, want persist_failed", code)
	}

	dpi := 300
	err = eng.ApplyConfigPatch(ipc.ConfigPatch{MaxRenderDPI: &dpi})
	if code := ipcErrorCode(t, err); code != "persist_failed" {
		t.Fatalf("ApplyConfigPatch code = %q, want persist_failed", code)
	}
	if eng.cfg.MaxRenderDPI != 300 {
		t.Error("live config should still reflect the applied change")
	}

	printers, err := eng.Rescan()
	if code := ipcErrorCode(t, err); code != "persist_failed" {
		t.Fatalf("Rescan code = %q, want persist_failed", code)
	}
	if len(printers) != 1 {
		t.Errorf("rescan printers = %+v, want the discovered printer alongside the error", printers)
	}

	// The IPC surface propagates the same failure instead of
	// returning a success snapshot.
	for _, call := range []struct {
		method string
		params string
	}{
		{"printers.share", `{"name":"Office Laser"}`},
		{"printers.set", `{"printers":[{"windows_name":"Office Laser","enabled":true}]}`},
		{"printers.rescan", ``},
		{"config.set", `{"max_render_dpi":300}`},
		{"config.set_key", `{"key":"max_render_dpi","value":"300"}`},
	} {
		_, err := eng.Call(call.method, []byte(call.params))
		if code := ipcErrorCode(t, err); code != "persist_failed" {
			t.Errorf("Call(%s) code = %q, want persist_failed", call.method, code)
		}
	}
}

func TestPersistenceSuccessStillReportsSuccess(t *testing.T) {
	eng := testEngineWithPrinter(t, testDataPaths(t))
	if err := eng.SetPrinterShared("Office Laser", false); err != nil {
		t.Fatal(err)
	}
	if err := eng.ApplyPrinterEntries([]core.PrinterEntry{{WindowsName: "Office Laser", Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	dpi := 300
	if err := eng.ApplyConfigPatch(ipc.ConfigPatch{MaxRenderDPI: &dpi}); err != nil {
		t.Fatal(err)
	}
	if _, err := eng.Rescan(); err != nil {
		t.Fatal(err)
	}
}

// Clear Finished and its Undo over the IPC protocol preserve job
// positions: the receipt carries predecessors, so [f1 p1 f2] comes
// back in that order, not [f1 f2 p1].
func TestClearAndReinstateOverIPCProtocolPreserveOrder(t *testing.T) {
	eng := testEngineWithPrinter(t, testDataPaths(t))
	jobs := eng.shared.Jobs
	jobs.Push(core.JobEntry{ID: "f1", Status: core.JobCompleted})
	jobs.Push(core.JobEntry{ID: "p1", Status: core.JobPrinting})
	jobs.Push(core.JobEntry{ID: "f2", Status: core.JobFailed})

	result, err := eng.Call("jobs.clear_finished", nil)
	if err != nil {
		t.Fatal(err)
	}
	receipt := result.(map[string]any)["jobs"].([]core.ClearedJob)
	if len(receipt) != 2 || receipt[1].After != "p1" {
		t.Fatalf("receipt = %+v", receipt)
	}
	if got := jobs.List(); len(got) != 1 || got[0].ID != "p1" {
		t.Fatalf("after clear: %v", got)
	}

	params := []byte(`{"jobs":[{"entry":{"id":"f1","status":"completed"}},` +
		`{"entry":{"id":"f2","status":"failed"},"after":"p1"}]}`)
	result, err = eng.Call("jobs.reinstate", params)
	if err != nil {
		t.Fatal(err)
	}
	if restored := result.(map[string]any)["restored"].(int); restored != 2 {
		t.Fatalf("restored = %d, want 2", restored)
	}
	got := jobs.List()
	if len(got) != 3 || got[0].ID != "f1" || got[1].ID != "p1" || got[2].ID != "f2" {
		t.Fatalf("order = %v, want f1 p1 f2", got)
	}
}
