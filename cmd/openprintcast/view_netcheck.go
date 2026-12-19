package main

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/reach"
)

// Banner metrics: the text is indented by the symbol's width and gap, so
// the buttons line up under it.
const (
	netBannerIconSize = 20
	netSheetWidth     = 440
)

// Confirmation sheet for allowing Public networks.
const (
	netSheetTitle  = "Allow OpenPrintCast on this network?"
	netSheetBody   = "Public networks are shared with strangers. Anyone on this network could reach OpenPrintCast."
	netSheetDetail = "Windows applies this to every Public network on this PC. Only devices on the same local network can connect."
	netSheetAllow  = "Allow"
)

// viewNetworkBanner is the banner of a reachability problem, between the
// toolbar and the lists. It cannot be dismissed while the problem lasts and
// is gone once a check finds it fixed. The text is announced once to screen
// readers when it appears.
func (a *bridgeApp) viewNetworkBanner() {
	c := ui.Current()
	m := a.network()
	b, ok := describeNetwork(m.state.Result())
	if !m.state.Problem() || !ok {
		return
	}
	b = localizedNetworkBanner(c.Locale(), b)
	a.announceNetworkBanner(b)
	t := currentTheme()
	ui.Column().Style(s.Gap(controlGap), s.Padding(bannerPaddingV, bannerPaddingH), s.Radius(t.Radius), s.Background(s.Palette.Surface), s.BorderWidth(hairline), s.BorderColor(s.Palette.
		Warning)).Children(func() {
		a.bannerText(b)
		a.bannerRemedies(b)
		a.bannerSecondary(b)
	}).Label(b.Headline + ". " + b.Body)
}

// announceNetworkBanner tells screen readers about the banner once per
// appearance of a problem (and again when the problem changes).
func (a *bridgeApp) announceNetworkBanner(b networkBanner) {
	c := ui.Current()
	m := a.network()
	if key := b.Headline + b.Body; m.announced != key {
		m.announced = key
		c.Announce(b.Headline + ". " + b.Body)
	}
}

// bannerText is the warning symbol with the headline and the sentence.
func (a *bridgeApp) bannerText(b networkBanner) {
	ui.Row().Style(s.Gap(bannerGap)).Children(func() {
		ui.Icon(alertIcon).Style(s.FontSize(netBannerIconSize), s.TextColor(s.Palette.Warning), s.NoShrink(true))
		ui.Column().Style(s.Gap(captionTextGap), s.Grow(1), s.MinWidth(0)).Children(func() {
			translatedText(b.Headline).Style(s.FontWeight(s.Bold))
			translatedText(b.Body)
		})
	})
}

// bannerRemedies are the primary button and the alternative one.
func (a *bridgeApp) bannerRemedies(b networkBanner) {
	ui.Row().Style(s.Gap(controlGap), s.Justify(s.End)).Children(func() {
		if b.Alt != reach.FixNone {
			a.remedyButton(b.Alt, false)
		}
		a.remedyButton(b.Primary, true)
	})
}

// remedyLabel names the button of a remedy; no remedy means Check Again.
func remedyLabel(fix reach.Fix) string {
	switch fix {
	case reach.FixOpenNetworkSettings:
		return netOpenSettingsLabel
	case reach.FixAllowFirewall:
		return netAllowLabel
	case reach.FixAllowOnPublic:
		return netAllowPublicLabel
	}
	return netCheckAgainLabel
}

// remedyButton draws the button of a remedy. While the firewall change
// or the check is under way it shows that at once and ignores clicks,
// as Scan Again does.
func (a *bridgeApp) remedyButton(fix reach.Fix, primary bool) {
	c := ui.Current()
	busy := a.remedyBusy(fix)
	label := localize(c.Locale(), remedyLabel(fix))
	onClick := func() {
		a.performRemedy(fix)
		a.refresh()
	}
	if primary {
		ui.PrimaryButton(label).Busy(busy).AccessDisabled(busy).OnClick(onClick)
		return
	}
	ui.Button(label).Busy(busy).AccessDisabled(busy).OnClick(onClick)
}

// remedyBusy reports whether the remedy's work is running.
func (a *bridgeApp) remedyBusy(fix reach.Fix) bool {
	m := a.network()
	switch fix {
	case reach.FixAllowFirewall, reach.FixAllowOnPublic:
		return m.fixing
	case reach.FixNone:
		return m.state.Busy()
	}
	return false
}

// performRemedy carries out what a remedy button asks for.
func (a *bridgeApp) performRemedy(fix reach.Fix) {
	c := ui.Current()
	m := a.network()
	switch fix {
	case reach.FixOpenNetworkSettings:
		a.openNetworkSettings()
	case reach.FixAllowFirewall:
		a.applyFirewallFix(false, false)
	case reach.FixAllowOnPublic:
		m.setConfirmOpen(true)
	default:
		a.requestNetCheck(c.Now(), true)
	}
}

// bannerSecondary is the quiet row under the sentence: the Details
// disclosure, Check Again where it is not the main button, and Copy
// Diagnostics.
func (a *bridgeApp) bannerSecondary(b networkBanner) {
	c := ui.Current()
	m := a.network()
	ui.Row().Style(s.Gap(controlGap), s.Align(s.Start), s.Margin(0, 0, 0, netBannerIconSize+bannerGap)).Children(func() {
		ui.Collapsible(localize(c.Locale(), netDetailsLabel), m.detailsSignal(), func() { a.bannerDetails() }).Style(s.Grow(1), s.MinWidth(0)).OnChange(func() {
			m.detailsOpen = m.detailsSignal().Peek()
		})
		if b.Primary != reach.FixNone {
			a.remedyButton(reach.FixNone, false)
		}
		ui.Button(localize(c.Locale(), netCopyLabel)).OnClick(func() {
			a.copyDiagnostics()
		})
	})
}

// bannerDetails is the diagnostics text under the Details disclosure.
func (a *bridgeApp) bannerDetails() {
	ui.Text(a.diagnostics()).Style(s.FontSize(captionFontSize), s.TextColor(s.Palette.TextMuted)).Selectable()
}

// viewNetworkSheet is the confirmation before the firewall is opened for
// Public networks. Allow runs the fix; Cancel, Escape and a click outside
// change nothing.
func (a *bridgeApp) viewNetworkSheet() {
	c := ui.Current()
	m := a.network()
	// Escape and outside clicks close the dialog by writing the signal;
	// keep the readable bool in step.
	ui.Watch(m.confirmSignal().Get, func(open, _ bool) { m.confirmOpen = open })
	ui.Dialog(m.confirmSignal(), func(panel ui.Element) {
		panel.Style(s.Width(netSheetWidth), s.MaxHeight(s.Percent(92))).Label(localize(c.Locale(), netSheetTitle))
		translatedText(netSheetTitle).Style(s.FontSize(titleFontSize), s.FontWeight(s.Bold))
		translatedText(netSheetBody)
		translatedText(netSheetDetail).Style(s.TextColor(s.Palette.TextMuted))
		ui.Row().Style(s.Gap(controlGap), s.Justify(s.End), s.Margin(sheetButtonsTop, 0, 0, 0)).Children(func() {
			ui.Button(localize(c.Locale(), "Cancel")).OnClick(func() {
				m.setConfirmOpen(false)
			})
			ui.PrimaryButton(localize(c.Locale(), netSheetAllow)).OnClick(func() {
				m.setConfirmOpen(false)
				a.applyFirewallFix(true, false)
				// Show the running state at once; the fix itself
				// refreshes again when it finishes.
				a.refresh()
			})
		})
	})
}

// networkCheckRow is the Network check row of Settings > Network: the
// result in words, Check Again and Copy Diagnostics.
func (a *bridgeApp) networkCheckRow() {
	c := ui.Current()
	m := a.network()
	text := networkStatusText(m.state.Busy(), m.state.HasResult(), m.state.Result())
	settingRow(netCheckLabel, text, func() {
		a.remedyButton(reach.FixNone, false)
		ui.Button(localize(c.Locale(), netCopyLabel)).OnClick(func() {
			a.copyDiagnostics()
		})
	})
}
