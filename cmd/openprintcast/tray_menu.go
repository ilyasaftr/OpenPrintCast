package main

import (
	"github.com/egoist/mygo"
)

// Tray menu labels.
const (
	trayOpenLabel     = "Open " + appTitle
	trayPauseLabel    = "Pause Sharing"
	trayResumeLabel   = "Resume Sharing"
	trayPrintersLabel = "Printers"
	trayNoPrinters    = "No printers found"
	trayUpdatesLabel  = "Check for Updates…"
	trayOpenLogLabel  = "Open Log File"
)

// trayPrinter is one Windows printer as the tray menu lists it.
type trayPrinter struct {
	name   string
	shared bool
}

// trayModel is everything the tray menu shows, free of app state.
type trayModel struct {
	paused   bool
	printers []trayPrinter
	// setupLabel, when set, is the service setup action shown while
	// disconnected (Install/Start/Repair Service).
	setupLabel string
	// printersDisabled shows the cached printers read-only: while the
	// tray cannot reach the engine that owns sharing (disconnected,
	// not standalone fallback), a checkbox click would flip local
	// state the engine never accepted.
	printersDisabled bool
}

// trayActions is what the tray menu can ask the app to do.
type trayActions interface {
	show()
	togglePaused()
	setPrinterShared(windowsName string, shared bool)
	checkForUpdates()
	openLog()
	startServiceSetup()
}

// trayItems builds the menu items for m; clicks go to act. It is pure so
// the menu can be inspected without an app or a tray.
func trayItems(m trayModel, act trayActions) []*mygo.MenuItem {
	return trayItemsLocalized("", m, act)
}

func trayItemsLocalized(locale string, m trayModel, act trayActions) []*mygo.MenuItem {
	items := []*mygo.MenuItem{
		{Label: localizeFormat(locale, "Open %s", appTitle), Click: func(*mygo.MenuItem, *mygo.Window) { act.show() }},
	}
	if m.setupLabel != "" {
		items = append(items, &mygo.MenuItem{
			Label: localize(locale, m.setupLabel),
			Click: func(*mygo.MenuItem, *mygo.Window) { act.startServiceSetup() },
		})
	} else {
		items = append(items, pauseItemLocalized(locale, m.paused, act))
	}
	return append(items,
		mygo.Separator(),
		&mygo.MenuItem{Label: localize(locale, trayPrintersLabel), Submenu: printerItemsLocalized(locale, m.printers, m.printersDisabled, act)},
		mygo.Separator(),
		&mygo.MenuItem{Label: localize(locale, trayUpdatesLabel), Click: func(*mygo.MenuItem, *mygo.Window) { act.checkForUpdates() }},
		&mygo.MenuItem{Label: localize(locale, trayOpenLogLabel), Click: func(*mygo.MenuItem, *mygo.Window) { act.openLog() }},
		mygo.Separator(),
		&mygo.MenuItem{Role: mygo.RoleQuit},
	)
}

func pauseItemLocalized(locale string, paused bool, act trayActions) *mygo.MenuItem {
	label := trayPauseLabel
	if paused {
		label = trayResumeLabel
	}
	return &mygo.MenuItem{
		Label: localize(locale, label),
		Click: func(*mygo.MenuItem, *mygo.Window) { act.togglePaused() },
	}
}

func printerItemsLocalized(locale string, printers []trayPrinter, disabled bool, act trayActions) []*mygo.MenuItem {
	if len(printers) == 0 {
		return []*mygo.MenuItem{{Label: localize(locale, trayNoPrinters), Disabled: true}}
	}
	items := make([]*mygo.MenuItem, 0, len(printers))
	for _, p := range printers {
		items = append(items, printerItem(p, disabled, act))
	}
	return items
}

// printerItem is the sharing checkbox of one printer; a click flips the
// state the menu was built with. Disabled, it shows the cached state
// read-only while the engine is unreachable.
func printerItem(p trayPrinter, disabled bool, act trayActions) *mygo.MenuItem {
	return &mygo.MenuItem{
		Label:    p.name,
		Type:     mygo.MenuItemCheckbox,
		Checked:  p.shared,
		Disabled: disabled,
		Click:    func(*mygo.MenuItem, *mygo.Window) { act.setPrinterShared(p.name, !p.shared) },
	}
}

// trayModel snapshots the state the tray menu shows: the printers the
// Printers page lists, with their sharing state.
func (a *bridgeApp) trayModel() trayModel {
	m := trayModel{paused: a.paused}
	if !a.clientConnected() || a.fallbackActive() {
		m.setupLabel = a.setupLabel()
	}
	// Standalone fallback shares from this app, so its checkboxes stay
	// live; only a disconnected tray has no engine to accept a flip.
	m.printersDisabled = !a.clientConnected() && !a.fallbackActive()
	for _, p := range a.printers {
		if a.visiblePrinter(p) {
			m.printers = append(m.printers, trayPrinter{name: p.WindowsName, shared: p.Enabled})
		}
	}
	return m
}

// trayMenu builds the menu for the current state. mygo menus are
// snapshots, so syncTray swaps in a fresh one whenever sharing changes.
func (a *bridgeApp) trayMenu() *mygo.Menu {
	return mygo.NewMenu(trayItemsLocalized(a.currentLocale(), a.trayModel(), a))
}
