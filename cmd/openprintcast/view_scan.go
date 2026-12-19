package main

import (
	"github.com/egoist/mygo/ui"
)

// Scan Again button wording and metrics. The button keeps one width
// and height whether it says Scan Again or Scanning…, and its label
// sits in a slot sized for the wider of the two localized labels, so
// neither the toolbar nor the icon and label inside the button shift
// when a scan starts. The height matches the search field beside it,
// so the icon-only narrow button does not sit shorter than the row.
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
func (a *bridgeApp) scanTick(c *ui.Context) {
	scan := a.scanState()
	scan.Advance(c.Now())
	if text := scan.TakeAnnouncement(); text != "" {
		c.Announce(localizedScanText(c.Locale(), text))
	}
	if wake := scan.NextWake(c.Now()); wake > 0 {
		c.After(wake)
	}
}

// scanRequested reports whether the user asked for a scan by the F5 key or
// Ctrl+R, the shortcuts the button also announces.
func scanRequested(c *ui.Context) bool {
	return c.Shortcut(0, ui.KeyF5) || c.Shortcut(ui.Cmd, ui.KeyR)
}

// scanButton is the Scan Again button. It reacts at once to a click: while
// a scan runs it shows a spinner and "Scanning…" in the same box, tells
// assistive technology it is busy and unavailable (keeping the keyboard
// focus where it was), and ignores further clicks.
func (a *bridgeApp) scanButton(c *ui.Context, wide bool) {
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
	// MinHeight is the measured button height, not a constant: the
	// search field beside it sizes to the font's line height, which
	// differs between systems, and a hard-coded 34 stood taller than
	// the toolbar row wherever the line height is smaller.
	button := ui.Button(c, "").Label(name).Tooltip(tip).Width(width).MinHeight(stableButtonHeight(c)).Busy(busy).AccessDisabled(busy).
		KeyShortcuts(0, ui.KeyF5).KeyShortcuts(ui.Cmd, ui.KeyR).Children(func() {
		if busy {
			ui.Spinner(c).Size(scanIconSize, scanIconSize).Label(name)
		} else {
			ui.Icon(c, refreshIcon).FontSize(scanIconSize)
		}
		if wide {
			// A fixed-width slot, sized for the wider label in this
			// locale: the centered icon+label group is then the same
			// width in both states, so neither jumps sideways when
			// the wording changes. A label wider than the button's
			// inner width ellipsizes in the slot, as it did against
			// the button's edge before.
			translatedText(c, label).SingleLine().Width(scanLabelSlotWidth(c)).Shrink(0).
				TextColor(scanLabelColor(c.Theme(), busy))
		}
	})
	if button.Clicked() || scanRequested(c) {
		a.startScan(c.Now())
	}
}

// scanLabelColor mutes the label while the button is unavailable.
func scanLabelColor(t *ui.Theme, busy bool) ui.Color {
	if busy {
		return t.TextMuted
	}
	return t.Text
}

// scanLabelSlotWidth is the fixed width of the scan button's label
// slot: the wider of the idle and busy labels in the current locale,
// capped at the button's inner width beside the icon. Measuring both
// labels (rather than hard-coding an English width) keeps the slot
// exact in every locale; the cap keeps a long translation inside the
// button, ellipsized, instead of pushing the icon out of place.
func scanLabelSlotWidth(c *ui.Context) float32 {
	theme := c.Theme()
	// The button's padding and its 1px borders come off the width
	// before the icon, gap and label share what is left; capping at
	// exactly that keeps a long label's slot centered instead of
	// overflowing the trailing padding.
	inner := scanButtonWideWidth - 2*theme.Space(3.5) - 2 - scanIconSize - theme.Space(1.5)
	slot := float32(0)
	for _, label := range []string{scanButtonLabel, scanButtonBusyLabel} {
		w, _ := c.MeasureText(0, ui.Span{Text: localize(c.Locale(), label)})
		if w > slot {
			slot = w
		}
	}
	if slot <= 0 || slot > inner {
		return inner
	}
	return slot
}

// scanCaptionHeight is the height of one scan status caption line in
// the current locale. The Printers heading reserves it whether or
// not a caption is showing, so the shared count beside the caption
// and the list below do not move when a scan starts or its result
// fades.
func scanCaptionHeight(c *ui.Context) float32 {
	_, h := c.MeasureText(0, ui.Span{Text: localizedScanText(c.Locale(), scanBusyText)})
	if h <= 0 {
		return 20
	}
	return h
}

// scanStatusCaption is the scan's inline status beside the Printers
// heading: what is happening or what the last scan found. A failure also
// carries an alert symbol, so it is not told by color alone.
func (a *bridgeApp) scanStatusCaption(c *ui.Context) {
	status := a.scanState().Status()
	if status.Text == "" {
		return
	}
	t := c.Theme()
	color := t.Text
	switch {
	case status.Failed:
		color = t.Danger
	case status.Busy:
		color = t.TextMuted
	}
	ui.Row(c).Gap(statusCellGap).Shrink(0).MinHeight(scanCaptionHeight(c)).AlignItems(ui.Center).Children(func() {
		if status.Failed {
			ui.Icon(c, alertIcon).FontSize(captionFontSize).TextColor(color)
		}
		translatedText(c, localizedScanText(c.Locale(), status.Text)).TextColor(color).SingleLine()
	})
}
