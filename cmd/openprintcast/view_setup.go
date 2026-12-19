package main

import (
	"github.com/egoist/mygo/ui"
)

// Setup banner wording. In standalone fallback printers are shared
// from this app and the banner offers the service as an upgrade
// (sharing before sign-in); only when even the fallback could not
// start is nothing shared.
const (
	serviceNotRunningText = "The OpenPrintCast service is not running, so printers are not being shared."
	// serviceDisconnectedText is for a service that may be running but
	// does not answer: an IPC failure does not establish that sharing
	// stopped, so the banner must not claim it did.
	serviceDisconnectedText = "This app can't reach the OpenPrintCast service, so it can't show or change sharing."
	standaloneText          = "Sharing from this app. Install the service to share printers before anyone signs in."
	installServiceLabel     = "Install Service"
	startServiceLabel       = "Start Service"
	repairServiceLabel      = "Repair Service"
)

// setupLabel names the setup action for the current service state.
func (a *bridgeApp) setupLabel() string {
	switch a.setupAction() {
	case "install":
		return installServiceLabel
	case "repair":
		return repairServiceLabel
	default:
		return startServiceLabel
	}
}

// setupBannerText words the disconnected banner from what is actually
// known: stopped wording only for a confirmed stopped or absent
// service, disconnected wording when it claims to run (or its state
// is unknown) but does not answer.
func (a *bridgeApp) setupBannerText() (string, level) {
	if a.service.Running || a.service.State == "unknown" {
		return serviceDisconnectedText, levelError
	}
	return serviceNotRunningText, levelError
}

// viewSetupBanner offers the service setup action whenever the
// service is not the engine sharing: standalone fallback (warning,
// sharing works) or disconnected (error, nothing shared). It renders
// nothing while the service answers.
func (a *bridgeApp) viewSetupBanner(c *ui.Context) {
	if a.clientConnected() && !a.fallbackActive() {
		return
	}
	text, lvl := a.setupBannerText()
	if a.fallbackActive() {
		text, lvl = standaloneText, levelWarn
	}
	t := c.Theme()
	ui.Row(c).Gap(bannerGap).Padding(bannerPaddingV, bannerPaddingH).MinHeight(bannerMinHeight).Radius(t.Radius).Background(t.Surface).
		Border(hairline, levelColor(t, lvl)).Children(func() {
		statusDot(c, lvl)
		translatedText(c, text).Grow(1).MinWidth(0)
		// One measured width for Install/Start/Repair and the
		// shared button height: the label changes as the service
		// state does (standalone, stopped, running-but-silent,
		// busy during setup), and the banner text and the tabs
		// below must not move with it.
		width := stableButtonWidth(c,
			localize(c.Locale(), installServiceLabel),
			localize(c.Locale(), startServiceLabel),
			localize(c.Locale(), repairServiceLabel))
		if ui.PrimaryButton(c, localize(c.Locale(), a.setupLabel())).
			Width(width).Height(stableButtonHeight(c)).Shrink(0).
			Busy(a.setupBusy).AccessDisabled(a.setupBusy).Clicked() {
			a.startServiceSetup()
		}
	})
}
