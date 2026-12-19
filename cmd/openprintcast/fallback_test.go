package main

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/engine"
	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

func TestProbeWithRetry(t *testing.T) {
	// Service answers on the third try: no fallback, two sleeps.
	calls, sleeps := 0, 0
	_, _, ok := probeWithRetry(func() (ipcStatus, *ipcClient, bool) {
		calls++
		return ipcStatus{Mode: "service"}, nil, calls == 3
	}, probeAttempts, func() { sleeps++ })
	if !ok || calls != 3 || sleeps != 2 {
		t.Errorf("late service: ok=%v calls=%d sleeps=%d", ok, calls, sleeps)
	}
	// Never answers: bounded attempts, then fallback decides.
	calls = 0
	_, _, ok = probeWithRetry(func() (ipcStatus, *ipcClient, bool) {
		calls++
		return ipcStatus{}, nil, false
	}, probeAttempts, func() {})
	if ok || calls != probeAttempts {
		t.Errorf("no service: ok=%v calls=%d", ok, calls)
	}
}

// testFallbackEngine is a standalone engine over temp paths and a
// stub spooler, not serving anything.
func testFallbackEngine(t *testing.T) *fallbackEngine {
	t.Helper()
	dir := t.TempDir()
	eng := engine.New(engine.Options{
		Paths: dataPaths{
			Config:  filepath.Join(dir, configFileName),
			LogDir:  dir,
			History: filepath.Join(dir, "jobs.jsonl"),
		},
		Backend: descriptorBackend{descriptors: []winspool.PrinterDescriptor{
			{Name: "Office Laser", DriverName: "LaserDrv", PortName: "USB001", IsDefault: true},
		}},
		Mode:  standaloneMode,
		NoIPC: true,
	})
	// Not Run: tests must not bind port 631. done closes when the
	// context is cancelled, like a real engine Run returning, so
	// fb.stop exercises its wait and returns.
	ctx, cancel := context.WithCancel(context.Background())
	fb := &fallbackEngine{engine: eng, cancel: cancel, done: make(chan struct{})}
	go func() {
		<-ctx.Done()
		close(fb.done)
	}()
	t.Cleanup(fb.stop)
	return fb
}

func TestLocalEngineCallerMutatesWithoutAdmin(t *testing.T) {
	fb := testFallbackEngine(t)
	caller := localEngineCaller{engine: fb.engine}
	var status ipcStatus
	if err := caller.Call("status", nil, &status); err != nil {
		t.Fatal(err)
	}
	if status.Mode != standaloneMode || len(status.Printers) != 1 {
		t.Fatalf("status = mode %q printers %d", status.Mode, len(status.Printers))
	}
	// Mutations that need admin over the service pipe work directly
	// in fallback: same user, same process, per-user config.
	if err := caller.Call("pause", map[string]any{"paused": true}, nil); err != nil {
		t.Fatalf("pause in fallback: %v", err)
	}
	if err := caller.Call("status", nil, &status); err != nil || !status.Paused {
		t.Fatalf("paused not applied: %+v %v", status.Paused, err)
	}
}

func TestStandaloneBannerOffersService(t *testing.T) {
	app := disconnectedApp(t, serviceState{Installed: false, State: "not-installed"})
	fb := testFallbackEngine(t)
	app.startFallbackFn = func() (*fallbackEngine, ipcStatus) {
		return fb, fb.engine.StatusSnapshot()
	}
	if !app.startFallback() {
		t.Fatal("fallback did not start")
	}
	if !app.fallbackActive() || !app.clientConnected() {
		t.Fatal("fallback must count as connected sharing")
	}
	tt := ui.NewTester(app.view, 860, 620)
	if !tt.HasText(standaloneText) || !tt.HasText(installServiceLabel) {
		t.Fatalf("standalone banner missing; texts: %q", tt.Texts())
	}
	if text, _ := app.status(); text == "Service disconnected" {
		t.Fatalf("status still disconnected in fallback")
	}
	if got := app.trayModel().setupLabel; got != installServiceLabel {
		t.Fatalf("tray setup label = %q", got)
	}
}

// TestSetupStopsFallbackBeforeServiceStarts pins the handover sync:
// enabling the service from the banner must stop the standalone
// fallback (releasing port 631) before the elevated setup starts the
// service, or the service fails to bind with "port already in use"
// against this app. When setup fails, standalone sharing resumes.
func TestSetupStopsFallbackBeforeServiceStarts(t *testing.T) {
	app := disconnectedApp(t, serviceState{Installed: true, State: "stopped"})
	// Each startFallback call gets a fresh engine: the first is
	// stopped for setup, the second is the restart after failure.
	starts := 0
	app.startFallbackFn = func() (*fallbackEngine, ipcStatus) {
		starts++
		fb := testFallbackEngine(t)
		return fb, fb.engine.StatusSnapshot()
	}
	if !app.startFallback() || !app.fallbackActive() {
		t.Fatal("fallback did not start")
	}
	fallbackDuringSetup := true
	app.runSetup = func(action string) error {
		if action != "start" {
			t.Errorf("setup action = %q, want start", action)
		}
		fallbackDuringSetup = app.fallbackActive()
		if app.clientConnected() {
			t.Error("tray still connected to the stopped fallback during setup")
		}
		return errors.New("boom")
	}
	app.setupRunner = func(work, done func()) { work(); done() }
	app.startServiceSetup()
	if fallbackDuringSetup {
		t.Fatal("fallback was still holding port 631 while setup ran")
	}
	if !app.fallbackActive() || !app.clientConnected() {
		t.Fatal("fallback did not restart after failed setup")
	}
	if starts != 2 {
		t.Fatalf("fallback started %d times, want initial + restart", starts)
	}
	if app.setupBusy || app.setupActive.Load() {
		t.Fatal("setup state not cleared after failure")
	}
}
