package main

import (
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Updates group wording and metrics. The Check Now button keeps one width
// whether it says Check Now or Checking…, so the row never shifts.
const (
	updatesGroupTitle    = "Updates"
	softwareUpdateTitle  = "Software update"
	currentVersionFormat = "Current version %s"

	checkNowLabel     = "Check Now"
	checkNowBusyLabel = "Checking…"
	checkNowBusyName  = "Checking for updates"
	checkNowTip       = "Look for a new version now"
	checkNowWidth     = 136

	downloadLabel = "Download…"
	downloadTip   = "Open the download page in your browser"
	skipLabel     = "Skip This Version"
	skipTip       = "Stop offering this version. A newer version is still offered."

	autoUpdateLabel   = "Check for updates automatically"
	autoUpdateDetail  = "Look for a new version about once a day while the app runs."
	includeBetaLabel  = "Include beta versions"
	includeBetaDetail = "Try new versions before they are released."
	updatesFooter     = "Checks for new releases on the feed this build was set up with. Only your IP address and the app version are sent. Updates are downloaded and installed by you."

	// updateBadgeName is what the Settings tab's mark counts.
	updateBadgeName = "update available"
)

// updatesGroup holds the Software update row and the two switches. The
// switches save on change; the row follows the update service.
func (a *bridgeApp) updatesGroup() {
	c := ui.Current()
	a.updateTick()
	status := a.updates().Status()
	groupHeader(updatesGroupTitle, nil)
	listGroupInset(settingInset,
		func() { a.softwareUpdateRow(status) },
		func() {
			settingRow(autoUpdateLabel, autoUpdateDetail, func() {
				boolSwitch(&a.cfg.AutoUpdateCheck, localize(c.Locale(), autoUpdateLabel), func() {
					a.autoUpdateCheckChanged()
				})
			})
		},
		func() {
			settingRow(includeBetaLabel, includeBetaDetail, func() {
				boolSwitch(&a.cfg.UpdateBeta, localize(c.Locale(), includeBetaLabel), func() {
					a.updateBetaChanged()
				})
			})
		})
	groupFooter(updatesFooter, s.Palette.TextMuted)
}

// updateTick moves the update state to now, tells screen
// readers about a change, and schedules the wake that reveals a held-back
// result or redraws the relative time.
func (a *bridgeApp) updateTick() {
	c := ui.Current()
	tick := a.updates().Tick(c.Now())
	if tick.Announcement != "" {
		c.Announce(localizedUpdateText(c.Locale(), tick.Announcement))
	}
	if tick.Wake > 0 {
		scheduleWake(&a.updateWakeCancel, tick.Wake, func() {
			// The wake only redraws the Updates page's relative
			// time. Once the user has navigated away it must not
			// tick, reschedule, or refresh the page now showing;
			// returning to Updates ticks and reschedules afresh.
			if a.tab != tabSettings || a.settingsSection != sectionUpdates {
				return
			}
			a.updateTick()
			a.refresh()
		})
	}
}

// softwareUpdateRow is the row that says whether an update exists, with the
// running version beneath and the way to act at the trailing edge.
func (a *bridgeApp) softwareUpdateRow(status updateStatus) {
	settingRowDetails(softwareUpdateTitle,
		func() { a.updateDetails(status) },
		func() { a.updateControls(status) })
}

// updateDetails is the two lines under the row title: the status sentence
// (with an alert symbol for a failure, so it is not told by color alone)
// and the version that is running.
func (a *bridgeApp) updateDetails(status updateStatus) {
	c := ui.Current()
	color := s.Palette.TextMuted
	if status.Phase == updateFailed || a.updateInstallFailed {
		color = s.Palette.Danger
	}
	text := localizedUpdateText(c.Locale(), updateStatusLine(status, a.currentTime(), newCLDRDates(c.Locale(), c.Region().Peek())))
	if a.updateInstallFailed {
		text = localize(c.Locale(), "Failed")
	}
	ui.Row().Style(s.Gap(statusCellGap)).Children(func() {
		if status.Phase == updateFailed || a.updateInstallFailed {
			ui.Icon(alertIcon).Style(s.FontSize(captionFontSize), s.TextColor(color), s.NoShrink(true))
		}
		translatedText(text).Style(s.TextColor(color), s.Shrink(1), s.MinWidth(0))
	})
	captionText(localizeFormat(c.Locale(), currentVersionFormat, version), s.Palette.TextMuted).Style(s.SingleLine(true))
}

// updateStatusLine is the status sentence, followed by when the last check
// finished where that is still true of the status.
func updateStatusLine(status updateStatus, now time.Time, f relativeFormatter) string {
	var parts []string
	if text := status.Text(); text != "" {
		parts = append(parts, text)
	}
	switch status.Phase {
	case updateIdle, updateUpToDate, updateAvailable:
		if last := lastCheckedText(now, status.CheckedAt, f); last != "" {
			parts = append(parts, last+".")
		}
	}
	return strings.Join(parts, " ")
}

// updateControls are the buttons of the row: Skip This Version and the
// install/download action while an update with a link is on offer, else Check Now.
func (a *bridgeApp) updateControls(status updateStatus) {
	if a.updateInstallBusy && a.myGoUpdaterEnabled {
		a.downloadButton(status)
		return
	}
	if status.HasUpdate() && !status.Skipped && !a.updateInstallBusy {
		a.skipButton()
	}
	if status.CanDownload() {
		a.downloadButton(status)
		return
	}
	a.checkNowButton(status)
}

// downloadButton installs signed MyGo updates in release builds; other
// builds keep the release-page fallback.
func (a *bridgeApp) downloadButton(status updateStatus) {
	c := ui.Current()
	var button ui.Element
	if a.myGoUpdaterEnabled {
		button = ui.PrimaryButton("").Busy(a.updateInstallBusy).AccessDisabled(a.updateInstallBusy).Children(func() {
			ui.Row().Style(s.Gap(statusCellGap)).Children(func() {
				if a.updateInstallBusy {
					ui.Spinner().Style(s.Width(scanIconSize), s.Height(scanIconSize)).Label(localize(c.Locale(), checkNowBusyName))
				}
				translatedText(downloadLabel).Style(s.SingleLine(true))
			})
		})
	} else {
		button = ui.PrimaryButton(localize(c.Locale(), downloadLabel)).Tooltip(localize(c.Locale(), downloadTip))
	}
	button.OnClick(func() {
		if a.myGoUpdaterEnabled {
			a.startUpdateInstall()
		} else {
			a.openDownload(status.Release.URL)
		}
	})
}

// skipButton is the borderless button that stops offering this version.
func (a *bridgeApp) skipButton() {
	c := ui.Current()
	ui.Toolbar(func() {
		ui.Button(localize(c.Locale(), skipLabel)).Tooltip(localize(c.Locale(), skipTip)).OnClick(func() {
			a.updateInstallFailed = false
			a.updates().Skip()
			a.refresh()
		})
	}).Style(s.NoShrink(true))
}

// checkNowButton is the Check Now button. It reacts at once to a click:
// while a check runs it shows a spinner and "Checking…" in the same box,
// tells assistive technology it is busy and unavailable (keeping the
// keyboard focus where it was), and ignores further clicks. Where the build
// cannot check it stays reachable, unavailable, with the reason as its
// tooltip and so as its accessible description.
func (a *bridgeApp) checkNowButton(status updateStatus) {
	c := ui.Current()
	busy, reason := status.Busy(), status.Unavailable()
	label, name, tip := checkNowLabel, checkNowLabel, checkNowTip
	switch {
	case busy:
		label, name, tip = checkNowBusyLabel, checkNowBusyName, updateCheckingText
	case reason != "":
		tip = reason
	}
	label, name, tip = localize(c.Locale(), label), localize(c.Locale(), name), localize(c.Locale(), tip)
	button := ui.Button("").Label(name).Tooltip(tip).Style(s.Width(checkNowWidth)).Busy(busy).AccessDisabled(busy || reason != "").Children(func() {
		if busy {
			ui.Spinner().Style(s.Width(scanIconSize), s.Height(scanIconSize)).Label(name)
		}
		translatedText(label).Style(s.SingleLine(true), s.TextColor(scanLabelColor(currentTheme(), busy || reason != "")))
	})
	button.OnClick(func() {
		if status.Checkable() && !a.updateInstallBusy {
			a.checkUpdatesNow(c.Now())
			a.refresh()
		}
	})
}
