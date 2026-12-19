package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// automaticButtonInset is the padding of a toolbar button; it is pulled
// back so the button's text lines up with the caption above it.
const automaticButtonInset = 14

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
// value, a button returns to automatic detection. The caption and button
// remake when the draft flips; the switch itself is signal-driven.
func (a *bridgeApp) sheetVirtual(p *core.PrinterInfo) {
	c := ui.Current()
	ui.Row().Style(s.Gap(rowGap), s.Align(s.Start)).Children(func() {
		ui.Column().Style(s.Gap(captionTextGap), s.Grow(1), s.MinWidth(0)).Children(func() {
			translatedText("Virtual printer")
			ui.DynamicOn(a.draftVirtualSignal().Get, func(draft bool) {
				overridden := draft != p.DetectedVirtual
				captionText(localizedVirtualCaption(c.Locale(), overridden, p.VirtualReason), s.Palette.TextMuted)
				if overridden {
					a.useAutomaticDetectionButton(p)
				}
			})
		})
		ui.Switch(a.draftVirtualSignal(), "").Key("treat-as-virtual").Label(localizeFormat(c.Locale(), "Treat %s as a virtual printer", p.WindowsName)).OnChange(func() {
			a.draftVirtual = a.draftVirtualSignal().Peek()
		})
	})
}

// useAutomaticDetectionButton resets the draft to the detected value.
func (a *bridgeApp) useAutomaticDetectionButton(p *core.PrinterInfo) {
	c := ui.Current()
	ui.Toolbar(func() {
		ui.Button(localize(c.Locale(), "Use Automatic Detection")).Style(s.TextColor(accentForeground(currentTheme()))).OnClick(func() {
			a.draftVirtual = p.DetectedVirtual
			a.draftVirtualSignal().Set(p.DetectedVirtual)
		})
	}).Style(s.NoShrink(true), s.MarginStart(-automaticButtonInset))
}
