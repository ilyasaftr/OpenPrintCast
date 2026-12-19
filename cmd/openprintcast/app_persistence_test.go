package main

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// fakeStore is an in-memory configStore that records every UI-prefs save.
type fakeStore struct {
	saved []core.AppConfig
	err   error
}

func (f *fakeStore) SaveUIPrefs(cfg core.AppConfig) error {
	f.saved = append(f.saved, cfg)
	return f.err
}

func (f *fakeStore) Location() string { return "memory" }

// Each settings action sends only the field it changed: a whole-config
// patch would replay this tray's cached values over another client's
// newer choices.
func TestSettingsActionsSendOnlyTheChangedField(t *testing.T) {
	app := newTestApp(t)
	store := &fakeStore{}
	app.store = store
	app.reversePageOrder, app.autoRotateToFit, app.maxRenderDPI = true, true, 300
	app.cfg.NotifyOnFailure = false

	app.reversePageOrderChanged()
	app.maxRenderDPIChanged()
	app.notifyOnFailureChanged()

	patches := fakeEngineOf(app).patches
	if len(patches) != 3 {
		t.Fatalf("config.set called %d times, want 3", len(patches))
	}
	if p := patches[0]; p.ReversePageOrder == nil || !*p.ReversePageOrder ||
		p.AutoRotateToFit != nil || p.MaxRenderDPI != nil || p.NotifyOnFailure != nil {
		t.Fatalf("reverse-order patch = %+v, want only reverse_page_order", p)
	}
	if p := patches[1]; p.MaxRenderDPI == nil || *p.MaxRenderDPI != 300 ||
		p.ReversePageOrder != nil || p.AutoRotateToFit != nil {
		t.Fatalf("dpi patch = %+v, want only max_render_dpi", p)
	}
	if p := patches[2]; p.NotifyOnFailure == nil || *p.NotifyOnFailure ||
		p.ReversePageOrder != nil || p.MaxRenderDPI != nil {
		t.Fatalf("notify patch = %+v, want only notify_on_failure", p)
	}
	if len(store.saved) != 3 {
		t.Fatalf("UI prefs saved %d times, want 3", len(store.saved))
	}
}

// The update switches are per-user preferences: they must save through
// the local path even when the engine rejects or cannot be reached.
func TestUpdateSwitchesSaveLocallyWhenEngineRejects(t *testing.T) {
	app := newTestApp(t)
	store := &fakeStore{}
	app.store = store
	fakeEngineOf(app).err = &ipcError{Code: "unauthorized", Message: "needs admin"}
	app.cfg.AutoUpdateCheck = false
	app.cfg.UpdateBeta = true

	app.autoUpdateCheckChanged()
	app.updateBetaChanged()

	if len(store.saved) != 2 {
		t.Fatalf("UI prefs saved %d times, want 2", len(store.saved))
	}
	if store.saved[1].AutoUpdateCheck || !store.saved[1].UpdateBeta {
		t.Fatalf("saved prefs = %+v", store.saved[1])
	}
	if calls := fakeEngineOf(app).calls; len(calls) != 0 {
		t.Fatalf("update switches called the engine: %v", calls)
	}
}

// Only the edited printer is sent: replaying the whole cached list
// would overwrite another client's newer choices for the rest.
func TestPersistPrinterSendsOnlyTheEditedPrinter(t *testing.T) {
	app := newTestApp(t)
	store := &fakeStore{}
	app.store = store

	app.persistPrinter("EPSON L3210 Series")

	if len(store.saved) != 0 {
		t.Fatalf("printer entries must not go to the UI-prefs store, saved %d times", len(store.saved))
	}
	sets := fakeEngineOf(app).printerSets
	if len(sets) != 1 {
		t.Fatalf("printers.set called %d times, want 1", len(sets))
	}
	entries := sets[0]
	if len(entries) != 1 || entries[0].WindowsName != "EPSON L3210 Series" ||
		entries[0].AirPrintName != "EPSON L3210 Series (PC)" || entries[0].Location != "Office" || !entries[0].Enabled {
		t.Fatalf("sent printers = %+v", entries)
	}
}

func TestSaveFailureIsLoggedNotFatal(t *testing.T) {
	app := newTestApp(t)
	app.store = &fakeStore{err: errors.New("disk full")}
	logged := captureLogs(t)

	app.reversePageOrderChanged()
	app.persistPrinter("EPSON L3210 Series")

	for _, want := range []string{
		`level=ERROR msg="save failed" component=config action="save config" err="disk full"`,
	} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("log missing %q; got %q", want, logged.String())
		}
	}
}

func TestTabFromNameFallsBackToPrinters(t *testing.T) {
	for name, want := range map[string]int{
		"printers": tabPrinters, "jobs": tabJobs, "settings": tabSettings,
		"": tabPrinters, "Jobs": tabPrinters, "unknown": tabPrinters,
	} {
		if got := tabFromName(name); got != want {
			t.Errorf("tabFromName(%q) = %d, want %d", name, got, want)
		}
	}
	for tab, want := range map[int]string{tabPrinters: "printers", tabJobs: "jobs", tabSettings: "settings", -1: "printers", 9: "printers"} {
		if got := tabName(tab); got != want {
			t.Errorf("tabName(%d) = %q, want %q", tab, got, want)
		}
	}
}

func TestChangingTabSavesItAndNothingElseAboutThePage(t *testing.T) {
	app := newTestApp(t)
	store := &fakeStore{}
	app.store = store
	tt := ui.NewTester(app.view, 860, 620)
	if len(store.saved) != 0 {
		t.Fatalf("first frame saved %d times; the default tab needs no save", len(store.saved))
	}
	app.printerQuery = "epson"
	if err := tt.Click("Jobs"); err != nil {
		t.Fatal(err)
	}
	if len(store.saved) != 1 || store.saved[0].LastTab != "jobs" {
		t.Fatalf("saved = %+v, want one save with last_tab jobs", store.saved)
	}
	if got, err := json.Marshal(store.saved[0]); err != nil || strings.Contains(string(got), "epson") {
		t.Fatalf("the search text must not be persisted: %s", got)
	}
}

func TestLastTabRoundTripsThroughTheConfigFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), configFileName)
	cfg := core.DefaultConfig()
	cfg.LastTab = "settings"
	if err := cfg.SaveConfig(path); err != nil {
		t.Fatal(err)
	}
	if got := tabFromName(loadConfig(path).LastTab); got != tabSettings {
		t.Fatalf("restored tab = %d, want settings", got)
	}
	writeConfigFile(t, path, `{"last_tab": 7}`)
	if got := tabFromName(loadConfig(path).LastTab); got != tabPrinters {
		t.Fatalf("a malformed last_tab gave tab %d, want printers", got)
	}
}

// Keep-job-history and folder actions also send only their field.
func TestHistoryAndFolderActionsSendOnlyTheirField(t *testing.T) {
	app := newTestApp(t)
	app.store = &fakeStore{}
	app.cfg.KeepJobHistory = false
	app.cfg.FolderEnabled = true
	app.cfg.FolderPath = "/tmp/prints"

	app.keepJobHistoryChanged()
	app.folderEnabledChanged()
	app.folderPathChanged()

	patches := fakeEngineOf(app).patches
	if len(patches) != 3 {
		t.Fatalf("config.set called %d times, want 3", len(patches))
	}
	if p := patches[0]; p.KeepJobHistory == nil || *p.KeepJobHistory || p.FolderEnabled != nil || p.FolderPath != nil {
		t.Fatalf("history patch = %+v", p)
	}
	if p := patches[1]; p.FolderEnabled == nil || !*p.FolderEnabled || p.FolderPath != nil || p.KeepJobHistory != nil {
		t.Fatalf("folder-enabled patch = %+v", p)
	}
	if p := patches[2]; p.FolderPath == nil || *p.FolderPath != "/tmp/prints" || p.FolderEnabled != nil {
		t.Fatalf("folder-path patch = %+v", p)
	}
}
