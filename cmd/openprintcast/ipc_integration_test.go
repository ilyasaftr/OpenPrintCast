package main

import (
	"context"
	"errors"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/engine"
	"github.com/ilyasaftr/OpenPrintCast/internal/ipc"
	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

// testEngine builds a headless engine over temp paths and a fake backend.
func testEngine(t *testing.T) *engine.Engine {
	t.Helper()
	dir := t.TempDir()
	return engine.New(engine.Options{
		Paths: dataPaths{
			Config:  filepath.Join(dir, configFileName),
			LogDir:  dir,
			History: filepath.Join(dir, "jobs.jsonl"),
		},
		Backend: descriptorBackend{descriptors: []winspool.PrinterDescriptor{
			{Name: "Office Laser", DriverName: "LaserDrv", PortName: "USB001", IsDefault: true},
			{Name: "Photo Inkjet", DriverName: "InkDrv", PortName: "USB002"},
		}},
		Host: "TESTPC",
		Mode: "service",
	})
}

// serveTestIPC runs an IPC server for eng on a real listener (unix
// socket off Windows) and returns a dial func for clients.
func serveTestIPC(t *testing.T, eng *engine.Engine, identify func(net.Conn) ipcClientInfo) func(time.Duration) (*ipcClient, error) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("unix socket test; pipe path is exercised on Windows")
	}
	// The previous test's listener closes asynchronously on cancel, so
	// retry briefly instead of failing on its socket.
	var listener net.Listener
	var err error
	for deadline := time.Now().Add(2 * time.Second); ; {
		listener, err = listenIPC()
		if err == nil || time.Now().After(deadline) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("listenIPC: %v", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	server := &ipc.Server{Handler: eng, Identify: identify}
	go server.Serve(ctx, listener)
	return dialIPC
}

func TestIPCRoundTripAndControl(t *testing.T) {
	eng := testEngine(t)
	dial := serveTestIPC(t, eng, func(net.Conn) ipcClientInfo {
		return ipcClientInfo{Admin: true, Known: true}
	})
	client, err := dial(2 * time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	status, err := client.Status()
	if err != nil {
		t.Fatalf("status: %v", err)
	}
	if status.Mode != "service" || len(status.Printers) != 2 || status.Paused {
		t.Errorf("unexpected status: %+v", status)
	}

	var result map[string]bool
	if err := client.Call("pause", nil, &result); err != nil || !result["paused"] {
		t.Fatalf("pause: %v %v", result, err)
	}
	if !eng.Shared().IsPaused() {
		t.Error("engine should be paused")
	}
	if err := client.Call("resume", nil, &result); err != nil {
		t.Fatalf("resume: %v", err)
	}

	var printers []ipcPrinter
	if err := client.Call("printers.unshare",
		map[string]string{"name": "Photo Inkjet"}, &printers); err != nil {
		t.Fatalf("unshare: %v", err)
	}
	for _, p := range printers {
		if p.WindowsName == "Photo Inkjet" && p.Enabled {
			t.Error("Photo Inkjet should be unshared")
		}
	}
	// Persisted: a fresh engine over the same config sees the toggle.
	reloaded := loadConfig(eng.Paths().Config)
	for _, entry := range reloaded.Printers {
		if entry.WindowsName == "Photo Inkjet" && entry.Enabled {
			t.Error("unshare was not persisted")
		}
	}

	var cfg core.AppConfig
	if err := client.Call("config.set_key",
		map[string]string{"key": "reverse_page_order", "value": "true"}, &cfg); err != nil {
		t.Fatalf("config set: %v", err)
	}
	if !cfg.ReversePageOrder || !eng.Config().ReversePageOrder {
		t.Error("reverse_page_order should be on")
	}
	if err := client.Call("config.set_key",
		map[string]string{"key": "bogus", "value": "true"}, &cfg); err == nil {
		t.Error("unknown config key must fail")
	}

	// Cancel of a non-running job is a clean not_found.
	err = client.Call("jobs.cancel", map[string]string{"id": "job-nope"}, &result)
	var ipcErr *ipcError
	if err == nil || !strings.Contains(err.Error(), "not running") {
		t.Errorf("cancel unknown job: %v (%T)", err, ipcErr)
	}
}

func TestIPCNonAdminRefusedMutations(t *testing.T) {
	eng := testEngine(t)
	dial := serveTestIPC(t, eng, func(net.Conn) ipcClientInfo {
		return ipcClientInfo{Admin: false, Known: true}
	})
	client, err := dial(2 * time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer client.Close()

	if _, err := client.Status(); err != nil {
		t.Errorf("status must work for non-admin: %v", err)
	}
	err = client.Call("pause", nil, nil)
	var ipcErr *ipcError
	if err == nil {
		t.Fatal("pause must be refused for non-admin")
	}
	if ok := errors.As(err, &ipcErr); !ok || ipcErr.Code != "unauthorized" {
		t.Errorf("want unauthorized Error, got %v", err)
	}
	if eng.Shared().IsPaused() {
		t.Error("refused pause must not take effect")
	}
}

func TestIPCEventsStream(t *testing.T) {
	eng := testEngine(t)
	serveTestIPC(t, eng, func(net.Conn) ipcClientInfo {
		return ipcClientInfo{Admin: true, Known: true}
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	events := make(chan ipcEvent, 4)
	go func() {
		_ = subscribeIPCEvents(ctx, func(event ipcEvent) { events <- event })
	}()
	// Give the subscription a moment to register, then mutate.
	time.Sleep(200 * time.Millisecond)
	eng.SetPaused(true)
	select {
	case event := <-events:
		if event.Event != "paused" || event.Paused == nil || !*event.Paused {
			t.Errorf("unexpected event: %+v", event)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no paused event received")
	}
}

func TestCLIControlAgainstEngine(t *testing.T) {
	eng := testEngine(t)
	dial := serveTestIPC(t, eng, func(net.Conn) ipcClientInfo {
		return ipcClientInfo{Admin: true, Known: true}
	})
	env, out, _, _ := testCLIEnv(t)
	env.ipc = dial

	if _, code := runCLI([]string{"pause"}, env); code != exitOK {
		t.Fatalf("pause code = %d, out=%s", code, out.String())
	}
	if !eng.Shared().IsPaused() {
		t.Error("CLI pause should pause the engine")
	}
	if _, code := runCLI([]string{"resume", "--json"}, env); code != exitOK {
		t.Fatalf("resume code = %d", code)
	}
	if _, code := runCLI([]string{"printers", "unshare", "Office", "Laser"}, env); code != exitOK {
		t.Fatalf("printers unshare code = %d, out=%s", code, out.String())
	}
	if _, code := runCLI([]string{"config", "set", "max_render_dpi", "300"}, env); code != exitOK {
		t.Fatalf("config set code = %d, out=%s", code, out.String())
	}
	if eng.Config().MaxRenderDPI != 300 {
		t.Errorf("max_render_dpi = %d, want 300", eng.Config().MaxRenderDPI)
	}
	out.Reset()
	if _, code := runCLI([]string{"config", "get", "max_render_dpi"}, env); code != exitOK ||
		!strings.Contains(out.String(), "300") {
		t.Errorf("config get: code=%d out=%q", code, out.String())
	}
	out.Reset()
	if _, code := runCLI([]string{"status", "--json"}, env); code != exitOK ||
		!strings.Contains(out.String(), `"mode": "service"`) {
		t.Errorf("live status: code=%d out=%q", code, out.String())
	}
	if _, code := runCLI([]string{"jobs", "cancel", "job-nope"}, env); code != exitFailed {
		t.Errorf("cancel unknown job code = %d, want %d", code, exitFailed)
	}
}

func TestTrayClientHelpers(t *testing.T) {
	wire := []ipcPrinter{
		{ID: "printer-a", WindowsName: "A", Enabled: true},
		{ID: "folder", WindowsName: core.FolderPrinterName, Enabled: true},
	}
	printers := printersFromIPC(wire)
	if len(printers) != 1 || printers[0].WindowsName != "A" {
		t.Errorf("folder destination must be dropped: %+v", printers)
	}
	for _, action := range []string{"save tab", "save language"} {
		if !localOnlySave(action) {
			t.Errorf("%q must stay local", action)
		}
	}
	if localOnlySave("save config") {
		t.Error("save config must go to the service in client mode")
	}
	// Status line names the disconnected state; connected it is the
	// plain sharing summary (the service is the only mode now).
	app := &bridgeApp{client: &trayClient{mode: "service"}}
	if text, _ := app.status(); text != "Service disconnected" {
		t.Errorf("disconnected status = %q", text)
	}
	app.client.connected.Store(true)
	app.printers = []core.PrinterInfo{{WindowsName: "A", Enabled: true}}
	if text, _ := app.status(); text != "Sharing 1 of 1" {
		t.Errorf("connected status = %q", text)
	}
}
