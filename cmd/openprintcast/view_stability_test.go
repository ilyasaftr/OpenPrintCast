package main

import (
	"image"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/reach"
)

// diffCount reports how many pixels differ between a and b.
func diffCount(a, b *image.RGBA) int {
	bounds := a.Bounds()
	count := 0
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			ao := a.PixOffset(x, y)
			bo := b.PixOffset(x, y)
			if a.Pix[ao] != b.Pix[bo] || a.Pix[ao+1] != b.Pix[bo+1] || a.Pix[ao+2] != b.Pix[bo+2] {
				count++
			}
		}
	}
	return count
}

// copyFrame deep-copies the frame since the tester reuses its buffer.
func copyFrame(src *image.RGBA) *image.RGBA {
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	return dst
}

// movementAfter advances the clock past a transition and totals how many
// pixels change between the consecutive frames an animation would move.
func movementAfter(tt *ui.Tester) int {
	prev := copyFrame(tt.Image())
	total := 0
	for i := 0; i < 5; i++ {
		tt.Advance(40 * time.Millisecond)
		tt.Frame()
		cur := copyFrame(tt.Image())
		total += diffCount(prev, cur)
		prev = cur
	}
	return total
}

// settleView renders out any pending work and lets animations finish.
func settleView(tt *ui.Tester) {
	for i := 0; i < 4; i++ {
		tt.Frame()
	}
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
}

// TestSettingsSectionSwitchingIsStable walks every ordered pair of
// settings sections and both tab entries into Settings, and nothing may
// move between the frames after the switch: the controls of the section
// that left must not pass their animation state to the ones arriving.
// Element identity is positional unless keyed, which is exactly what the
// keys of the settings rows and the pane prevent.
func TestSettingsSectionSwitchingIsStable(t *testing.T) {
	sections := []string{"General", "Printing", "Network", "Updates", "About"}
	app := newTestApp(t)
	// Sections must differ in switch values, or an inherited animation
	// channel would have nothing to travel to.
	app.reversePageOrder = true
	tt := ui.NewTester(app.view, 860, 620)
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	for _, from := range sections {
		for _, to := range sections {
			if from == to {
				continue
			}
			if err := tt.Click(from); err != nil {
				t.Fatalf("click %s: %v", from, err)
			}
			settleView(tt)
			if err := tt.Click(to); err != nil {
				t.Fatalf("click %s: %v", to, err)
			}
			if n := movementAfter(tt); n > 0 {
				t.Errorf("%s -> %s: %d pixels moved after the section switch", from, to, n)
			}
		}
	}
	for _, tab := range []string{"Printers", "Jobs"} {
		if err := tt.Click(tab); err != nil {
			t.Fatal(err)
		}
		settleView(tt)
		if err := tt.Click("Settings"); err != nil {
			t.Fatal(err)
		}
		if n := movementAfter(tt); n > 0 {
			t.Errorf("%s -> Settings: %d pixels moved after the tab switch", tab, n)
		}
	}
}

// TestSettingsSwitchAnimatesOnToggle guards the keying against freezing
// the control itself: a switch the user toggles must still slide its knob.
func TestSettingsSwitchAnimatesOnToggle(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	settleView(tt)
	sw, ok := tt.AccessByRole(ui.RoleSwitch, "Start with Windows")
	if !ok {
		t.Fatal("switch not found in the access tree")
	}
	tt.ClickAt(sw.Bounds.X+sw.Bounds.W/2, sw.Bounds.Y+sw.Bounds.H/2)
	if n := movementAfter(tt); n == 0 {
		t.Error("the knob did not move after the switch was toggled")
	}
	if !app.openAtLogin {
		t.Error("the click did not toggle the setting")
	}
}

// TestSettingsContentCentersWhenWide checks the wide-window layout: at a
// maximized width the settings column sits centered in the pane beside the
// sidebar rather than clinging to it, and at the default width it fills
// the pane as before.
func TestSettingsContentCentersWhenWide(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.view, 1920, 1040)
	if err := tt.Click("Settings"); err != nil {
		t.Fatal(err)
	}
	settleView(tt)
	r, ok := tt.Find("Start with Windows")
	if !ok {
		t.Fatal("setting row not found")
	}
	// Centered in the pane: the pane starts past the sidebar (16 + 176 +
	// 12 = 204) and runs 1700 wide, so a 640-wide column begins near 734;
	// anything far left of that is the old cling-to-the-sidebar layout.
	if r.X < 500 {
		t.Errorf("wide window: settings content starts at x %.0f, not centered in the pane", r.X)
	}
	tt.SetSize(860, 620)
	settleView(tt)
	r, ok = tt.Find("Start with Windows")
	if !ok {
		t.Fatal("setting row not found after resize")
	}
	if r.X > 300 {
		t.Errorf("default window: settings content starts at x %.0f, no longer filling the pane", r.X)
	}
}

// Layout-shift stability: state changes must not move or resize the
// chrome around them. These tests pin the geometry of the header,
// tab bar, banners and printer sheet across the states that used to
// shift them (status text width, semibold tab label, badge count,
// banner button label, primary/secondary border, sheet error and
// virtual-printer button appearing).

func sameRect(t *testing.T, what string, want, got ui.Rect) {
	t.Helper()
	if want != got {
		t.Errorf("%s moved: %+v -> %+v", what, want, got)
	}
}

func accessBounds(t *testing.T, tt *ui.Tester, name string) ui.Rect {
	t.Helper()
	a, ok := tt.Access(name)
	if !ok {
		t.Fatalf("no accessible element %q; texts: %q", name, tt.Texts())
	}
	return a.Bounds
}

func tabBounds(t *testing.T, tt *ui.Tester) []ui.Rect {
	t.Helper()
	var out []ui.Rect
	for _, a := range tt.AccessAll() {
		if a.Role == ui.RoleTab {
			out = append(out, a.Bounds)
		}
	}
	if len(out) != 3 {
		t.Fatalf("found %d tabs, want 3", len(out))
	}
	return out
}

func TestHeaderGeometryStableAcrossStatusStates(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	pill := accessBounds(t, tt, "Status: Sharing 1 of 2")
	pause := accessBounds(t, tt, "Pause")
	title, ok := tt.Find("OpenPrintCast")
	if !ok {
		t.Fatal("title not found")
	}

	app.paused = true
	tt.Frame()
	sameRect(t, "pill sharing->paused", pill, accessBounds(t, tt, "Status: Paused"))
	sameRect(t, "pause->resume button", pause, accessBounds(t, tt, "Resume"))

	app.paused = false
	m := app.network()
	m.state.hasResult, m.state.result = true, publicVerdict
	tt.Frame()
	sameRect(t, "pill sharing->needs attention", pill,
		accessBounds(t, tt, "Status: Sharing 1 of 2 · Needs attention"))
	sameRect(t, "pause button with warning marker", pause, accessBounds(t, tt, "Pause"))

	m.state.hasResult = false
	app.client.connected.Store(false)
	app.service = serviceState{Installed: false, State: "not-installed"}
	tt.Frame()
	sameRect(t, "pill sharing->disconnected", pill, accessBounds(t, tt, "Status: Service disconnected"))
	sameRect(t, "pause button disconnected", pause, accessBounds(t, tt, "Pause"))
	if got, ok := tt.Find("OpenPrintCast"); !ok || got.X != title.X {
		t.Errorf("title moved: %+v -> %+v", title, got)
	}
}

func TestTabGeometryStableAcrossSelectionAndBadges(t *testing.T) {
	app, jobs := appWithFailureBadge(t)
	tt := ui.NewTester(app.view, 860, 620)
	want := tabBounds(t, tt)
	for _, count := range []int{1, 9, 10, 99, 100} {
		for app.failures.Unseen() < count {
			failJob(jobs, "x")
		}
		tt.Frame()
		for i, got := range tabBounds(t, tt) {
			sameRect(t, "tab with badge", want[i], got)
		}
	}
	// Selecting each tab (semibold label) moves none of them. The
	// badge clears on Jobs, which the reserved slot absorbs.
	for _, name := range []string{"Jobs", "Settings", "Printers"} {
		if err := tt.Click(name); err != nil {
			// The Jobs tab's accessible name carries its badge.
			if err := tt.Click("Jobs, 100 new failures"); err != nil {
				t.Fatalf("click %s: %v", name, err)
			}
		}
		settleView(tt)
		for i, got := range tabBounds(t, tt) {
			sameRect(t, "tab after selecting "+name, want[i], got)
		}
	}
}

func TestSetupBannerGeometryStableAcrossServiceStates(t *testing.T) {
	app := disconnectedApp(t, serviceState{Installed: false, State: "not-installed"})
	tt := ui.NewTester(app.view, 860, 620)
	button := accessBounds(t, tt, installServiceLabel)
	tabs := tabBounds(t, tt)
	for _, tc := range []struct {
		state serviceState
		label string
		busy  bool
	}{
		{serviceState{Installed: true, State: "stopped"}, startServiceLabel, false},
		{serviceState{Installed: true, Running: true, State: "running"}, repairServiceLabel, false},
		{serviceState{Installed: true, Running: true, State: "running"}, repairServiceLabel, true},
		{serviceState{State: "unknown"}, repairServiceLabel, false},
	} {
		app.service, app.setupBusy = tc.state, tc.busy
		tt.Frame()
		sameRect(t, "setup button "+tc.label, button, accessBounds(t, tt, tc.label))
		for i, got := range tabBounds(t, tt) {
			sameRect(t, "tab under setup banner", tabs[i], got)
		}
	}
}

func TestNetcheckBannerGeometryStableAcrossCauses(t *testing.T) {
	var copyBounds, checkBounds ui.Rect
	for name, answer := range map[string]reach.Assessment{
		"public": publicVerdict, "norule": noRuleVerdict, "inuse": inUseVerdict,
	} {
		_, tt := bannerView(t, answer, 860, 620)
		gotCopy := accessBounds(t, tt, netCopyLabel)
		gotCheck := accessBounds(t, tt, netCheckAgainLabel)
		if copyBounds == (ui.Rect{}) {
			copyBounds, checkBounds = gotCopy, gotCheck
		}
		// Copy Diagnostics sits in the secondary row in every
		// cause; its position is the banner height made visible.
		sameRect(t, "copy diagnostics "+name, copyBounds, gotCopy)
		if gotCheck.W != checkBounds.W || gotCheck.H != checkBounds.H {
			t.Errorf("check again size %s: %+v, want %vx%v", name, gotCheck, checkBounds.W, checkBounds.H)
		}
		// Expanding Details must not move the secondary buttons.
		if err := tt.Click(netDetailsLabel); err != nil {
			t.Fatalf("click details %s: %v", name, err)
		}
		tt.Frame()
		sameRect(t, "copy diagnostics after details "+name, gotCopy, accessBounds(t, tt, netCopyLabel))
	}
	// The remedy pair: one width and height for alt and primary.
	_, tt := bannerView(t, publicVerdict, 860, 620)
	alt := accessBounds(t, tt, netAllowPublicLabel)
	primary := accessBounds(t, tt, netOpenSettingsLabel)
	if alt.W != primary.W || alt.H != primary.H || alt.Y != primary.Y {
		t.Errorf("remedy pair geometry differs: alt %+v primary %+v", alt, primary)
	}
}

func TestPrinterSheetGeometryStableAcrossStates(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	openSheet(t, tt, "EPSON L3210 Series")
	settleView(tt)
	location := accessBounds(t, tt, "Location")
	done := accessBounds(t, tt, "Done")
	cancel := accessBounds(t, tt, "Cancel")
	compat, ok := tt.Find("Compatibility")
	if !ok {
		t.Fatalf("compatibility section not found; texts: %q", tt.Texts())
	}

	// A too-long name shows its error in reserved space.
	app.draftName = strings.Repeat("x", 100)
	tt.Frame()
	sameRect(t, "location with name error", location, accessBounds(t, tt, "Location"))
	sameRect(t, "done with name error", done, accessBounds(t, tt, "Done"))
	if got, ok := tt.Find("Compatibility"); !ok || got.Y != compat.Y {
		t.Errorf("compatibility moved with name error: %+v -> %+v", compat, got)
	}

	// Overriding the virtual-printer detection reveals its button
	// in a reserved slot.
	app.draftName = "Office"
	app.draftVirtual = !app.printers[0].DetectedVirtual
	tt.Frame()
	if _, ok := tt.Access("Use Automatic Detection"); !ok {
		t.Fatal("automatic detection button missing")
	}
	sameRect(t, "done with virtual override", done, accessBounds(t, tt, "Done"))
	if got, ok := tt.Find("Compatibility"); !ok || got.Y != compat.Y {
		t.Errorf("compatibility moved with virtual override: %+v -> %+v", compat, got)
	}

	// The Supply Levels tab keeps the sheet's buttons where they are.
	app.sheetTab = 1
	tt.Frame()
	sameRect(t, "done on supplies tab", done, accessBounds(t, tt, "Done"))
	sameRect(t, "cancel on supplies tab", cancel, accessBounds(t, tt, "Cancel"))
}

func TestToastDoesNotReflowContent(t *testing.T) {
	app := newTestApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	tabs := tabBounds(t, tt)
	app.notices.PostError("Couldn't save your changes.")
	tt.Frame()
	if !tt.HasText("Couldn't save your changes.") {
		t.Fatalf("toast not shown; texts: %q", tt.Texts())
	}
	for i, got := range tabBounds(t, tt) {
		sameRect(t, "tab under toast", tabs[i], got)
	}
}

func TestEmptyStateActionSlotReserved(t *testing.T) {
	withAction := false
	view := func(c *ui.Context) {
		ui.Column(c).Fill().Children(func() {
			var action func()
			if withAction {
				action = func() { ui.Button(c, "Retry") }
			}
			emptyState(c, printerIcon, "Nothing here", "Body text.", action)
		})
	}
	tt := ui.NewTester(view, 860, 620)
	title, ok := tt.Find("Nothing here")
	if !ok {
		t.Fatal("empty state title not found")
	}
	withAction = true
	tt.Frame()
	got, ok := tt.Find("Nothing here")
	if !ok {
		t.Fatal("empty state title lost")
	}
	sameRect(t, "empty state title", title, got)
}

// TestSwitchGeometryIs20Tall pins the switch's real size: 36x20 at
// the default spacing. A switch straddling the scroll viewport's
// bottom edge reports only its visible slice (bottom edge on the
// page padding), not a shrunken switch, so only fully on-screen
// switches are measured; how many rows fit above the fold varies
// with the system's font metrics.
func TestSwitchGeometryIs20Tall(t *testing.T) {
	for _, size := range [][2]int{{860, 620}, {640, 620}} {
		for _, tab := range []int{tabPrinters, tabSettings} {
			app, _ := newJobsApp(t, &fakeCanceler{})
			app.tab = tab
			tt := ui.NewTester(app.view, size[0], size[1])
			for _, a := range tt.AccessAll() {
				if a.Role == ui.RoleSwitch && !a.Offscreen && a.Bounds.Y+a.Bounds.H < float32(size[1])-16 && (a.Bounds.W != 36 || a.Bounds.H != 20) {
					t.Errorf("%dx%d tab %d: switch %q is %vx%v, want 36x20",
						size[0], size[1], tab, a.Name, a.Bounds.W, a.Bounds.H)
				}
			}
		}
	}
}
