package main

import (
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// compatState is how a printer's compatibility check reads on screen.
type compatState int

const (
	compatPending compatState = iota // not checked yet
	compatUnknown                    // checked, but could not be determined
	compatReady                      // the driver reports everything
	compatGaps                       // the driver leaves something out
)

// compatibilityOf reads the cached check of p. It never queries the driver:
// the compatibility monitor fills the cache off the UI thread.
func (a *bridgeApp) compatibilityOf(p *core.PrinterInfo) (compatState, []string) {
	if p.IsFolderDestination() {
		return compatReady, nil
	}
	r, ok := a.printerCompat.Result(p.ID)
	switch {
	case !ok:
		return compatPending, nil
	case !r.known:
		return compatUnknown, nil
	case len(r.gaps) > 0:
		return compatGaps, r.gaps
	}
	return compatReady, nil
}

// compatibilityNote is the warning line of a printer row, or nil when the
// row needs none: only a shared printer whose driver leaves out something
// IPP/2.0 needs gets one, because sharing off advertises nothing.
func (a *bridgeApp) compatibilityNote(p *core.PrinterInfo) func() {
	state, gaps := a.compatibilityOf(p)
	if !p.Enabled || state != compatGaps {
		return nil
	}

	return func() {
		c := ui.Current()
		ui.Row().Style(s.Gap(statusCellGap), s.Align(s.Start)).Children(func() {
			ui.Icon(alertIcon).Style(s.FontSize(captionFontSize), s.TextColor(s.Palette.Warning), s.NoShrink(true))
			captionText(compatRowLine, s.Palette.Warning).Style(s.Grow(1), s.MinWidth(0))
		}).Label(localizeFormat(c.Locale(), "Compatibility of %s: %s", p.WindowsName, localize(c.Locale(), compatRowLine))).
			Tooltip(localizedCompatibilityDetail(c.Locale(), gaps))
	}
}

// sheetCompatibility is the "Compatibility" section of the printer sheet:
// one row per requirement, with a symbol and words, and the next step when
// something is missing.
func (a *bridgeApp) sheetCompatibility(p *core.PrinterInfo) {
	state, gaps := a.compatibilityOf(p)
	ui.Column().Style(s.Gap(captionTextGap)).Children(func() {
		captionText(compatSheetTitle, s.Palette.TextMuted).Style(s.FontWeight(s.Bold), s.SingleLine(true))
		switch state {
		case compatReady, compatGaps:
			for _, r := range compatRequirements {
				requirementRow(r, slices.Contains(gaps, r.key))
			}
		default:
			compatibilityPlaceholder(p, state)
		}
		if state == compatGaps {
			captionText(compatNextStep, s.Palette.TextMuted)
		}
	})
}

// requirementRow is one requirement with its symbol and its status text.
func requirementRow(r compatRequirement, missing bool) {
	c := ui.Current()
	icon, color := checkCircleIcon, s.Palette.Success
	if missing {
		icon, color = alertIcon, s.Palette.Warning
	}
	ui.Row().Style(s.Gap(statusCellGap)).Children(func() {
		ui.Icon(icon).Style(s.FontSize(captionFontSize), s.TextColor(color), s.NoShrink(true))
		captionText(localizedRequirementStatus(c.Locale(), r, missing), s.Palette.TextMuted).Style(s.SingleLine(true))
	})
}

// compatibilityPlaceholder says the check has no answer yet, without a
// warning: "Checking…" for a shared printer that is about to be checked,
// "Not checked" otherwise.
func compatibilityPlaceholder(p *core.PrinterInfo, state compatState) {
	text := compatNotChecked
	if state == compatPending && p.Enabled {
		text = compatChecking
	}

	ui.Row().Style(s.Gap(statusCellGap)).Children(func() {
		ui.Icon(helpIcon).Style(s.FontSize(captionFontSize), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
		captionText(text, s.Palette.TextMuted).Style(s.SingleLine(true))
	})
}
