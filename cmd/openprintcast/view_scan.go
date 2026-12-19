package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Scan Again button wording and metrics. The button keeps one width
// whether it says Scan Again or Scanning…, so the toolbar never shifts.
const (
	scanButtonLabel       = "Scan Again"
	scanButtonBusyLabel   = "Scanning…"
	scanButtonTip         = "Look for printers added to Windows (F5)"
	scanButtonBusyTip     = "Looking for printers added to Windows"
	scanButtonBusyName    = "Scanning for printers"
	scanButtonWideWidth   = 132
	scanButtonNarrowWidth = 46
)

// scanTick moves the scan state to this frame's time, tells screen readers
// about a change, and schedules the frame that reveals a held-back result
// or fades an old one.
func (a *bridgeApp) scanTick() {
	c := ui.Current()
	scan := a.scanState()
	scan.Advance(c.Now())
	if text := scan.TakeAnnouncement(); text != "" {
		c.Announce(localizedScanText(c.Locale(), text))
	}
	if wake := scan.NextWake(c.Now()); wake > 0 {
		scheduleWake(&a.scanWakeCancel, wake, func() {
			a.scanTick()
			a.refresh()
		})
	}
}

// scanButton is the Scan Again button. It reacts at once to a click: while
// a scan runs it shows a spinner and "Scanning…" in the same box, tells
// assistive technology it is busy and unavailable (keeping the keyboard
// focus where it was), and ignores further clicks.
func (a *bridgeApp) scanButton(wide bool) {
	c := ui.Current()
	busy := a.scanState().Busy()
	label, tip, name := scanButtonLabel, scanButtonTip, scanButtonLabel
	if busy {
		label, tip, name = scanButtonBusyLabel, scanButtonBusyTip, scanButtonBusyName
	}
	width := float32(scanButtonNarrowWidth)
	if wide {
		width = scanButtonWideWidth
	}
	label, tip, name = localize(c.Locale(), label), localize(c.Locale(), tip), localize(c.Locale(), name)
	button := ui.Button("").Label(name).Tooltip(tip).Style(s.Width(width)).Busy(busy).AccessDisabled(busy).
		KeyShortcuts(0, ui.KeyF5).KeyShortcuts(ui.Cmd, ui.KeyR).Children(func() {
		if busy {
			ui.Spinner().Style(s.Width(scanIconSize), s.Height(scanIconSize)).Label(name)
		} else {
			ui.Icon(refreshIcon).Style(s.FontSize(scanIconSize))
		}
		if wide {
			translatedText(label).Style(s.SingleLine(true), s.TextColor(scanLabelColor(currentTheme(), busy)))
		}
	})
	button.OnClick(func() { a.startScan(c.Now()) })
	ui.Shortcut(0, ui.KeyF5, func() { a.startScan(c.Now()) })
	ui.Shortcut(ui.Cmd, ui.KeyR, func() { a.startScan(c.Now()) })
}

// scanLabelColor mutes the label while the button is unavailable.
func scanLabelColor(t *ui.Theme, busy bool) s.Color {
	if busy {
		return t.TextMuted
	}
	return t.Text
}

// scanStatusCaption is the scan's inline status beside the Printers
// heading: what is happening or what the last scan found. A failure also
// carries an alert symbol, so it is not told by color alone.
func (a *bridgeApp) scanStatusCaption() {
	c := ui.Current()
	status := a.scanState().Status()
	if status.Text == "" {
		return
	}

	color := s.Palette.Text
	switch {
	case status.Failed:
		color = s.Palette.Danger
	case status.Busy:
		color = s.Palette.TextMuted
	}
	ui.Row().Style(s.Gap(statusCellGap), s.NoShrink(true)).Children(func() {
		if status.Failed {
			ui.Icon(alertIcon).Style(s.FontSize(captionFontSize), s.TextColor(color))
		}
		translatedText(localizedScanText(c.Locale(), status.Text)).Style(s.TextColor(color), s.SingleLine(true))
	})
}
