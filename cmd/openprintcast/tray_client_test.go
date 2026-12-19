package main

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// A typed nil *ipcClient must never be stored in the tray's IPC
// interface: it would pass nil checks and panic on the first poll,
// exactly when startup could not reach the engine.
func TestTypedNilClientIsDisconnectedNotAPanic(t *testing.T) {
	var typedNil *ipcClient
	app := newClientBridgeApp(&fakeLogControl{}, &fakeStore{}, core.DefaultConfig(), ipcStatus{}, typedNil)
	if app.client.current() != nil || app.clientConnected() {
		t.Fatal("typed nil client was stored as a live connection")
	}
	if err := app.client.Call("status", nil, nil); err == nil {
		t.Fatal("call on a disconnected tray succeeded")
	}
	tc := &trayClient{}
	tc.replace(typedNil)
	if tc.current() != nil || tc.connected.Load() {
		t.Fatal("replace stored a typed nil")
	}
}

// Applying a snapshot must not request another snapshot: publication is
// separated from the refresh request, or a connected tray refreshes in
// an unbounded cycle. A local edit still nudges for a fresh snapshot.
func TestApplyingSnapshotDoesNotRequestAnother(t *testing.T) {
	app := newTestApp(t)
	app.printerCompat = newCompatibilityMonitor(nil, nil, nil)
	nudges := 0
	app.printerCompat.onNudge = func() { nudges++ }

	app.applyServiceSnapshot(ipcStatus{Config: app.cfg})
	if nudges != 0 {
		t.Fatalf("applying a snapshot requested %d refreshes", nudges)
	}
	app.publishPrinters()
	if nudges != 1 {
		t.Fatalf("a local edit nudged %d times, want 1", nudges)
	}
}

// Two refreshes failing on the same dead connection must not close
// each other's recovery: only the failed client is replaced, and a
// fresh client that lost the race is the caller's to close.
func TestReplaceIfCurrentOnlyReplacesTheFailedClient(t *testing.T) {
	dead := &fakeEngine{}
	recovery := &fakeEngine{}
	late := &fakeEngine{}
	tc := &trayClient{ipc: dead}
	tc.connected.Store(true)

	if !tc.replaceIfCurrent(dead, recovery) {
		t.Fatal("first recovery did not replace the failed client")
	}
	if tc.replaceIfCurrent(dead, late) {
		t.Fatal("second recovery replaced the live connection")
	}
	if tc.current() != ipcCaller(recovery) {
		t.Fatal("the live recovery connection was displaced")
	}
}

// A snapshot that started before an acknowledged change must not
// overwrite it when it lands; the next fresh snapshot reconciles.
func TestStaleSnapshotDoesNotOverwriteAcknowledgedChange(t *testing.T) {
	app := newTestApp(t)
	stamp := app.nextRefreshStamp() // poll starts, reads Paused=false
	app.paused = true               // Pause succeeds and is acknowledged
	app.shared.SetPaused(true)
	app.markMutationAcked()

	app.applySnapshotIfCurrent(stamp, ipcStatus{Config: app.cfg, Paused: false})
	if !app.paused || !app.shared.IsPaused() {
		t.Fatal("stale snapshot overwrote the acknowledged pause")
	}

	fresh := app.nextRefreshStamp()
	app.applySnapshotIfCurrent(fresh, ipcStatus{Config: app.cfg, Paused: true})
	if !app.paused {
		t.Fatal("fresh snapshot was not applied")
	}
	// An older response landing after a newer one is dropped too.
	app.applySnapshotIfCurrent(stamp, ipcStatus{Config: app.cfg, Paused: false})
	if !app.paused {
		t.Fatal("older snapshot overwrote a newer one")
	}
}

// The snapshot's verbose logging setting reaches the tray logger, not
// just the switch: a CLI change (or a rejected tray edit) reconciles.
func TestSnapshotReconcilesVerboseLogging(t *testing.T) {
	app := newTestApp(t)
	logs := app.logs.(*fakeLogControl)
	cfg := app.cfg
	cfg.VerboseLogging = true
	app.applyServiceSnapshot(ipcStatus{Config: cfg})
	calls := logs.calls()
	if len(calls) == 0 || !calls[len(calls)-1] {
		t.Fatalf("tray logger verbose calls = %v, want last true", calls)
	}
}

// A scan failure warning clears when a later snapshot succeeds: the
// list rendering beside the warning is proof it is readable again.
func TestScanFailureClearsOnSuccessfulSnapshot(t *testing.T) {
	app := newTestApp(t)
	now := time.Now()
	if !app.scanState().Begin(now) {
		t.Fatal("scan did not begin")
	}
	app.finishScan(nil, errScanForTest{})
	app.scanState().Advance(now.Add(scanMinBusy))
	if st := app.scanState().Status(); !st.Failed || st.Text != scanFailedText {
		t.Fatalf("scan status = %+v, want the failure shown", st)
	}
	if len(app.printers) != 2 {
		t.Fatal("a failed scan dropped the stale list it should keep")
	}

	app.applyServiceSnapshot(ipcStatus{Config: app.cfg})
	if st := app.scanState().Status(); st.Failed || st.Text != "" {
		t.Fatalf("scan status after a successful snapshot = %+v, want cleared", st)
	}
}

type errScanForTest struct{}

func (errScanForTest) Error() string { return "unauthorized: needs administrator rights" }

// Settings opens on General at app start whatever section was stored;
// revealUpdates (Check for Updates) is the one exception.
func TestSettingsOpensOnGeneralAtStart(t *testing.T) {
	local := core.DefaultConfig()
	local.LastSettingsSection = sectionNetwork
	app := newClientBridgeApp(&fakeLogControl{}, &fakeStore{}, local, ipcStatus{}, nil)
	if app.settingsSection != sectionGeneral {
		t.Fatalf("settings section = %q, want General", app.settingsSection)
	}
	app.tab = tabSettings
	app.revealUpdates = true
	tt := ui.NewTester(app.view, 860, 620)
	if app.settingsSection != sectionUpdates || !tt.HasText("Updates") {
		t.Fatalf("revealUpdates landed on %q", app.settingsSection)
	}
}

// The overlay scrollbar must not paint over the "1 of 3 shared" header
// text or the printer cards: scrolling content reserves a gutter at
// its right edge, narrow and wide.
func TestPrintersPageReservesScrollbarGutter(t *testing.T) {
	for _, size := range [][2]int{{860, 620}, {640, 460}} {
		app := newTestApp(t)
		app.printers = append(app.printers,
			core.NewPrinterInfo("printer-brother", "Brother HL", "Brother HL (PC)", "", false))
		tt := ui.NewTester(app.view, size[0], size[1])
		limit := float32(size[0]) - pagePadding - scrollbarGutter + 0.5
		for _, text := range []string{"1 of 3 shared", "Destinations"} {
			r, ok := tt.Find(text)
			if !ok {
				t.Fatalf("%dx%d: %q not found; texts %q", size[0], size[1], text, tt.Texts())
			}
			if r.X+r.W > limit {
				t.Errorf("%dx%d: %q reaches %.0f, past the gutter limit %.0f", size[0], size[1], text, r.X+r.W, limit)
			}
		}
		if sw, ok := tt.Access("Share EPSON L3210 Series"); ok && sw.Bounds.X+sw.Bounds.W > limit {
			t.Errorf("%dx%d: share switch reaches %.0f, past the gutter limit %.0f",
				size[0], size[1], sw.Bounds.X+sw.Bounds.W, limit)
		}
	}
}

// Jobs and Settings reserve the same gutter for their scrollbars.
func TestJobsAndSettingsReserveScrollbarGutter(t *testing.T) {
	app := newTestApp(t)
	app.tab = tabJobs
	tt := ui.NewTester(app.view, 860, 620)
	limit := float32(860) - pagePadding - scrollbarGutter + 0.5
	if r, ok := tt.Find(colDetails); !ok || r.X+r.W > limit {
		t.Errorf("jobs Details header at %v (found %t), past the gutter limit %.0f", r, ok, limit)
	}

	app.tab = tabSettings
	app.settingsSection = sectionGeneral
	tt = ui.NewTester(app.view, 640, 460)
	limit = float32(640) - pagePadding - scrollbarGutter + 0.5
	if sw, ok := tt.Access(notifyOnFailureLabel); ok && sw.Bounds.X+sw.Bounds.W > limit {
		t.Errorf("settings switch reaches %.0f, past the gutter limit %.0f", sw.Bounds.X+sw.Bounds.W, limit)
	}
}

// A successful mutating call acknowledges the change against in-flight
// snapshots; a rejected one does not.
func TestClientCallAcknowledgesOnlyOnSuccess(t *testing.T) {
	app := newTestApp(t)
	stamp := app.nextRefreshStamp()
	if !app.clientCall("pause", nil) {
		t.Fatal("pause call failed")
	}
	app.paused = true
	app.applySnapshotIfCurrent(stamp, ipcStatus{Config: app.cfg, Paused: false})
	if !app.paused {
		t.Fatal("snapshot from before the acknowledged pause overwrote it")
	}

	app2 := newTestApp(t)
	fakeEngineOf(app2).err = &ipcError{Code: "unauthorized", Message: "needs admin"}
	stamp2 := app2.nextRefreshStamp()
	if app2.clientCall("pause", nil) {
		t.Fatal("unauthorized pause reported success")
	}
	app2.applySnapshotIfCurrent(stamp2, ipcStatus{Config: app2.cfg, Paused: true})
	if !app2.paused {
		t.Fatal("snapshot after a rejected change was wrongly dropped")
	}
}
