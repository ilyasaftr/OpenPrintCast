package main

import (
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// Signal accessors for the bridgeApp fields the 1.0 view binds to. Each
// creates its signal on first use, seeded from the plain field, so a
// bridgeApp built as a literal in tests needs no setup. The plain fields
// stay the source of truth: handlers write both, and refresh remakes the
// window body from them.

// revision is bumped by refresh to remake the window body.
func (a *bridgeApp) revision() *ui.Signal[int] {
	if a.uiRev == nil {
		a.uiRev = ui.NewSignal(0)
	}
	return a.uiRev
}

// refresh remakes the window body from current state and asks the window
// to redraw. It replaces the pre-1.0 frame rebuild: call it after a
// handler or background change mutates state the view shows. Text and
// search edits do not call it, so their fields keep focus and caret.
func (a *bridgeApp) refresh() {
	rev := a.revision()
	rev.Set(rev.Peek() + 1)
	if a.win != nil && !a.win.IsDestroyed() {
		a.win.Invalidate()
	}
}

func (a *bridgeApp) tabSignal() *ui.Signal[int] {
	if a.tabSig == nil {
		a.tabSig = ui.NewSignal(a.tab)
	}
	return a.tabSig
}

// setTab switches the shown page, keeping the field, the tab bar signal
// and the remembered tab in step.
func (a *bridgeApp) setTab(tab int) {
	if tab == tabSettings && a.revealUpdates {
		a.revealUpdates, a.settingsSection = false, sectionUpdates
		a.sectionSignal().Set(sectionUpdates)
	}
	a.tab = tab
	a.tabSignal().Set(tab)
	a.markFailuresSeenOnJobsTab()
	a.rememberTab()
	a.refresh()
}

func (a *bridgeApp) sectionSignal() *ui.Signal[string] {
	if a.sectionSig == nil {
		a.sectionSig = ui.NewSignal(sectionIDOrDefault(a.settingsSection))
	}
	return a.sectionSig
}

func (a *bridgeApp) querySignal() *ui.Signal[string] {
	if a.querySig == nil {
		a.querySig = ui.NewSignal(a.printerQuery)
	}
	return a.querySig
}

func (a *bridgeApp) showVirtualSignal() *ui.Signal[bool] {
	if a.showVirtualSig == nil {
		a.showVirtualSig = ui.NewSignal(a.cfg.ShowVirtualPrinters)
	}
	return a.showVirtualSig
}

func (a *bridgeApp) dialogSignal() *ui.Signal[bool] {
	if a.dialogSig == nil {
		a.dialogSig = ui.NewSignal(a.printerDialogOpen)
	}
	return a.dialogSig
}

func (a *bridgeApp) sheetTabSignal() *ui.Signal[int] {
	if a.sheetTabSig == nil {
		a.sheetTabSig = ui.NewSignal(a.sheetTab)
	}
	return a.sheetTabSig
}

func (a *bridgeApp) draftNameSignal() *ui.Signal[string] {
	if a.draftNameSig == nil {
		a.draftNameSig = ui.NewSignal(a.draftName)
	}
	return a.draftNameSig
}

func (a *bridgeApp) draftLocationSignal() *ui.Signal[string] {
	if a.draftLocSig == nil {
		a.draftLocSig = ui.NewSignal(a.draftLocation)
	}
	return a.draftLocSig
}

func (a *bridgeApp) draftVirtualSignal() *ui.Signal[bool] {
	if a.draftVirtSig == nil {
		a.draftVirtSig = ui.NewSignal(a.draftVirtual)
	}
	return a.draftVirtSig
}

// jobsSignal is the Jobs table's items. Its timer sets a fresh slice;
// the table keeps its scroll and rows by key.
func (a *bridgeApp) jobsSignal() *ui.Signal[[]core.JobEntry] {
	if a.jobsSig == nil {
		var jobs []core.JobEntry
		if a.shared != nil && a.shared.Jobs != nil {
			jobs = newestFirst(a.shared.Jobs.List())
		}
		a.jobsSig = ui.NewSignalFunc[[]core.JobEntry](jobs, nil)
	}
	return a.jobsSig
}

// boolSwitch draws a switch bound to a plain bool field: the signal is
// seeded from the field each time the body is made, and a user toggle
// writes the field back before changed runs. label is the accessible
// name; the visible label sits in the row, as before.
func boolSwitch(value *bool, label string, changed func()) ui.Element {
	sig := ui.NewSignal(*value)
	return ui.Switch(sig, "").Label(label).OnChange(func() {
		*value = sig.Peek()
		if changed != nil {
			changed()
		}
	})
}

// scheduleWake replaces the wake timer in slot with one running fn after
// d. Tick functions call it on every body remake; cancelling the previous
// timer first keeps exactly one pending.
func scheduleWake(slot *func(), d time.Duration, fn func()) {
	if *slot != nil {
		(*slot)()
	}
	*slot = ui.Current().After(d, fn)
}
