package main

import (
	"github.com/egoist/mygo/ui"
)

// appTagline sits under the app name in the header; its tooltip shows it
// whole where the window is too narrow for it.
const appTagline = "Print from iPhone, iPad, Mac and Android to this PC's printers"

// pauseButtonWidth is the least width of the Pause/Resume button; a
// locale whose labels are wider grows it by measurement, never by
// state (see stableButtonWidth).
const pauseButtonWidth = 85

// statusMarkerSlot is the fixed box the pill's dot or warning symbol
// centers in, so swapping one for the other does not resize the pill.
const statusMarkerSlot = 12

// bannerMinHeight is the least height of a one-message banner: two
// lines of text plus its padding. The paused and no-network messages
// wrap to different line counts at narrow widths, and the banner must
// not change height (pushing the tabs) when one replaces the other.
const bannerMinHeight = 64

// Tab indexes, in the order the tab bar lists them.
const (
	tabPrinters = iota
	tabJobs
	tabSettings
)

// view builds the whole window from live state on the main thread: a
// header that always answers "is it working?", a banner only when
// something needs attention, then the page.
func (a *bridgeApp) view(c *ui.Context) {
	c.SetTheme(accessibleTheme(c.Theme()))
	a.showNotices(c)
	a.netTick(c)
	ui.Column(c).Fill().Padding(pagePadding).Gap(sectionGap).Children(func() {
		a.viewHeader(c)
		a.viewSetupBanner(c)
		a.viewBanner(c)
		a.viewTabs(c)
		switch a.tab {
		case tabJobs:
			a.viewJobs(c)
		case tabSettings:
			a.viewSettings(c)
		default:
			a.viewPrinters(c)
		}
	})
	a.viewPrinterDialog(c)
	a.viewNetworkSheet(c)
	a.rememberTab()
}

// viewHeader shows the app mark, the app name, the live status and the one global
// action. Resume is the primary button while paused, since that is the
// next thing the user wants; Pause stays secondary.
func (a *bridgeApp) viewHeader(c *ui.Context) {
	t := c.Theme()
	width, _ := c.Size()
	ui.Row(c).Gap(sectionGap).Children(func() {
		// The mark only appears where the tagline still fits beside it.
		if width >= headerMarkMinWidth {
			ui.Image(c, appMark).Size(headerMarkSize, headerMarkSize).Shrink(0)
		}
		ui.Column(c).Gap(captionTextGap).Grow(1).Children(func() {
			ui.Text(c, appTitle).FontSize(headlineFontSize).Bold()
			translatedText(c, appTagline).TextColor(t.TextMuted).SingleLine().Tooltip(localize(c.Locale(), appTagline))
		})
		a.statusPill(c)
		a.pauseButton(c)
	})
}

// statusPill is the rounded live-status label in the header. Its text
// slot is as wide as the widest status the pill can show, measured in
// the current locale, so "Paused", "Sharing 1 of 3", "Sharing 10 of
// 12 · Needs attention" and "Service disconnected" all occupy the
// same pill and neither the title nor the Pause button moves.
func (a *bridgeApp) statusPill(c *ui.Context) {
	t := c.Theme()
	text, lvl := a.status()
	ui.Row(c).Gap(pillGap).Padding(pillPaddingV, pillPaddingH).Radius(fullyRounded).Background(t.Surface).Border(hairline, t.Border).Shrink(0).Children(func() {
		ui.Box(c).Size(statusMarkerSlot, statusMarkerSlot).Center().Shrink(0).Children(func() {
			a.statusMarker(c, lvl)
		})
		translatedText(c, localizedStatus(c.Locale(), text)).SingleLine().Width(statusTextWidth(c))
	}).Label(localize(c.Locale(), "Status") + ": " + localizedStatus(c.Locale(), text))
}

// statusTextWidth measures the widest header status, counts at two
// digits and the needs-attention suffix included.
func statusTextWidth(c *ui.Context) float32 {
	candidates := []string{
		"Service disconnected", "Paused", "No network", "No printers found",
		"Nothing shared", "Sharing 99 of 99", "Sharing 99 of 99" + netAttentionSuffix,
	}
	localized := make([]string, len(candidates))
	for i, candidate := range candidates {
		localized[i] = localizedStatus(c.Locale(), candidate)
	}
	return measuredTextWidth(c, 0, localized...)
}

// statusMarker is the pill's symbol: a dot, or, while the network check
// has found a problem, a warning symbol, so the state is not told by color
// alone.
func (a *bridgeApp) statusMarker(c *ui.Context, lvl level) {
	if a.netProblem() && lvl == levelWarn {
		ui.Icon(c, alertIcon).FontSize(captionFontSize).TextColor(levelColor(c.Theme(), lvl))
		return
	}
	statusDot(c, lvl)
}

// pauseButton is Resume (primary) while paused, Pause (secondary) otherwise.
// Both states share one measured width and height, so the status pill
// beside them does not move and the primary/secondary border
// difference does not resize the button.
func (a *bridgeApp) pauseButton(c *ui.Context) {
	disabled := !a.clientConnected()
	width := max(pauseButtonWidth, stableButtonWidth(c,
		localize(c.Locale(), "Pause"), localize(c.Locale(), "Resume")))
	height := stableButtonHeight(c)
	if a.paused {
		if ui.PrimaryButton(c, localize(c.Locale(), "Resume")).Width(width).Height(height).AccessDisabled(disabled).Clicked() {
			a.setPaused(false)
		}
	} else if ui.Button(c, localize(c.Locale(), "Pause")).Width(width).Height(height).Disabled(disabled).Clicked() {
		a.setPaused(true)
	}
}

// viewBanner explains a status that needs the user's attention, with the
// fix in plain language; it renders nothing when all is well.
func (a *bridgeApp) viewBanner(c *ui.Context) {
	msg, lvl := bannerMessage(a.paused, a.lanIP() != "")
	if msg == "" {
		return
	}
	t := c.Theme()
	ui.Row(c).Gap(bannerGap).Padding(bannerPaddingV, bannerPaddingH).MinHeight(bannerMinHeight).Radius(t.Radius).Background(t.Surface).
		Border(hairline, levelColor(t, lvl)).Children(func() {
		statusDot(c, lvl)
		translatedText(c, msg).Grow(1).MinWidth(0)
	})
}
