package main

import "github.com/ilyasaftr/OpenPrintCast/internal/core"

// persistSettings writes the current render settings back to config.json.
func (a *bridgeApp) persistSettings() {
	a.cfg.ReversePageOrder = a.reversePageOrder
	a.cfg.AutoRotateToFit = a.autoRotateToFit
	a.cfg.MaxRenderDPI = a.maxRenderDPI
	if !a.inClientMode() {
		if backend, ok := a.backend.(renderSettingsSetter); ok {
			backend.SetRenderSettings(renderSettingsFrom(a.cfg))
		}
	}
	a.saveConfig("save config")
}

// notifyOnFailureChanged applies the failure-notification switch: it
// updates the announcer the server goroutine reads, then saves the config.
func (a *bridgeApp) notifyOnFailureChanged() {
	a.announcer.SetEnabled(a.cfg.NotifyOnFailure)
	a.persistSettings()
}

// readSupplyLevelsChanged applies the Read ink and toner levels switch to
// the backend at once (off stops all SNMP traffic and drops what was read),
// then saves the config.
func (a *bridgeApp) readSupplyLevelsChanged() {
	applyReadSupplyLevels(a.backend, a.cfg)
	a.persistSettings()
}

// verboseLoggingChanged applies the verbose-logging switch to the logger
// at once, then saves the config.
func (a *bridgeApp) verboseLoggingChanged() {
	a.logger().SetVerbose(a.cfg.VerboseLogging)
	a.persistSettings()
}

// persistPrinters writes the current per-printer customisation back to the
// config file so toggles and renames survive restarts. Printers are keyed
// by Windows name, so removed printers drop out and new ones appear once.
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
	if a.inClientMode() {
		a.clientCall("printers.set", map[string]any{"printers": entries})
		return
	}
	a.saveConfig("save printers")
}

// saveConfig writes the config file. A failure is logged under action and
// queued as a toast, since the page says changes apply immediately and the
// user would otherwise lose them unknowingly at the next start.
func (a *bridgeApp) saveConfig(action string) {
	if !a.trySaveConfig(action) {
		a.notices.PostError(saveFailedNotice)
	}
}

// trySaveConfig writes the config file and reports whether that worked. A
// failure is only logged, for writes the user did not ask for.
func (a *bridgeApp) trySaveConfig(action string) bool {
	if a.inClientMode() && !localOnlySave(action) {
		// Sharing settings belong to the service; UI preferences in the
		// same struct stay local (saved below either way).
		if !a.clientCall("config.set", patchFromConfig(a.cfg)) {
			return false
		}
	}
	if err := a.store.Save(a.cfg); err != nil {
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
