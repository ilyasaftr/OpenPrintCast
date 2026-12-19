package main

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestSectionIDOrDefaultFallsBackToGeneral(t *testing.T) {
	for _, id := range []string{"", "diagnostics", "7"} {
		if got := sectionIDOrDefault(id); got != sectionGeneral {
			t.Errorf("sectionIDOrDefault(%q) = %q, want %q", id, got, sectionGeneral)
		}
	}
	for _, s := range newTestApp(t).settingsSections() {
		if got := sectionIDOrDefault(s.id); got != s.id {
			t.Errorf("section %q is not a known id: %q", s.id, got)
		}
	}
}

// Settings always opens on General at app start: choosing a section
// changes the page for this run only and is never persisted.
func TestChosenSectionIsNotRememberedAcrossRestarts(t *testing.T) {
	app := newTestApp(t)
	app.tab = tabSettings
	tt := ui.NewTester(app.view, 860, 620)
	if app.settingsSection != sectionGeneral {
		t.Fatalf("settings opened on %q, want General", app.settingsSection)
	}
	if err := tt.Click("Network"); err != nil {
		t.Fatal(err)
	}
	if app.settingsSection != sectionNetwork {
		t.Fatalf("section = %q, want Network for this run", app.settingsSection)
	}
	if app.cfg.LastSettingsSection != "" {
		t.Fatalf("section was stored for the next start: %q", app.cfg.LastSettingsSection)
	}
	if got := loadConfig(app.store.Location()).LastSettingsSection; got != "" {
		t.Fatalf("saved section = %q, want none", got)
	}
}

func TestSidebarMarksUpdatesWhileAnUpdateIsOnOffer(t *testing.T) {
	app, rig := updateViewApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	clickButton(t, tt, "Check Now")
	finishCheck(tt, rig)
	if err := tt.Click("General"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("1") {
		t.Fatalf("no mark on the Updates item; texts: %q", tt.Texts())
	}
	if _, ok := tt.Access(tabAccessibleName(tabItem{label: "Updates", badge: 1, badgeName: updateBadgeName})); !ok {
		t.Fatal("the Updates item does not say an update is available")
	}
}

func TestSidebarArrowKeysChooseSections(t *testing.T) {
	app := newTestApp(t)
	app.tab = tabSettings
	tt := ui.NewTester(app.view, 860, 620)
	if err := tt.Click("General"); err != nil {
		t.Fatal(err)
	}
	tt.Key(0, ui.KeyDown)
	if app.settingsSection != sectionPrinting {
		t.Fatalf("Down chose %q, want %q", app.settingsSection, sectionPrinting)
	}
	tt.Key(0, ui.KeyUp)
	if app.settingsSection != sectionGeneral {
		t.Fatalf("Up chose %q, want %q", app.settingsSection, sectionGeneral)
	}
}

// TestSidebarUpdatesLabelDoesNotMoveWhenBadgeAppears: the badge slot is
// reserved, so the Updates label (and the About item below it) keep
// their geometry when an update goes on offer.
func TestSidebarUpdatesLabelDoesNotMoveWhenBadgeAppears(t *testing.T) {
	app, rig := updateViewApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	tt.Frame()
	label, ok := tt.Find("Updates")
	about, okAbout := tt.Find("About")
	if !ok || !okAbout {
		t.Fatal("sidebar items missing")
	}
	clickButton(t, tt, "Check Now")
	finishCheck(tt, rig)
	tt.Frame()
	if got, _ := tt.Find("Updates"); got != label {
		t.Errorf("Updates label moved when its badge appeared: %v -> %v", label, got)
	}
	if got, _ := tt.Find("About"); got != about {
		t.Errorf("About item moved when the Updates badge appeared: %v -> %v", about, got)
	}
}
