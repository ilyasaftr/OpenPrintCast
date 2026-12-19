package main

import (
	"errors"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// Settings saves are field-specific: each action sends only the field
// it changed. Sending the whole cached configuration would replay
// stale values over newer choices another client made between polls —
// a DPI change must never resurrect a printer someone just unshared.

// persistConfigPatch sends one field-specific patch to the engine,
// which owns and persists sharing settings, and saves the UI
// preferences locally.
func (a *bridgeApp) persistConfigPatch(patch configPatch) {
	if !a.trySaveConfigPatch("save config", patch) {
		a.notices.PostError(saveFailedNotice)
	}
}

// trySaveConfigPatch is persistConfigPatch reporting whether it
// worked. A history file the engine could not erase is reported by
// the caller that promised the erasure, not here.
func (a *bridgeApp) trySaveConfigPatch(action string, patch configPatch) bool {
	if err := a.clientCallErr("config.set", patch); err != nil {
		var ipcErr *ipcError
		if !(errors.As(err, &ipcErr) && ipcErr.Code == "history_clear_failed") {
			return false
		}
	}
	return a.saveUIPrefs(action)
}

// saveUIPrefs persists only the per-user UI preferences. It never
// touches the engine, so per-user switches save even while the tray is
// unelevated or disconnected from the service.
func (a *bridgeApp) saveUIPrefs(action string) bool {
	if err := a.store.SaveUIPrefs(a.cfg); err != nil {
		componentLogger(componentConfig).Error("save failed", "action", action, "err", err)
		return false
	}
	return true
}

// renderSettingChanged saves one render setting after syncing the
// model fields into the config copy.
func (a *bridgeApp) renderSettingChanged(patch configPatch) {
	a.cfg.ReversePageOrder = a.reversePageOrder
	a.cfg.AutoRotateToFit = a.autoRotateToFit
	a.cfg.MaxRenderDPI = a.maxRenderDPI
	a.persistConfigPatch(patch)
}

func (a *bridgeApp) reversePageOrderChanged() {
	a.renderSettingChanged(configPatch{ReversePageOrder: &a.reversePageOrder})
}

func (a *bridgeApp) autoRotateToFitChanged() {
	a.renderSettingChanged(configPatch{AutoRotateToFit: &a.autoRotateToFit})
}

func (a *bridgeApp) maxRenderDPIChanged() {
	a.renderSettingChanged(configPatch{MaxRenderDPI: &a.maxRenderDPI})
}

// notifyOnFailureChanged applies the failure-notification switch: it
// updates the announcer at once, then saves through the engine.
func (a *bridgeApp) notifyOnFailureChanged() {
	a.announcer.SetEnabled(a.cfg.NotifyOnFailure)
	a.persistConfigPatch(configPatch{NotifyOnFailure: &a.cfg.NotifyOnFailure})
}

// readSupplyLevelsChanged saves the Read ink and toner levels switch
// through the engine, which applies it to its backend at once (off
// stops all SNMP traffic and drops what was read).
func (a *bridgeApp) readSupplyLevelsChanged() {
	a.persistConfigPatch(configPatch{ReadSupplyLevels: &a.cfg.ReadSupplyLevels})
}

// verboseLoggingChanged applies the verbose-logging switch to the tray
// logger at once and saves it through the engine, which applies it to
// the service logger.
func (a *bridgeApp) verboseLoggingChanged() {
	a.logger().SetVerbose(a.cfg.VerboseLogging)
	a.persistConfigPatch(configPatch{VerboseLogging: &a.cfg.VerboseLogging})
}

// showVirtualPrintersChanged saves the Show virtual printers filter.
func (a *bridgeApp) showVirtualPrintersChanged() {
	a.persistConfigPatch(configPatch{ShowVirtualPrinters: &a.cfg.ShowVirtualPrinters})
	a.syncTray()
}

// persistPrinter sends one printer's customisation to the engine,
// which republishes and persists it keyed by Windows name, so toggles
// and renames survive restarts. Only the edited printer is sent:
// replaying the whole cached list would overwrite another client's
// newer choices for the other printers.
func (a *bridgeApp) persistPrinter(windowsName string) {
	for _, p := range a.printers {
		if p.WindowsName != windowsName {
			continue
		}
		entry := core.PrinterEntry{
			WindowsName:     p.WindowsName,
			AirPrintName:    p.AirPrintName,
			Location:        p.Location,
			Enabled:         p.Enabled,
			VirtualOverride: p.VirtualOverride,
		}
		replaced := false
		for i := range a.cfg.Printers {
			if windowsNameKey(a.cfg.Printers[i].WindowsName) == windowsNameKey(windowsName) {
				a.cfg.Printers[i] = entry
				replaced = true
			}
		}
		if !replaced {
			a.cfg.Printers = append(a.cfg.Printers, entry)
		}
		a.clientCall("printers.set", map[string]any{"printers": []core.PrinterEntry{entry}})
		return
	}
}

// saveConfig writes per-user UI preferences only (language, last tab,
// update choices). Sharing settings go through persistConfigPatch with
// the changed field; there is no whole-config save to fall back to.
func (a *bridgeApp) saveConfig(action string) {
	if !a.trySaveConfig(action) {
		a.notices.PostError(saveFailedNotice)
	}
}

// trySaveConfig is saveConfig reporting whether it worked, for writes
// the user did not ask for.
func (a *bridgeApp) trySaveConfig(action string) bool {
	if !localOnlySave(action) {
		componentLogger(componentConfig).Error("save failed", "action", action,
			"err", "sharing settings must be saved field by field")
		return false
	}
	return a.saveUIPrefs(action)
}

// localOnlySave reports whether a save only touches per-user UI
// preferences, which never go to the engine.
func localOnlySave(action string) bool {
	switch action {
	case "save tab", "save language", "save settings section",
		"save skipped update", "save last update check", "save update switches":
		return true
	}
	return false
}
