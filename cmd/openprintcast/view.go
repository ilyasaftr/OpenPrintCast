package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// appTagline sits under the app name in the header; its tooltip shows it
// whole where the window is too narrow for it.
const appTagline = "Print from iPhone, iPad, Mac and Android to this PC's printers"

// pauseButtonWidth fits the wider of the Pause and Resume labels.
const pauseButtonWidth = 85

// Tab indexes, in the order the tab bar lists them.
const (
	tabPrinters = iota
	tabJobs
	tabSettings
)

// view builds the whole window from live state on the main thread: a
// header that always answers "is it working?", a banner only when
// something needs attention, then the page. MyGo 1.0 runs a view once,
// so the body is a DynamicOn the revision signal: refresh bumps it after
// state changes and the body is made anew from the plain fields, as the
// pre-1.0 frame rebuild did. The dialogs sit outside it so a refresh
// cannot remount them under the user's caret; their open state and
// drafts are signals of their own.
func (a *bridgeApp) view() {
	c := ui.Current()
	type bodyKey struct {
		rev    int
		locale string
		region string
		hour   int
		dark   bool
	}
	ui.DynamicOn(func() bodyKey {
		region := c.Region().Get()
		return bodyKey{a.revision().Get(), c.Locale(), region.Locale, region.HourCycle, c.Theme().Dark}
	}, func(bodyKey) {
		c.SetTheme(accessibleTheme(currentTheme()))
		a.netTick()
		a.showNotices()
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(pagePadding), s.Gap(sectionGap)).Children(func() {
			a.viewHeader()
			a.viewBanner()
			a.viewTabs()
			switch a.tab {
			case tabJobs:
				a.viewJobs()
			case tabSettings:
				a.viewSettings()
			default:
				a.viewPrinters()
			}
		})
	})
	a.viewPrinterDialog()
	a.viewNetworkSheet()
}

// viewHeader shows the app mark, the app name, the live status and the one global
// action. Resume is the primary button while paused, since that is the
// next thing the user wants; Pause stays secondary.
func (a *bridgeApp) viewHeader() {
	c := ui.Current()
	ui.Row().Style(s.Gap(sectionGap)).Children(func() {
		// The mark only appears where the tagline still fits beside
		// it. The bool key remakes just the mark when a resize
		// crosses the threshold; the rest of the header stays put.
		ui.DynamicOn(func() bool {
			return c.Size().Get().Width >= headerMarkMinWidth
		}, func(showMark bool) {
			if showMark {
				ui.Image(appMark).Style(s.Width(headerMarkSize), s.Height(headerMarkSize), s.NoShrink(true))
			}
		})
		ui.Column().Style(s.Gap(captionTextGap), s.Grow(1)).Children(func() {
			ui.Text(appTitle).Style(s.FontSize(headlineFontSize), s.FontWeight(s.Bold))
			translatedText(appTagline).Style(s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(localize(c.Locale(), appTagline))
		})
		a.statusPill()
		a.pauseButton()
	})
}

// statusPill is the rounded live-status label in the header.
func (a *bridgeApp) statusPill() {
	c := ui.Current()
	text, lvl := a.status()
	ui.Row().Style(s.Gap(pillGap), s.Padding(pillPaddingV, pillPaddingH), s.Radius(fullyRounded), s.Background(s.Palette.Surface), s.BorderWidth(hairline), s.BorderColor(s.Palette.Border)).Children(func() {
		a.statusMarker(lvl)
		translatedText(localizedStatus(c.Locale(), text)).Style(s.SingleLine(true))
	}).Label(localize(c.Locale(), "Status") + ": " + localizedStatus(c.Locale(), text))
}

// statusMarker is the pill's symbol: a dot, or, while the network check
// has found a problem, a warning symbol, so the state is not told by color
// alone.
func (a *bridgeApp) statusMarker(lvl level) {
	if a.netProblem() && lvl == levelWarn {
		ui.Icon(alertIcon).Style(s.FontSize(captionFontSize), s.TextColor(levelColor(currentTheme(), lvl)))
		return
	}
	statusDot(lvl)
}

// pauseButton is Resume (primary) while paused, Pause (secondary) otherwise.
// Both have one width, so the status pill beside them does not move.
func (a *bridgeApp) pauseButton() {
	c := ui.Current()
	if a.paused {
		ui.PrimaryButton(localize(c.Locale(), "Resume")).Style(s.Width(pauseButtonWidth)).OnClick(func() {
			a.setPaused(false)
		})
	} else {
		ui.Button(localize(c.Locale(), "Pause")).Style(s.Width(pauseButtonWidth)).OnClick(func() {
			a.setPaused(true)
		})
	}
}

// viewBanner explains a status that needs the user's attention, with the
// fix in plain language; it renders nothing when all is well.
func (a *bridgeApp) viewBanner() {
	msg, lvl := bannerMessage(a.paused, a.lanIP() != "")
	if msg == "" {
		return
	}
	t := currentTheme()
	ui.Row().Style(s.Gap(bannerGap), s.Padding(bannerPaddingV, bannerPaddingH), s.Radius(t.Radius), s.Background(s.Palette.Surface), s.BorderWidth(hairline), s.BorderColor(levelColor(t, lvl))).Children(func() {
		statusDot(lvl)
		translatedText(msg).Style(s.Grow(1))
	})
}

// currentTheme is the window theme read once, on purpose: the body
// remakes when the theme's darkness changes (it is part of the body
// key), so colors picked from the theme at remake time stay current.
func currentTheme() *ui.Theme {
	return ui.Untrack(func() *ui.Theme { return ui.Current().Theme() })
}
