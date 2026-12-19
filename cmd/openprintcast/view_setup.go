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
	standaloneText        = "Sharing from this app. Install the service to share printers before anyone signs in."
	installServiceLabel   = "Install Service"
	startServiceLabel     = "Start Service"
	repairServiceLabel    = "Repair Service"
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

// viewSetupBanner offers the service setup action whenever the
// service is not the engine sharing: standalone fallback (warning,
// sharing works) or disconnected (error, nothing shared). It renders
// nothing while the service answers.
func (a *bridgeApp) viewSetupBanner(c *ui.Context) {
	if a.clientConnected() && !a.fallbackActive() {
		return
	}
	text, lvl := serviceNotRunningText, levelError
	if a.fallbackActive() {
		text, lvl = standaloneText, levelWarn
	}
	t := c.Theme()
	ui.Row(c).Gap(bannerGap).Padding(bannerPaddingV, bannerPaddingH).Radius(t.Radius).Background(t.Surface).
		Border(hairline, levelColor(t, lvl)).Children(func() {
		statusDot(c, lvl)
		translatedText(c, text).Grow(1)
		if ui.PrimaryButton(c, localize(c.Locale(), a.setupLabel())).
			Busy(a.setupBusy).AccessDisabled(a.setupBusy).Clicked() {
			a.startServiceSetup()
		}
	})
}
