package main

import (
	"github.com/egoist/mygo/ui"
)

// Diagnostics group wording; noLogFileText shows when no log is written.
const (
	verboseLoggingLabel  = "Verbose logging"
	verboseLoggingDetail = "Record extra detail to help diagnose problems."
	noLogFileText        = "Not available"
)

// startupGroup holds the Start with Windows switch; the login item applies it.
func (a *bridgeApp) startupGroup() {
	c := ui.Current()
	groupHeader("Startup", nil)
	listGroupInset(settingInset, func() {
		settingRow(startWithWindowsLabel, startWithWindowsDetail, func() {
			boolSwitch(&a.openAtLogin, localize(c.Locale(), startWithWindowsLabel), func() {
				a.openAtLoginChanged()
			})
		})
	})
}

// networkGroup holds the Network check row: whether other devices can
// reach this PC.
func (a *bridgeApp) networkGroup() {
	groupHeader("Connection", nil)
	listGroupInset(settingInset, func() { a.networkCheckRow() })
}

// diagnosticsGroup holds the verbose-logging switch; it saves on change.
func (a *bridgeApp) diagnosticsGroup() {
	c := ui.Current()
	groupHeader("Diagnostics", nil)
	listGroupInset(settingInset, func() {
		settingRow(verboseLoggingLabel, verboseLoggingDetail, func() {
			boolSwitch(&a.cfg.VerboseLogging, localize(c.Locale(), verboseLoggingLabel), func() {
				a.verboseLoggingChanged()
			})
		})
	})
}
