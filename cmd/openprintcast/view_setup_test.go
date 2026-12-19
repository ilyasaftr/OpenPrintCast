package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// disconnectedApp is a tray whose service does not answer, with the
// given SCM state behind the setup banner.
func disconnectedApp(t *testing.T, state serviceState) *bridgeApp {
	t.Helper()
	app := newTestApp(t)
	app.client.connected.Store(false)
	app.service = state
	return app
}

func TestSetupBannerOffersInstallWhenNoService(t *testing.T) {
	app := disconnectedApp(t, serviceState{Installed: false, State: "not-installed"})
	tt := ui.NewTester(app.view, 860, 620)
	if !tt.HasText(serviceNotRunningText) || !tt.HasText(installServiceLabel) {
		t.Fatalf("setup banner missing; texts: %q", tt.Texts())
	}
	if text, _ := app.status(); text != "Service disconnected" {
		t.Fatalf("status = %q", text)
	}
}

func TestSetupActionFollowsServiceState(t *testing.T) {
	for _, tc := range []struct {
		state serviceState
		want  string
		label string
	}{
		{serviceState{Installed: false, State: "not-installed"}, "install", installServiceLabel},
		{serviceState{Installed: true, State: "stopped"}, "start", startServiceLabel},
		{serviceState{Installed: true, Running: true, State: "running"}, "repair", repairServiceLabel},
		// Unknown must not offer install: the service may exist.
		{serviceState{State: "unknown"}, "repair", repairServiceLabel},
	} {
		app := disconnectedApp(t, tc.state)
		if got := app.setupAction(); got != tc.want {
			t.Errorf("state %+v: action = %q, want %q", tc.state, got, tc.want)
		}
		if got := app.setupLabel(); got != tc.label {
			t.Errorf("state %+v: label = %q, want %q", tc.state, got, tc.label)
		}
		if got := app.trayModel().setupLabel; got != tc.label {
			t.Errorf("state %+v: tray setup label = %q, want %q", tc.state, got, tc.label)
		}
	}
	// Connected: no setup action in the tray menu.
	app := newTestApp(t)
	if got := app.trayModel().setupLabel; got != "" {
		t.Errorf("connected tray setup label = %q, want none", got)
	}
}

func TestSetupButtonRunsElevatedActionOnce(t *testing.T) {
	app := disconnectedApp(t, serviceState{Installed: true, State: "stopped"})
	actions := make(chan string, 2)
	release := make(chan struct{})
	app.runSetup = func(action string) error {
		actions <- action
		<-release
		return nil
	}
	// Run setup on a goroutine the test controls, done back inline.
	app.setupRunner = func(work, done func()) {
		go func() { work(); done() }()
	}
	tt := ui.NewTester(app.view, 860, 620)
	if err := tt.Click(startServiceLabel); err != nil {
		t.Fatal(err)
	}
	select {
	case action := <-actions:
		if action != "start" {
			t.Fatalf("setup action = %q, want start", action)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("setup action did not run")
	}
	// A second click while busy does nothing.
	app.startServiceSetup()
	close(release)
	tt.Advance(200 * time.Millisecond)
	select {
	case action := <-actions:
		t.Fatalf("setup ran twice: %q", action)
	default:
	}
}

func TestSetupFailureIsShown(t *testing.T) {
	app := disconnectedApp(t, serviceState{Installed: false, State: "not-installed"})
	app.runSetup = func(string) error { return errors.New("boom") }
	app.setupRunner = func(work, done func()) { work(); done() }
	tt := ui.NewTester(app.view, 860, 620)
	if err := tt.Click(installServiceLabel); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("Couldn't set up the OpenPrintCast service.") {
		t.Fatalf("setup failure not shown; texts: %q", tt.Texts())
	}
}

// TestSaveUIPrefsPreservesSharingKeys pins the migration contract: the
// per-user file may still hold the legacy sharing settings the service
// imports at install time, so saving UI preferences must not erase them.
func TestSaveUIPrefsPreservesSharingKeys(t *testing.T) {
	path := filepath.Join(t.TempDir(), configFileName)
	legacy := core.DefaultConfig()
	legacy.ReversePageOrder = true
	legacy.Printers = []core.PrinterEntry{{WindowsName: "EPSON L3210 Series", Enabled: true, Location: "Office"}}
	if err := legacy.SaveConfig(path); err != nil {
		t.Fatal(err)
	}
	store := fileConfigStore{path: path}
	prefs := core.DefaultConfig()
	prefs.Language = "de"
	prefs.LastTab = "jobs"
	if err := store.SaveUIPrefs(prefs); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"reverse_page_order": true`, `"EPSON L3210 Series"`, `"language": "de"`, `"last_tab": "jobs"`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("saved file missing %s:\n%s", want, data)
		}
	}
	loaded := store.Load()
	if !loaded.ReversePageOrder || len(loaded.Printers) != 1 || loaded.Language != "de" || loaded.LastTab != "jobs" {
		t.Fatalf("round trip = %+v", loaded)
	}
}
