package main

import (
	"testing"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

func TestSettingsSwitchesPersist(t *testing.T) {
	app := newTestApp(t)
	app.tab = 2
	app.settingsSection = sectionPrinting
	tt := ui.NewTester(app.view, 860, 620)
	for _, name := range []string{"Reverse page order", "Auto-rotate to fit"} {
		sw, ok := tt.AccessByRole(ui.RoleSwitch, name)
		if !ok {
			t.Fatalf("switch %q missing", name)
		}
		tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	}
	saved, err := core.LoadConfig(app.store.Location())
	if err != nil || !saved.ReversePageOrder || !saved.AutoRotateToFit {
		t.Fatalf("switches not persisted: %+v, %v", saved, err)
	}
}

func TestQualityFieldStepsTypesAndRejectsOutOfRange(t *testing.T) {
	app := newTestApp(t)
	app.tab = 2
	app.settingsSection = sectionPrinting
	tt := ui.NewTester(app.view, 860, 620)
	spin, ok := tt.Access("Maximum quality in DPI")
	if !ok {
		t.Fatal("quality field missing")
	}
	tt.ClickAt(spin.Bounds.X+12, spin.Bounds.Y+spin.Bounds.H/2)
	tt.Key(0, ui.KeyUp)
	if app.maxRenderDPI != 310 {
		t.Fatalf("Up arrow: %d DPI, want 310", app.maxRenderDPI)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("600")
	if app.maxRenderDPI != 600 {
		t.Fatalf("typed 600: %d DPI", app.maxRenderDPI)
	}
	tt.Key(ui.Ctrl, ui.KeyA)
	tt.Type("5000")
	if app.maxRenderDPI < core.MinRenderDPI || app.maxRenderDPI > core.MaxRenderDPI {
		t.Fatalf("out-of-range value applied: %d DPI", app.maxRenderDPI)
	}
	saved, err := core.LoadConfig(app.store.Location())
	if err != nil || saved.MaxRenderDPI != app.maxRenderDPI {
		t.Fatalf("quality not persisted: %+v, %v", saved, err)
	}
}

func TestNotifySwitchTogglesPersistsAndUpdatesAnnouncer(t *testing.T) {
	app := newTestApp(t)
	app.tab = 2
	notifier := &fakeNotifier{}
	app.announcer = newJobFailureAnnouncer(notifier, app.shared, app.shared, app.cfg.NotifyOnFailure)
	failed := core.NewJobEntry("printer-epson", "Agung", "a.pdf", 1)
	failed.Status = core.JobFailed
	tt := ui.NewTester(app.view, 860, 620)
	if !tt.HasText("Notifications") || !tt.HasText("Show a notification when a print job fails. Not shown while sharing is paused.") {
		t.Fatalf("notifications group missing; texts: %q", tt.Texts())
	}
	sw, ok := tt.AccessByRole(ui.RoleSwitch, "Notify when a print job fails")
	if !ok {
		t.Fatal("notification switch missing")
	}
	if !app.cfg.NotifyOnFailure {
		t.Fatal("notifications should default to on")
	}
	tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	if app.cfg.NotifyOnFailure {
		t.Fatal("switch did not turn the setting off")
	}
	saved, err := core.LoadConfig(app.store.Location())
	if err != nil || saved.NotifyOnFailure {
		t.Fatalf("setting not persisted: %+v, %v", saved, err)
	}
	app.announcer.OnJob(failed)
	if len(notifier.got()) != 0 {
		t.Fatal("announcer still enabled after switching off")
	}
	snapshot(t, tt, "settings-notifications")
	tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	app.announcer.OnJob(failed)
	if len(notifier.got()) != 1 {
		t.Fatal("announcer not re-enabled by the switch")
	}
}

// supplyReadingBackend records the Read ink and toner levels switch
// reaching a backend, as the engine applies it at startup.
type supplyReadingBackend struct {
	stubBackend
	calls []bool
}

func (b *supplyReadingBackend) SetReadSupplyLevels(on bool) { b.calls = append(b.calls, on) }

func TestReadSupplyLevelsSwitchIsOnByDefaultAndAppliesLive(t *testing.T) {
	app := newTestApp(t)
	app.tab = 2
	app.settingsSection = sectionPrinting
	tt := ui.NewTester(app.view, 860, 620)
	if !tt.HasText(readSupplyLevelsDetail) {
		t.Fatalf("the switch's explanation is missing; texts: %q", tt.Texts())
	}
	sw, ok := tt.AccessByRole(ui.RoleSwitch, readSupplyLevelsLabel)
	if !ok {
		t.Fatal("Read ink and toner levels switch missing or without an accessible label")
	}
	if !app.cfg.ReadSupplyLevels {
		t.Fatal("reading supply levels should default to on")
	}
	snapshot(t, tt, "settings-supply-levels")
	tt.SetDark(true)
	snapshot(t, tt, "settings-supply-levels-dark")
	tt.SetSize(640, 460)
	snapshot(t, tt, "settings-supply-levels-min-dark")
	tt.SetDark(false)
	snapshot(t, tt, "settings-supply-levels-min")
	tt.SetSize(860, 620)
	tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	patches := fakeEngineOf(app).patches
	if app.cfg.ReadSupplyLevels || len(patches) != 1 || patches[0].ReadSupplyLevels == nil || *patches[0].ReadSupplyLevels {
		t.Fatalf("switching off: setting=%v, patches=%+v", app.cfg.ReadSupplyLevels, patches)
	}
	saved, err := core.LoadConfig(app.store.Location())
	if err != nil || saved.ReadSupplyLevels {
		t.Fatalf("an explicit off was not persisted: %+v, %v", saved, err)
	}
	tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	patches = fakeEngineOf(app).patches
	if !app.cfg.ReadSupplyLevels || len(patches) != 2 || patches[1].ReadSupplyLevels == nil || !*patches[1].ReadSupplyLevels {
		t.Fatalf("switching on: setting=%v, patches=%+v", app.cfg.ReadSupplyLevels, patches)
	}
}

func TestReadSupplyLevelsReachesTheBackendAtStartup(t *testing.T) {
	for _, on := range []bool{true, false} {
		backend := &supplyReadingBackend{}
		cfg := core.DefaultConfig()
		cfg.ReadSupplyLevels = on
		applyReadSupplyLevels(backend, cfg)
		if len(backend.calls) != 1 || backend.calls[0] != on {
			t.Fatalf("setting %v: backend calls=%v", on, backend.calls)
		}
	}
	// A backend that cannot read supplies simply ignores the setting.
	applyReadSupplyLevels(stubBackend{}, core.DefaultConfig())
}

// TestLanguageSelectKeepsOneWidth: the select is one fixed width
// whatever language is chosen, so the text column beside it and the
// groups below never move with the selection.
func TestLanguageSelectKeepsOneWidth(t *testing.T) {
	app := newTestApp(t)
	app.tab, app.settingsSection = tabSettings, sectionGeneral
	tt := ui.NewTester(app.view, 860, 620)
	selectBounds := func() ui.Rect {
		tt.Frame()
		for _, a := range tt.AccessAll() {
			if a.Bounds.W == languageSelectWidth {
				return a.Bounds
			}
		}
		t.Fatal("language select not found at its fixed width")
		return ui.Rect{}
	}
	want := selectBounds()
	for _, id := range []string{"en", "pt", "id", "pcm"} {
		app.cfg.Language = id
		if got := selectBounds(); got != want {
			t.Errorf("language %s: select moved %v -> %v", id, want, got)
		}
	}
}

// TestNotifyDetailStateDoesNotShiftGroupsBelow: the blocked wording
// wraps to a second line where the normal wording fits on one; the
// reserved detail height keeps the History group where it was.
func TestNotifyDetailStateDoesNotShiftGroupsBelow(t *testing.T) {
	app := newTestApp(t)
	app.tab, app.settingsSection = tabSettings, sectionGeneral
	app.notifyHealth = &notificationHealth{}
	tt := ui.NewTester(app.view, 860, 620)
	tt.Frame()
	history, ok := tt.Find(keepJobHistoryLabel)
	if !ok {
		t.Fatal("history group missing")
	}
	app.notifyHealth.NoteShowResult(mygo.ErrNotificationsDenied)
	tt.Frame()
	if got, _ := tt.Find(keepJobHistoryLabel); got != history {
		t.Errorf("history group moved when notifications became blocked: %v -> %v", history, got)
	}
}
