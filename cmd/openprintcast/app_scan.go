package main

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// printerScanner reads the printers the service lists right now, as
// freshly seeded records. Saved choices are applied later on the UI
// thread. It may be slow, so it runs off the UI thread.
type printerScanner interface {
	Scan() ([]core.PrinterInfo, error)
}

// scanRunner runs work off the UI thread and then done on it.
type scanRunner func(work, done func())

// runOffUIThread is the production scanRunner: work on a goroutine, done
// back on the main thread, where the UI-owned state may be touched.
func runOffUIThread(work, done func()) {
	go func() {
		work()
		mygo.RunOnMain(done)
	}()
}

// scanState is the app's scan state machine, created on first use.
func (a *bridgeApp) scanState() *scanState {
	if a.scans == nil {
		a.scans = newScanState()
	}
	return a.scans
}

// printerScanner is the scanner in use: the injected one, else the
// service over IPC.
func (a *bridgeApp) printerScanner() printerScanner {
	if a.scanner != nil {
		return a.scanner
	}
	return ipcScanner{client: a.client}
}

// ipcScanner asks the engine to re-enumerate its printers: the service
// owns discovery, so Scan Again is a request, not a local enumeration.
type ipcScanner struct{ client *trayClient }

func (s ipcScanner) Scan() ([]core.PrinterInfo, error) {
	var wire []ipcPrinter
	if err := s.client.Call("printers.rescan", nil, &wire); err != nil {
		return nil, err
	}
	return printersFromIPC(wire), nil
}

// scanRunner is the runner in use: the injected one, else a goroutine.
func (a *bridgeApp) scanRunner() scanRunner {
	if a.runScan != nil {
		return a.runScan
	}
	return runOffUIThread
}

// startScan is the entry point of Scan Again, on the UI thread at now. It
// acknowledges at once by entering the busy state, reads the spooler off
// the UI thread and applies the result back on it. It reports false when a
// scan is already running, in which case nothing happens.
func (a *bridgeApp) startScan(now time.Time) bool {
	if !a.scanState().Begin(now) {
		return false
	}
	a.scanSavedAtStart = append([]core.PrinterEntry{}, a.cfg.Printers...)
	a.requestNetCheck(now, false)
	var (
		printers []core.PrinterInfo
		err      error
	)
	scanner := a.printerScanner()
	a.scanRunner()(func() { printers, err = safeScan(scanner) }, func() { a.finishScan(printers, err) })
	return true
}

// safeScan runs the scanner and turns a panic into a failure, so a fault
// in the scan cannot take the app down from its goroutine.
func safeScan(scanner printerScanner) (printers []core.PrinterInfo, err error) {
	defer func() {
		if r := recover(); r != nil {
			printers, err = nil, fmt.Errorf("printer scan panicked: %v", r)
		}
	}()
	return scanner.Scan()
}

// finishScan applies a scan's result on the UI thread, records the outcome
// for the page, and asks the status monitor to poll the new list now, so a
// new printer does not read "Status unknown" until the next poll; the
// compatibility monitor checks again too, as Scan Again is the next step its
// warning names.
func (a *bridgeApp) finishScan(printers []core.PrinterInfo, err error) {
	outcome := a.applyScan(printers, err)
	a.scanState().Finish(outcome)
	if err == nil && !outcome.failed {
		// The engine applied and persisted its saved choices during
		// the rescan; that acknowledgement orders this result against
		// snapshots still in flight, and a fresh snapshot reconciles
		// the mirror (details, verdicts) with the engine.
		a.markMutationAcked()
		a.requestServiceRefresh()
	}
	a.printerStatus.Nudge()
	a.printerCompat.Nudge()
	a.invalidateWindow()
}

// applyScan replaces the printer list with a scan's result and reports
// what changed. The engine's result is authoritative: it already
// overlays and persists the saved choices, so the tray must not replay
// its cached choices back through printers.set — another client's
// newer choice would be overwritten by this tray's stale cache. The
// one exception is a choice changed in this tray while the scan ran,
// which the result cannot reflect yet; only those entries overlay,
// locally, and the refresh after the scan reconciles with the engine.
// A failed scan, or a first empty answer after printers were listed
// (the spooler reports its own failures as an empty list), leaves the
// list and the saved choices alone; a second empty answer in a row is
// believed.
func (a *bridgeApp) applyScan(scanned []core.PrinterInfo, err error) scanOutcome {
	if a.rejectScan(scanned, err) {
		return scanOutcome{failed: true, total: len(a.visibleNames(a.printers))}
	}
	changed := a.changedSavedSinceScan()
	a.scanSavedAtStart = nil // the capture is consumed by this result
	next := applySavedPrinters(scanned, changed)
	orderPrinters(next)
	before, after := a.visibleNames(a.printers), a.visibleNames(next)
	a.printers = next
	a.publishPrintersMirror()
	a.syncTray()
	return diffNames(before, after)
}

// changedSavedSinceScan is the saved printer entries that differ from
// when the running scan began: edits made in this tray mid-scan. With
// no scan in flight it is empty, so a scan result stands as returned.
func (a *bridgeApp) changedSavedSinceScan() []core.PrinterEntry {
	if a.scanSavedAtStart == nil {
		return nil
	}
	before := make(map[string]core.PrinterEntry, len(a.scanSavedAtStart))
	for _, entry := range a.scanSavedAtStart {
		before[windowsNameKey(entry.WindowsName)] = entry
	}
	var changed []core.PrinterEntry
	for _, entry := range a.cfg.Printers {
		if old, ok := before[windowsNameKey(entry.WindowsName)]; !ok || !printerEntryEqual(old, entry) {
			changed = append(changed, entry)
		}
	}
	return changed
}

func printerEntryEqual(a, b core.PrinterEntry) bool {
	if a.WindowsName != b.WindowsName || a.AirPrintName != b.AirPrintName ||
		a.Location != b.Location || a.Enabled != b.Enabled {
		return false
	}
	if (a.VirtualOverride == nil) != (b.VirtualOverride == nil) {
		return false
	}
	return a.VirtualOverride == nil || *a.VirtualOverride == *b.VirtualOverride
}

// rejectScan reports whether a scan result must not replace the list, and
// remembers whether the scan came back empty.
func (a *bridgeApp) rejectScan(scanned []core.PrinterInfo, err error) bool {
	if err != nil {
		componentLogger(componentApp).Warn("printer scan failed", "err", err)
		return true
	}
	empty := len(scanned) == 0
	suspicious := empty && len(a.printers) > 0 && !a.emptyScanSeen
	a.emptyScanSeen = empty
	if suspicious {
		componentLogger(componentApp).Warn("printer scan came back empty; keeping the current list")
	}
	return suspicious
}

// visibleNames is the set of printers the Printers page would list,
// keyed by case-insensitive Windows name.
func (a *bridgeApp) visibleNames(printers []core.PrinterInfo) map[string]struct{} {
	names := make(map[string]struct{}, len(printers))
	for _, p := range printers {
		if a.visiblePrinter(p) {
			names[windowsNameKey(p.WindowsName)] = struct{}{}
		}
	}
	return names
}

// diffNames counts the names that appeared and that went away.
func diffNames(before, after map[string]struct{}) scanOutcome {
	outcome := scanOutcome{total: len(after)}
	for name := range after {
		if _, ok := before[name]; !ok {
			outcome.added++
		}
	}
	for name := range before {
		if _, ok := after[name]; !ok {
			outcome.removed++
		}
	}
	return outcome
}
