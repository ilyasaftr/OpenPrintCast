package main

import (
	"errors"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// persistSettings sends the sharing settings to the service, which owns
// and persists them, and saves the UI preferences locally.
func (a *bridgeApp) persistSettings() {
	a.cfg.ReversePageOrder = a.reversePageOrder
	a.cfg.AutoRotateToFit = a.autoRotateToFit
	a.cfg.MaxRenderDPI = a.maxRenderDPI
	a.saveConfig("save config")
}

// notifyOnFailureChanged applies the failure-notification switch: it
// updates the announcer at once, then saves through the service.
func (a *bridgeApp) notifyOnFailureChanged() {
	a.announcer.SetEnabled(a.cfg.NotifyOnFailure)
	a.persistSettings()
}

// readSupplyLevelsChanged saves the Read ink and toner levels switch
// through the service, which applies it to its backend at once (off
// stops all SNMP traffic and drops what was read).
func (a *bridgeApp) readSupplyLevelsChanged() {
	a.persistSettings()
}

// verboseLoggingChanged applies the verbose-logging switch to the tray
// logger at once and saves it through the service, which applies it to
// the service logger.
func (a *bridgeApp) verboseLoggingChanged() {
	a.logger().SetVerbose(a.cfg.VerboseLogging)
	a.persistSettings()
}

// persistPrinters sends the per-printer customisation to the service,
// which republishes and persists it keyed by Windows name, so toggles
// and renames survive restarts.
func (a *bridgeApp) persistPrinters() {
	entries := make([]core.PrinterEntry, 0, len(a.printers))
	for _, p := range a.printers {
		entries = append(entries, core.PrinterEntry{
			WindowsName:     p.WindowsName,
			AirPrintName:    p.AirPrintName,
			Location:        p.Location,
			Enabled:         p.Enabled,
			VirtualOverride: p.VirtualOverride,
		})
	}
	a.cfg.Printers = entries
	a.clientCall("printers.set", map[string]any{"printers": entries})
}

// saveConfig writes the settings. Sharing settings go to the service;
// UI preferences stay in the per-user file. A failure is logged under
// action and queued as a toast, since the page says changes apply
// immediately and the user would otherwise lose them unknowingly.
func (a *bridgeApp) saveConfig(action string) {
	if !a.trySaveConfig(action) {
		a.notices.PostError(saveFailedNotice)
	}
}

// trySaveConfig is saveConfig reporting whether it worked, for writes
// the user did not ask for. A history file the service could not erase
// is reported by the caller that promised the erasure, not here.
func (a *bridgeApp) trySaveConfig(action string) bool {
	if !localOnlySave(action) {
		if err := a.clientCallErr("config.set", patchFromConfig(a.cfg)); err != nil {
			var ipcErr *ipcError
			if !(errors.As(err, &ipcErr) && ipcErr.Code == "history_clear_failed") {
				return false
			}
		}
	}
	if err := a.store.SaveUIPrefs(a.cfg); err != nil {
		componentLogger(componentConfig).Error("save failed", "action", action, "err", err)
		return false
	}
	return true
}

// localOnlySave reports whether a save only touches per-user UI
// preferences, which never go to the service.
func localOnlySave(action string) bool {
	switch action {
	case "save tab", "save language", "save settings section",
		"save skipped update", "save last update check":
		return true
	}
	return false
}
