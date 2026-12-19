package main

import (
	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// automaticButtonInset is the padding of a toolbar button; it is pulled
// back so the button's text lines up with the caption above it.
const automaticButtonInset = 14

// toolbarChromeHeight is the toolbar wrapper's vertical padding
// around its button, which the reserved slot must include.
const toolbarChromeHeight = 8

// virtualOverrideFor is the override to store for the chosen value: nil
// (automatic) when it equals what detection found, else the chosen value.
func virtualOverrideFor(chosen, detected bool) *bool {
	if chosen == detected {
		return nil
	}
	return &chosen
}

// virtualCaption explains where the virtual-printer state comes from.
func virtualCaption(overridden bool, reason string) string {
	switch {
	case overridden && reason != "":
		return "Set by you. Detected: " + reason + "."
	case overridden:
		return "Set by you."
	case reason != "":
		return "Detected automatically: " + reason + "."
	}
	return "Detected automatically."
}

// sheetVirtual is the "Virtual printer" switch of the sheet. It edits the
// draft only; Done stores it. While the draft differs from the detected
// value, a button returns to automatic detection.
func (a *bridgeApp) sheetVirtual(c *ui.Context, p *core.PrinterInfo) {
	overridden := a.draftVirtual != p.DetectedVirtual
	_, captionLine := c.MeasureText(0, ui.Span{Text: "Ag"})
	ui.Row(c).Gap(rowGap).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Gap(captionTextGap).Grow(1).MinWidth(0).Children(func() {
			translatedText(c, "Virtual printer")
			// Two caption lines and the button's slot are always
			// reserved: flipping the switch changes the caption
			// and reveals Use Automatic Detection, and neither
			// may push the Compatibility section below down.
			captionText(c, localizedVirtualCaption(c.Locale(), overridden, p.VirtualReason), c.Theme().TextMuted).
				MinHeight(2 * captionLine)
			ui.Row(c).MinHeight(stableButtonHeight(c) + toolbarChromeHeight).Children(func() {
				if overridden {
					a.useAutomaticDetectionButton(c, p)
				}
			})
		})
		ui.Switch(c.Key("treat-as-virtual"), &a.draftVirtual).Label(localizeFormat(c.Locale(), "Treat %s as a virtual printer", p.WindowsName))
	})
}

// useAutomaticDetectionButton resets the draft to the detected value.
func (a *bridgeApp) useAutomaticDetectionButton(c *ui.Context, p *core.PrinterInfo) {
	ui.Toolbar(c, func() {
		if ui.Button(c, localize(c.Locale(), "Use Automatic Detection")).Height(stableButtonHeight(c)).TextColor(accentForeground(c.Theme())).Clicked() {
			a.draftVirtual = p.DetectedVirtual
		}
	}).Shrink(0).MarginStart(-automaticButtonInset)
}
