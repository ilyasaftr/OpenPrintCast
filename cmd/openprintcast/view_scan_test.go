package main

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// scanViewApp is a Printers page whose scan finds one new printer.
func scanViewApp(t *testing.T) (*bridgeApp, *fakeScanner, *heldScan) {
	t.Helper()
	return scanTestApp(t, listed(epson, pdf, "Brother HL")...)
}

func scanButtonInfo(t *testing.T, tt *ui.Tester, name string) ui.AccessInfo {
	t.Helper()
	info, ok := tt.AccessByRole(ui.RoleButton, name)
	if !ok {
		t.Fatalf("no button named %q; texts: %q", name, tt.Texts())
	}
	return info
}

func TestScanButtonIdleIsAnAvailableButton(t *testing.T) {
	app, _, _ := scanViewApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	info := scanButtonInfo(t, tt, "Scan Again")
	if info.Disabled || info.Busy || !tt.HasText("Scan Again") || tt.HasText("Scanning…") {
		t.Fatalf("idle button = %+v; texts: %q", info, tt.Texts())
	}
	if info.Description == "" {
		t.Fatal("the idle button has no tooltip")
	}
	snapshot(t, tt, "scan-idle")
}

func TestScanButtonAcknowledgesTheClickAtOnce(t *testing.T) {
	for _, size := range [][2]int{{860, 620}, {640, 460}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			app, scanner, held := scanViewApp(t)
			tt := ui.NewTester(app.view, size[0], size[1])
			idle := scanButtonInfo(t, tt, "Scan Again")
			if err := tt.Click("Scan Again"); err != nil {
				t.Fatal(err)
			}
			busy := scanButtonInfo(t, tt, "Scanning for printers")
			if !busy.Busy || !busy.Disabled {
				t.Fatalf("the button is not busy and unavailable right after the click: %+v", busy)
			}
			if size[0] >= widePrintersWidth && !tt.HasText("Scanning…") {
				t.Fatalf("no Scanning… label; texts: %q", tt.Texts())
			}
			if busy.Bounds != idle.Bounds {
				t.Fatalf("the toolbar shifted: %v -> %v", idle.Bounds, busy.Bounds)
			}
			if !held.pending() || scanner.calls != 0 {
				t.Fatal("the scan did not wait for its runner")
			}
			if !tt.HasText("Scanning for printers…") {
				t.Fatalf("no inline status; texts: %q", tt.Texts())
			}
			snapshot(t, tt, fmt.Sprintf("scan-busy-%d", size[0]))
			tt.SetDark(true)
			snapshot(t, tt, fmt.Sprintf("scan-busy-dark-%d", size[0]))
		})
	}
}

func TestScanButtonKeepsTheKeyboardFocusWhileBusy(t *testing.T) {
	app, _, _ := scanViewApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	if err := tt.Click("Scan Again"); err != nil {
		t.Fatal(err)
	}
	if info := scanButtonInfo(t, tt, "Scanning for printers"); !info.Focusable || !info.Focused {
		t.Fatalf("the busy button lost the focus: %+v", info)
	}
}

func TestRepeatedClicksWhileScanningStartOneScan(t *testing.T) {
	app, scanner, held := scanViewApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	for i := 0; i < 4; i++ {
		_ = tt.Click("Scanning for printers")
		if i == 0 {
			_ = tt.Click("Scan Again")
		}
	}
	tt.Key(0, ui.KeyF5)
	completeScan(tt, held)
	if scanner.calls != 1 {
		t.Fatalf("scanner ran %d times, want 1", scanner.calls)
	}
}

func TestScanResultAppearsOnlyAfterTheMinimumBusyTime(t *testing.T) {
	app, _, held := scanViewApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	if err := tt.Click("Scan Again"); err != nil {
		t.Fatal(err)
	}
	completeScan(tt, held) // the spooler answers in no time
	if !scanButtonInfoBusy(tt) || tt.HasText("1 new printer added") {
		t.Fatalf("a scan that took 0 ms showed its result at once; texts: %q", tt.Texts())
	}
	if !tt.HasText("Brother HL") {
		t.Fatal("the list did not update as soon as the scan had its answer")
	}
	tt.Advance(scanMinBusy - 10*time.Millisecond)
	if !scanButtonInfoBusy(tt) {
		t.Fatal("the busy state ended before the minimum time")
	}
	tt.Advance(10 * time.Millisecond)
	if scanButtonInfoBusy(tt) || !tt.HasText("1 new printer added") {
		t.Fatalf("no result after the minimum time; texts: %q", tt.Texts())
	}
	snapshot(t, tt, "scan-result")
	tt.SetDark(true)
	snapshot(t, tt, "scan-result-dark")
	tt.SetSize(640, 460)
	snapshot(t, tt, "scan-result-dark-640")
	tt.SetDark(false)
	snapshot(t, tt, "scan-result-640")
}

// completeScan finishes the held scan and draws the frame that the app's
// invalidateWindow asks for, as the real window would.
func completeScan(tt *ui.Tester, held *heldScan) {
	held.finish()
	tt.Frame()
}

func scanButtonInfoBusy(tt *ui.Tester) bool {
	info, ok := tt.AccessByRole(ui.RoleButton, "Scanning for printers")
	return ok && info.Busy
}

func TestScanResultFadesButAFailureStays(t *testing.T) {
	app, scanner, held := scanViewApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	_ = tt.Click("Scan Again")
	completeScan(tt, held)
	tt.Advance(scanMinBusy)
	tt.Advance(scanResultVisible)
	if tt.HasText("1 new printer added") {
		t.Fatalf("the result never faded; texts: %q", tt.Texts())
	}

	scanner.err = fmt.Errorf("spooler stopped")
	_ = tt.Click("Scan Again")
	completeScan(tt, held)
	tt.Advance(scanMinBusy)
	tt.Advance(time.Hour)
	if !tt.HasText(scanFailedText) {
		t.Fatalf("the failure faded; texts: %q", tt.Texts())
	}
	snapshot(t, tt, "scan-failed")
	tt.SetDark(true)
	snapshot(t, tt, "scan-failed-dark")
	tt.SetSize(640, 460)
	snapshot(t, tt, "scan-failed-dark-640")
}

func TestScanKeepsSearchTextAndOtherState(t *testing.T) {
	app, _, held := scanViewApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	if err := tt.Click("Find a printer"); err != nil {
		t.Fatal(err)
	}
	tt.Type("brother")
	if !tt.HasText("No printers match your search. Try another name or location.") {
		t.Fatalf("setup: Brother is not listed yet; texts: %q", tt.Texts())
	}
	_ = tt.Click("Scan Again")
	completeScan(tt, held)
	tt.Advance(scanMinBusy)
	if app.printerQuery != "brother" || !tt.HasText("Brother HL") || tt.HasText("EPSON L3210 Series") {
		t.Fatalf("scan lost the search %q; texts: %q", app.printerQuery, tt.Texts())
	}
	if !tt.HasText("1 new printer added") {
		t.Fatalf("no result next to the filtered list; texts: %q", tt.Texts())
	}
}

func TestScanAnnouncesToScreenReaders(t *testing.T) {
	app, _, held := scanViewApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	_ = tt.Click("Scan Again")
	if got := tt.Announcements(); !slices.Equal(got, []string{scanBusyText}) {
		t.Fatalf("announced %q when the scan started", got)
	}
	completeScan(tt, held)
	if got := tt.Announcements(); len(got) != 0 {
		t.Fatalf("announced %q before the result was shown", got)
	}
	tt.Advance(scanMinBusy)
	if got := tt.Announcements(); !slices.Equal(got, []string{"1 new printer added"}) {
		t.Fatalf("announced %q when the result showed", got)
	}
}

func TestScanFailureIsShownAndTheListStays(t *testing.T) {
	app, scanner, held := scanViewApp(t)
	scanner.err = fmt.Errorf("spooler stopped")
	tt := ui.NewTester(app.view, 860, 620)
	_ = tt.Click("Scan Again")
	completeScan(tt, held)
	tt.Advance(scanMinBusy)
	if !tt.HasText(scanFailedText) || !tt.HasText("EPSON L3210 Series") || len(app.printers) != 2 {
		t.Fatalf("failure not shown or the list changed; texts: %q", tt.Texts())
	}
	if got := tt.Announcements(); !slices.Contains(got, scanFailedText) {
		t.Fatalf("failure not announced: %q", got)
	}
}

func TestScanShortcuts(t *testing.T) {
	for name, press := range map[string]func(*ui.Tester){
		"F5":     func(tt *ui.Tester) { tt.Key(0, ui.KeyF5) },
		"Ctrl+R": func(tt *ui.Tester) { tt.Key(ui.Cmd, ui.KeyR) },
	} {
		t.Run(name, func(t *testing.T) {
			app, _, held := scanViewApp(t)
			tt := ui.NewTester(app.view, 860, 620)
			press(tt)
			if !held.pending() || !app.scanState().Busy() {
				t.Fatalf("%s did not start a scan", name)
			}
		})
	}
	app, _, _ := scanViewApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	info := scanButtonInfo(t, tt, "Scan Again")
	if len(info.KeyShortcuts) == 0 {
		t.Fatalf("the button does not announce its shortcuts: %+v", info)
	}
}

func TestCtrlFFocusesTheSearchField(t *testing.T) {
	app, _, _ := scanViewApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	if tt.Focused("Find a printer") {
		t.Fatal("setup: the search field already has the focus")
	}
	tt.Key(ui.Cmd, ui.KeyF)
	if !tt.Focused("Find a printer") {
		t.Fatal("Ctrl+F did not focus the search field")
	}
	tt.Type("epson")
	if app.printerQuery != "epson" {
		t.Fatalf("typing after Ctrl+F gave %q", app.printerQuery)
	}
}

func TestScanTooltipsTellTheState(t *testing.T) {
	app, _, _ := scanViewApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	_ = tt.Click("Scan Again")
	busy := scanButtonInfo(t, tt, "Scanning for printers")
	if busy.Description != scanButtonBusyTip {
		t.Fatalf("busy tooltip = %q", busy.Description)
	}
}

func TestNewPrinterAppearsWithAStatusAfterAScan(t *testing.T) {
	app, _, held := scanViewApp(t)
	app.printerStatus = newStatusMonitor(fakeStatusSource{}, nil)
	tt := ui.NewTester(app.view, 860, 620)
	_ = tt.Click("Scan Again")
	completeScan(tt, held)
	if _, ok := app.printerStatus.Condition("Brother HL"); ok {
		t.Fatal("setup: the monitor already knows the printer")
	}
	select {
	case <-app.printerStatus.wake:
	default:
		t.Fatal("the scan did not ask the monitor to poll")
	}
	if !slices.Contains(windowsNames(app.printers), "Brother HL") {
		t.Fatalf("printers = %v", windowsNames(app.printers))
	}
	_ = core.PrinterInfo{}
}

// boundsOf finds a text's box or fails the test.
func boundsOf(t *testing.T, tt *ui.Tester, text string) ui.Rect {
	t.Helper()
	r, ok := tt.Find(text)
	if !ok {
		t.Fatalf("no %q on screen; texts: %q", text, tt.Texts())
	}
	return r
}

// scanSlotWidth measures the scan label slot in a locale, through a
// throwaway view: the slot is sized from the localized labels, so a
// test cannot hard-code it.
func scanSlotWidth(t *testing.T, locale string) (slot, gap float32) {
	t.Helper()
	tt := ui.NewTester(func(c *ui.Context) {
		slot = scanLabelSlotWidth(c)
		gap = c.Theme().Space(1.5) // the button's icon-to-label gap
		ui.Text(c, "x")
	}, 400, 200)
	tt.SetLocale(locale)
	tt.Frame()
	if slot <= 0 {
		t.Fatalf("scan label slot in %q measured %v", locale, slot)
	}
	return slot, gap
}

// TestScanBusyStateDoesNotShiftThePage is the layout-shift regression
// test for clicking Scan Again: the button's own box, its toolbar
// neighbors, the shared count beside the scan caption, and the rows
// below must keep identical bounds idle, busy, showing the result,
// and after the result fades. The busy label must also sit exactly
// where the fixed-width slot puts it — the same slot the idle label
// occupies — so the icon and label do not jump sideways inside the
// button when the wording changes.
func TestScanBusyStateDoesNotShiftThePage(t *testing.T) {
	for _, size := range [][2]int{{1474, 1070}, {860, 620}, {640, 460}} {
		t.Run(fmt.Sprintf("%dx%d", size[0], size[1]), func(t *testing.T) {
			app, _, held := scanViewApp(t)
			tt := ui.NewTester(app.view, size[0], size[1])
			neighbors := []string{"Find a printer", "Show virtual printers", epson, pdf, "Destinations"}
			idle := map[string]ui.Rect{}
			for _, name := range neighbors {
				idle[name] = boundsOf(t, tt, name)
			}
			idleButton := scanButtonInfo(t, tt, "Scan Again").Bounds
			idleCount := boundsOf(t, tt, "1 of 2 shared")
			if idleButton.H != idle["Find a printer"].H || idleButton.Y != idle["Find a printer"].Y {
				t.Fatalf("scan button %v does not match the toolbar row height at %v", idleButton, idle["Find a printer"])
			}

			if err := tt.Click("Scan Again"); err != nil {
				t.Fatal(err)
			}
			if got := scanButtonInfo(t, tt, "Scanning for printers").Bounds; got != idleButton {
				t.Fatalf("scan button moved: %v -> %v", idleButton, got)
			}
			for _, name := range neighbors {
				if got := boundsOf(t, tt, name); got != idle[name] {
					t.Errorf("%q moved while scanning: %v -> %v", name, idle[name], got)
				}
			}
			if got := boundsOf(t, tt, "1 of 2 shared"); got != idleCount {
				t.Errorf("shared count moved when the scan caption appeared: %v -> %v", idleCount, got)
			}
			if size[0] >= widePrintersWidth {
				slot, gap := scanSlotWidth(t, "en")
				label := boundsOf(t, tt, "Scanning…")
				// Centered icon+gap+slot group: the label starts
				// after the icon and the button's gap, at the same x
				// the idle label's slot starts.
				wantX := idleButton.X + (scanButtonWideWidth-(scanIconSize+gap+slot))/2 + scanIconSize + gap
				if label.X != wantX || label.W != slot {
					t.Errorf("busy label at %v, want x %v width %v (the idle label's slot)", label, wantX, slot)
				}
			}

			completeScan(tt, held)
			tt.Advance(scanMinBusy)
			if got := boundsOf(t, tt, "3 of 3 shared"); got != idleCount {
				t.Errorf("shared count moved when it gained a printer: %v -> %v", idleCount, got)
			}
			if got := boundsOf(t, tt, epson); got != idle[epson] {
				t.Errorf("first row moved when the result showed: %v -> %v", idle[epson], got)
			}
			tt.Advance(scanResultVisible)
			if got := boundsOf(t, tt, "3 of 3 shared"); got != idleCount {
				t.Errorf("shared count moved when the result faded: %v -> %v", idleCount, got)
			}
			if got := boundsOf(t, tt, epson); got != idle[epson] {
				t.Errorf("first row moved when the result faded: %v -> %v", idle[epson], got)
			}
		})
	}
}

// TestScanLabelSlotFitsLongLocales checks a locale whose idle label
// is wider than the button's inner width: the slot caps at the inner
// width, the label ellipsizes inside it, and the busy label still
// starts at the slot's x instead of re-centering.
func TestScanLabelSlotFitsLongLocales(t *testing.T) {
	app, _, _ := scanViewApp(t)
	tt := ui.NewTester(app.view, 860, 620)
	tt.SetLocale("fr")
	tt.Frame()
	button := scanButtonInfo(t, tt, "Rechercher à nouveau").Bounds
	if err := tt.Click("Rechercher à nouveau"); err != nil {
		t.Fatal(err)
	}
	if got := scanButtonInfo(t, tt, "Recherche des imprimantes").Bounds; got != button {
		t.Fatalf("fr scan button moved: %v -> %v", button, got)
	}
	slot, gap := scanSlotWidth(t, "fr")
	label := boundsOf(t, tt, "Recherche…")
	wantX := button.X + (scanButtonWideWidth-(scanIconSize+gap+slot))/2 + scanIconSize + gap
	if label.X != wantX || label.W != slot {
		t.Errorf("fr busy label at %v, want x %v width %v", label, wantX, slot)
	}
	if label.X+label.W > button.X+button.W {
		t.Errorf("fr busy label %v escapes the button %v", label, button)
	}
}
