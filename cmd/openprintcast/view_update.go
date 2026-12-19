package main

import (
	"strings"
	"time"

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
	// checkNowLabelWidth is the label's slot inside the button, wide
	// enough for "Checking…": with the spinner's slot reserved too,
	// the button's contents keep one geometry idle and busy.
	checkNowLabelWidth = 80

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
func (a *bridgeApp) updatesGroup(c *ui.Context) {
	a.updateTick(c)
	status := a.updates().Status()
	groupHeader(c, updatesGroupTitle, nil)
	listGroupInset(c, settingInset,
		func() { a.softwareUpdateRow(c, status) },
		func() {
			settingRow(c, autoUpdateLabel, autoUpdateDetail, func() {
				if ui.Switch(c, &a.cfg.AutoUpdateCheck).Label(localize(c.Locale(), autoUpdateLabel)).Changed() {
					a.autoUpdateCheckChanged()
				}
			})
		},
		func() {
			settingRow(c, includeBetaLabel, includeBetaDetail, func() {
				if ui.Switch(c, &a.cfg.UpdateBeta).Label(localize(c.Locale(), includeBetaLabel)).Changed() {
					a.updateBetaChanged()
				}
			})
		})
	groupFooter(c, updatesFooter, c.Theme().TextMuted)
}

// updateTick moves the update state to this frame's time, tells screen
// readers about a change, and schedules the frame that reveals a held-back
// result or redraws the relative time.
func (a *bridgeApp) updateTick(c *ui.Context) {
	tick := a.updates().Tick(c.Now())
	if tick.Announcement != "" {
		c.Announce(localizedUpdateText(c.Locale(), tick.Announcement))
	}
	if tick.Wake > 0 {
		c.After(tick.Wake)
	}
}

// softwareUpdateRow is the row that says whether an update exists, with the
// running version beneath and the way to act at the trailing edge. It
// mirrors settingRowDetails' geometry (same padding, gap and keying) but
// keeps the title on one line: the controls' width changes with the
// update state (Check Now, Skip + Download, Download alone), which
// narrows the text column, and a wrapping title or status sentence grew
// the row and pushed the switches below it — by 80 px in a narrow
// window. Fixed lines keep the row one height in every state; the
// status sentence ellipsizes with its full text as the tooltip.
func (a *bridgeApp) softwareUpdateRow(c *ui.Context, status updateStatus) {
	ui.Row(c.Key(softwareUpdateTitle)).Gap(rowGap).Padding(rowPaddingV, rowPaddingH).MinHeight(settingRowMinHeight).Children(func() {
		ui.Column(c).Gap(captionTextGap).Grow(1).MinWidth(0).Children(func() {
			translatedText(c, softwareUpdateTitle).SingleLine()
			a.updateDetails(c, status)
		})
		ui.Row(c).Gap(controlGap).Shrink(0).Children(func() { a.updateControls(c, status) })
	})
}

// updateDetails is the two lines under the row title: the status sentence
// (with an alert symbol for a failure, so it is not told by color alone)
// and the version that is running.
func (a *bridgeApp) updateDetails(c *ui.Context, status updateStatus) {
	t := c.Theme()
	color := t.TextMuted
	if status.Phase == updateFailed || a.updateInstallFailed {
		color = t.Danger
	}
	text := localizedUpdateText(c.Locale(), updateStatusLine(status, a.currentTime(), newCLDRDates(c.Locale(), c.Region())))
	if a.updateInstallFailed {
		text = localize(c.Locale(), "Failed")
	}
	ui.Row(c).Gap(statusCellGap).Children(func() {
		// The alert symbol's slot is reserved in every state, so the
		// sentence does not slide sideways when a check fails.
		if status.Phase == updateFailed || a.updateInstallFailed {
			ui.Icon(c, alertIcon).FontSize(captionFontSize).TextColor(color).Shrink(0)
		} else {
			ui.Box(c).Size(captionFontSize, captionFontSize).Shrink(0)
		}
		translatedText(c, text).TextColor(color).Shrink(1).MinWidth(0).SingleLine().Tooltip(text)
	})
	captionText(c, localizeFormat(c.Locale(), currentVersionFormat, version), t.TextMuted).SingleLine()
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
func (a *bridgeApp) updateControls(c *ui.Context, status updateStatus) {
	if a.updateInstallBusy && a.myGoUpdaterEnabled {
		a.downloadButton(c, status)
		return
	}
	if status.HasUpdate() && !status.Skipped && !a.updateInstallBusy {
		a.skipButton(c)
	}
	if status.CanDownload() {
		a.downloadButton(c, status)
		return
	}
	a.checkNowButton(c, status)
}

// downloadButton installs signed MyGo updates in release builds; other
// builds keep the release-page fallback.
func (a *bridgeApp) downloadButton(c *ui.Context, status updateStatus) {
	var button ui.Element
	if a.myGoUpdaterEnabled {
		button = ui.PrimaryButton(c, "").Busy(a.updateInstallBusy).AccessDisabled(a.updateInstallBusy).Children(func() {
			ui.Row(c).Gap(statusCellGap).Children(func() {
				// The spinner's slot is reserved while idle, so the
				// button keeps one width and its label does not move
				// when the download starts.
				if a.updateInstallBusy {
					ui.Spinner(c).Size(scanIconSize, scanIconSize).Label(localize(c.Locale(), checkNowBusyName))
				} else {
					ui.Box(c).Size(scanIconSize, scanIconSize).Shrink(0)
				}
				translatedText(c, downloadLabel).SingleLine()
			})
		})
	} else {
		button = ui.PrimaryButton(c, localize(c.Locale(), downloadLabel)).Tooltip(localize(c.Locale(), downloadTip))
	}
	if button.Clicked() {
		if a.myGoUpdaterEnabled {
			a.startUpdateInstall()
		} else {
			a.openDownload(c, status.Release.URL)
		}
	}
}

// skipButton is the borderless button that stops offering this version.
func (a *bridgeApp) skipButton(c *ui.Context) {
	clicked := false
	ui.Toolbar(c, func() {
		clicked = ui.Button(c, localize(c.Locale(), skipLabel)).Tooltip(localize(c.Locale(), skipTip)).Clicked()
	}).Shrink(0)
	if clicked {
		a.updateInstallFailed = false
		a.updates().Skip()
	}
}

// checkNowButton is the Check Now button. It reacts at once to a click:
// while a check runs it shows a spinner and "Checking…" in the same box,
// tells assistive technology it is busy and unavailable (keeping the
// keyboard focus where it was), and ignores further clicks. Where the build
// cannot check it stays reachable, unavailable, with the reason as its
// tooltip and so as its accessible description.
func (a *bridgeApp) checkNowButton(c *ui.Context, status updateStatus) {
	busy, reason := status.Busy(), status.Unavailable()
	label, name, tip := checkNowLabel, checkNowLabel, checkNowTip
	switch {
	case busy:
		label, name, tip = checkNowBusyLabel, checkNowBusyName, updateCheckingText
	case reason != "":
		tip = reason
	}
	label, name, tip = localize(c.Locale(), label), localize(c.Locale(), name), localize(c.Locale(), tip)
	button := ui.Button(c, "").Label(name).Tooltip(tip).Width(checkNowWidth).Busy(busy).AccessDisabled(busy || reason != "").Children(func() {
		// The spinner's slot is reserved while idle (see
		// checkNowLabelWidth), so nothing inside the button moves
		// when a check starts.
		if busy {
			ui.Spinner(c).Size(scanIconSize, scanIconSize).Label(name)
		} else {
			ui.Box(c).Size(scanIconSize, scanIconSize).Shrink(0)
		}
		translatedText(c, label).SingleLine().MinWidth(checkNowLabelWidth).TextAlign(ui.Center).
			TextColor(scanLabelColor(c.Theme(), busy || reason != ""))
	})
	if button.Clicked() && status.Checkable() && !a.updateInstallBusy {
		a.checkUpdatesNow(c.Now())
	}
}
