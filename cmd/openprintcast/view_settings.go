package main

import (
	"fmt"
	"math"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	bridgenet "github.com/ilyasaftr/OpenPrintCast/internal/net"
)

// Settings page metrics.
const (
	dpiStep       = 10
	dpiFieldWidth = 120
)

// Printing group wording for the supply-level switch.
const (
	readSupplyLevelsLabel  = "Read ink and toner levels"
	readSupplyLevelsDetail = "Ask network printers for their supply levels over SNMP. Needed for ink and toner levels on iPhone and Mac."
)

// Notifications group wording.
const (
	notifyOnFailureLabel  = "Notify when a print job fails"
	notifyOnFailureDetail = "Show a notification when a print job fails. Not shown while sharing is paused."
	// What the row says instead when the system refuses notifications.
	notifyBlockedDetail     = "Windows is blocking notifications for " + appTitle + ". Allow them in Windows Settings > System > Notifications."
	notifyUnsupportedDetail = "Notifications aren't available on this system."
)

// History group wording.
const (
	keepJobHistoryLabel  = "Keep job history"
	keepJobHistoryDetail = "Remember finished jobs after you quit. File and user names stay on this PC."
	keepJobHistoryFooter = "Clear Finished on the Jobs page also removes them from this file."
)

// printingSettingsGroup holds the render settings; each control saves on change.
func (a *bridgeApp) printingSettingsGroup() {
	c := ui.Current()
	groupHeader("Printing", nil)
	listGroupInset(settingInset,
		func() {
			settingRow("Reverse page order", "Print pages last to first, for printers that stack paper face up.", func() {
				a.settingSwitch(&a.reversePageOrder, "Reverse page order")
			})
		},
		func() {
			settingRow("Auto-rotate to fit", "Rotate pages to match the paper orientation.", func() {
				a.settingSwitch(&a.autoRotateToFit, "Auto-rotate to fit")
			})
		},
		func() {
			settingRow(readSupplyLevelsLabel, readSupplyLevelsDetail, func() {
				boolSwitch(&a.cfg.ReadSupplyLevels, localize(c.Locale(), readSupplyLevelsLabel), func() {
					a.readSupplyLevelsChanged()
				})
			})
		},
		func() {
			settingRow("Maximum quality",
				localizeFormat(c.Locale(), "From %d to %d DPI. Higher is sharper but slower to print.", core.MinRenderDPI, core.MaxRenderDPI),
				func() { a.qualityControl() })
		})
	groupFooter("Changes apply immediately.", s.Palette.TextMuted)
}

func (a *bridgeApp) languageGroup() {
	c := ui.Current()
	groupHeader("Language", nil)
	listGroupInset(settingInset, func() {
		settingRow("Language", "Choose the language used by OpenPrintCast.", func() {
			selected := ui.NewSignal(localize(c.Locale(), languageChoiceLabel(a.cfg.Language)))
			ui.Select(selected, languageLabels(c.Locale())).Label(localize(c.Locale(), "Language")).OnChange(func() {
				a.changeLanguage(languageIDForLabel(c.Locale(), selected.Peek()))
				a.refresh()
			})
		})
	})
}

func (a *bridgeApp) changeLanguage(id string) {
	a.cfg.Language = normalizeLanguage(id)
	mygo.App.SetLocale(localeTag(a.cfg.Language))
	a.saveConfig("save language")
	a.syncTray()
}

// settingSwitch is a switch bound to a render setting that persists on change.
func (a *bridgeApp) settingSwitch(value *bool, label string) {
	c := ui.Current()
	boolSwitch(value, localize(c.Locale(), label), func() {
		a.persistSettings()
	})
}

// qualityControl is the DPI number field; out-of-range input is clamped.
func (a *bridgeApp) qualityControl() {
	c := ui.Current()
	dpi := ui.NewSignal(float64(a.maxRenderDPI))
	ui.NumberInput(dpi, core.MinRenderDPI, core.MaxRenderDPI, dpiStep).Label(localize(c.Locale(), "Maximum quality in DPI")).Style(s.Width(dpiFieldWidth)).OnChange(func() {
		a.maxRenderDPI = core.ClampRenderDPI(int(math.Round(dpi.Peek())))
		a.persistSettings()
	})
	translatedText("DPI").Style(s.TextColor(s.Palette.TextMuted))
}

// notificationsGroup holds the failure-notification switch; it saves on change.
func (a *bridgeApp) notificationsGroup() {
	c := ui.Current()
	groupHeader("Notifications", nil)
	listGroupInset(settingInset, func() {
		settingRow(notifyOnFailureLabel, localizedNotifyDetail(c.Locale(), a.notifyHealth), func() {
			boolSwitch(&a.cfg.NotifyOnFailure, localize(c.Locale(), notifyOnFailureLabel), func() {
				a.notifyOnFailureChanged()
			})
		})
	})
}

func localizedNotifyDetail(locale string, r notificationStatusReader) string {
	if r == nil {
		return localize(locale, notifyOnFailureDetail)
	}
	switch r.Status() {
	case notificationsBlocked:
		return localizeFormat(locale, "Windows is blocking notifications for %s. Allow them in Windows Settings > System > Notifications.", appTitle)
	case notificationsUnsupported:
		return localize(locale, notifyUnsupportedDetail)
	default:
		return localize(locale, notifyOnFailureDetail)
	}
}

// notifyDetail is the explanation under the notification switch: the
// normal one, or what to do when the system refuses notifications. A nil
// reader means nothing is known to be wrong.
func notifyDetail(r notificationStatusReader) string {
	if r == nil {
		return notifyOnFailureDetail
	}
	switch r.Status() {
	case notificationsBlocked:
		return notifyBlockedDetail
	case notificationsUnsupported:
		return notifyUnsupportedDetail
	default:
		return notifyOnFailureDetail
	}
}

// historyGroup holds the Keep job history switch; it saves on change.
func (a *bridgeApp) historyGroup() {
	c := ui.Current()
	groupHeader("History", nil)
	listGroupInset(settingInset, func() {
		settingRow(keepJobHistoryLabel, keepJobHistoryDetail, func() {
			boolSwitch(&a.cfg.KeepJobHistory, localize(c.Locale(), keepJobHistoryLabel), func() {
				a.keepJobHistoryChanged()
				// A failed erase queues a notice; remake the body
				// so showNotices presents it now, not at the next
				// unrelated refresh.
				a.refresh()
			})
		})
	})
	groupFooter(keepJobHistoryFooter, s.Palette.TextMuted)
}

// computerGroup shows how other devices reach this PC.
func (a *bridgeApp) computerGroup() {
	groupHeader("This Computer", nil)
	address := "Not connected to a network"
	if ip := a.lanIP(); ip != "" {
		address = fmt.Sprintf("%s:%d", ip, bridgenet.DefaultPort)
	}
	listGroupInset(settingInset,
		func() { valueRow("Name", a.host) },
		func() { valueRow("Address", address) })
	groupFooter("If a device can't find this PC automatically, add a printer by its address.", s.Palette.TextMuted)
}

// aboutGroup shows the version and where settings and the log are stored.
// The log path is asked at each body remake: the current file changes over time.
func (a *bridgeApp) aboutGroup() {
	// The log file rotates under the page; remake it once a second
	// while About is shown so the path follows.
	scheduleWake(&a.aboutWakeCancel, time.Second, func() {
		if a.tab == tabSettings && a.settingsSection == sectionAbout {
			a.refresh()
		}
	})
	groupHeader("About", nil)
	listGroupInset(settingInset,
		func() { valueRow("Version", version) },
		func() { valueRow("Settings file", a.store.Location()) },
		func() {
			valueRow("Log file", orDefault(a.logger().CurrentPath(), noLogFileText))
		})
}
