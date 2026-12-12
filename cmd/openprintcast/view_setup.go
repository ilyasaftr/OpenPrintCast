package main

import (
	"github.com/egoist/mygo/ui"
)

// Setup banner wording. The service owns sharing, so when it is not
// running nothing is shared and the one useful action is to fix that.
const (
	serviceNotRunningText = "The OpenPrintCast service is not running, so printers are not being shared."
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

// viewSetupBanner explains the disconnected state and offers the fix.
// It renders nothing while the service answers.
func (a *bridgeApp) viewSetupBanner(c *ui.Context) {
	if a.clientConnected() {
		return
	}
	t := c.Theme()
	ui.Row(c).Gap(bannerGap).Padding(bannerPaddingV, bannerPaddingH).Radius(t.Radius).Background(t.Surface).
		Border(hairline, levelColor(t, levelError)).Children(func() {
		statusDot(c, levelError)
		translatedText(c, serviceNotRunningText).Grow(1)
		if ui.PrimaryButton(c, localize(c.Locale(), a.setupLabel())).
			Busy(a.setupBusy).AccessDisabled(a.setupBusy).Clicked() {
			a.startServiceSetup()
		}
	})
}
