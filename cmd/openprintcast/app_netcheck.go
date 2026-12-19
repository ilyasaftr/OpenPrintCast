package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	bridgenet "github.com/ilyasaftr/OpenPrintCast/internal/net"
	"github.com/ilyasaftr/OpenPrintCast/internal/reach"
	"github.com/ilyasaftr/OpenPrintCast/internal/winfw"
)

// networkSettingsURI opens the Windows Network status page.
const networkSettingsURI = "ms-settings:network-status"

// Toast wording of the firewall fix and the other network actions.
const (
	fixCancelledText     = "The firewall change was cancelled."
	fixSucceededText     = "Firewall updated. Other devices can reach this PC."
	fixStillBlockedText  = "The firewall was updated, but other devices still can't reach this PC."
	fixFailedText        = "Couldn't update the firewall: "
	networkSettingsText  = "Couldn't open Network Settings."
	diagnosticsCopiedMsg = "Diagnostics copied"
)

// networkChecker runs one reachability check. It may be slow, so it runs
// off the UI thread; reach.Checker is the production one.
type networkChecker interface {
	Check(ctx context.Context) reach.Assessment
}

// firewallFixer changes Windows Firewall so other devices can connect.
// Apply may show the administrator prompt and blocks until it is done;
// winfw.Fixer is the production one.
type firewallFixer interface {
	Elevated() bool
	Apply(ctx context.Context, allowPublic bool) error
}

// clipboardWriter puts plain text on the clipboard; mygo.Clipboard is the
// production one.
type clipboardWriter interface {
	WriteText(text string)
}

// networkModel is the UI-owned state of the reachability check and of the
// firewall fix. Only the UI thread touches it.
type networkModel struct {
	state *netCheckState

	// checker, fixer, clipboard and runner are the seams; a nil checker
	// means no check is possible, a nil clipboard the system one and a nil
	// runner a goroutine.
	checker networkChecker
	// production builds the checker per launch from the listen state
	// captured on the UI thread; checker is the test seam.
	production bool
	fixer      firewallFixer
	clipboard  clipboardWriter
	runner     scanRunner
	// ctx ends the check and the fix when the app quits.
	ctx context.Context

	fixing       bool
	afterFix     bool
	autoFixTried bool
	confirmOpen  bool
	detailsOpen  bool
	announced    string
	lastVerdict  string
}

// network is the app's check model, created on first use.
func (a *bridgeApp) network() *networkModel {
	if a.net == nil {
		a.net = &networkModel{state: newNetCheckState(), ctx: context.Background()}
	}
	return a.net
}

// newNetworkChecker is the production checker over the server's state.
func newNetworkChecker(listen func() reach.Listen, port int) networkChecker {
	return reach.Checker{Collector: reach.NewCollector(), Listen: listen, LocalIP: bridgenet.OutboundIP, Port: port}
}

// setupNetworkCheck wires the production checker, fixer and clipboard.
// The service's listening reports trigger a check through
// onServerListenChanged, called when a snapshot or event changes them.
func (a *bridgeApp) setupNetworkCheck() {
	m := a.network()
	m.production = true
	m.fixer = winfw.Fixer{Port: bridgenet.DefaultPort}
	m.clipboard = mygo.Clipboard
}

// checkable reports whether a check can run at all.
func (m *networkModel) checkable() bool { return m.production || m.checker != nil }

// serviceReachListen adapts the engine's reported listening state for
// the checker. The tray never binds the port, so its own sockets say
// nothing; only the engine's snapshot and listen events count. It is
// read on the UI thread when a check launches and captured by value:
// the checker runs on a goroutine and must not race snapshot handlers
// assigning serviceListen. While disconnected the last snapshot is
// stale, so it reports nothing attempted rather than a listening
// state the engine may no longer be in.
func (a *bridgeApp) serviceReachListen() reach.Listen {
	if !a.clientConnected() && !a.fallbackActive() {
		return reach.Listen{}
	}
	s := a.serviceListen
	return reach.Listen{Attempted: s.Attempted, Listening: s.Listening, Addr: s.Addr, Err: s.Err}
}

// onServerListenChanged runs on the UI thread when the server started
// listening or failed to; the check follows shortly. A failed listen
// gets the longer grace (see netCheckFailureGrace): during handover
// the service's first bind can fail against the fallback still holding
// port 631 and succeed on its retry seconds later, and that transient
// must not flash a "port already in use" banner. The success report
// that follows supersedes the grace with the normal delay.
func (a *bridgeApp) onServerListenChanged() {
	if s := a.serviceListen; s.Attempted && !s.Listening {
		a.network().state.NoteListenFailed()
	} else {
		a.network().state.NoteServerEvent()
	}
	a.invalidateWindow()
}

// netProblem reports whether the latest check found a problem to show.
func (a *bridgeApp) netProblem() bool { return a.network().state.Problem() }

// netTick runs once a frame on the UI thread: it moves the check on to now,
// starts what is due and asks for the frame that has more to do.
func (a *bridgeApp) netTick(c *ui.Context) {
	m := a.network()
	if !m.checkable() {
		return
	}
	now := c.Now()
	out := m.state.Tick(now)
	if out.Revealed {
		a.onNetworkResult(m.state.Result())
	}
	if out.Start {
		a.launchNetCheck()
	}
	if !m.state.Problem() {
		m.announced = ""
	}
	if wake := m.state.NextWake(now); wake > 0 {
		c.After(wake)
	}
}

// requestNetCheck starts a check at now unless one is running; manual
// keeps the busy state up long enough to be seen.
func (a *bridgeApp) requestNetCheck(now time.Time, manual bool) bool {
	m := a.network()
	if !m.checkable() || !m.state.Request(now, manual) {
		return false
	}
	a.launchNetCheck()
	return true
}

// launchNetCheck runs the checker off the UI thread and hands its answer
// back to the state on it. The listen state and connection freshness
// are captured here, on the UI thread: the worker must neither race
// snapshot handlers nor judge reachability from a disconnected
// engine's last snapshot, which could report OK for a service that
// has stopped. Disconnected, the answer is unknown.
func (a *bridgeApp) launchNetCheck() {
	m := a.network()
	listen := a.serviceReachListen()
	connected := a.clientConnected() || a.fallbackActive()
	checker, ctx := m.checker, m.ctx
	if m.production {
		checker = newNetworkChecker(func() reach.Listen { return listen }, bridgenet.DefaultPort)
	}
	var answer reach.Assessment
	m.run()(func() {
		if !connected {
			answer = reach.Assessment{State: reach.StateUnknown, Cause: reach.CauseUnknown,
				Detail: "service disconnected"}
			return
		}
		answer = safeCheck(ctx, checker)
	}, func() {
		m.state.Finish(answer)
		a.invalidateWindow()
	})
}

// run is the runner in use: the injected one, else a goroutine.
func (m *networkModel) run() scanRunner {
	if m.runner != nil {
		return m.runner
	}
	return runOffUIThread
}

// safeCheck turns a panic of the checker into an unknown answer, so a
// fault cannot take the app down from its goroutine.
func safeCheck(ctx context.Context, checker networkChecker) (answer reach.Assessment) {
	defer func() {
		if r := recover(); r != nil {
			answer = reach.Assessment{Detail: fmt.Sprintf("the network check panicked: %v", r)}
		}
	}()
	return checker.Check(ctx)
}

// Without a firewall exception Windows drops inbound mDNS/IPP and iOS sees
// nothing; an elevated process closes that gap itself, as the best-effort
// startup step used to.
//
// onNetworkResult handles a newly shown answer: it logs a change of the
// verdict once, tells the user the outcome of a fix, and applies the fix
// silently once when this process may already change the firewall.
func (a *bridgeApp) onNetworkResult(res reach.Assessment) {
	m := a.network()
	a.logVerdictChange(res)
	if m.afterFix {
		m.afterFix = false
		a.postFixOutcome(res)
	}
	if res.State == reach.StateBlocked && res.Fix == reach.FixAllowFirewall && !m.autoFixTried &&
		m.fixer != nil && m.fixer.Elevated() {
		m.autoFixTried = true
		a.applyFirewallFix(false, true)
	}
}

// logVerdictChange logs the verdict when it differs from the last one
// logged, never on every poll.
func (a *bridgeApp) logVerdictChange(res reach.Assessment) {
	m := a.network()
	verdict := res.String()
	if verdict == m.lastVerdict {
		return
	}
	m.lastVerdict = verdict
	log := componentLogger(componentFirewall)
	if res.Problem() {
		log.Warn("network check found a problem", "state", res.State, "cause", res.Cause, "profile", res.Profile,
			"detail", res.Detail, "owner", res.Owner, "rules", strings.Join(res.Rules, ", "))
		return
	}
	log.Info("network check", "state", res.State, "profiles", strings.Join(res.ActiveProfiles, ", "), "detail", res.Detail)
}

// postFixOutcome says whether the fix worked, judged by the re-check.
func (a *bridgeApp) postFixOutcome(res reach.Assessment) {
	if res.State == reach.StateOK {
		a.notices.Post(ui.Toast{ID: fixSucceededText, Title: fixSucceededText, Type: "success"})
		return
	}
	toast := ui.Toast{ID: fixStillBlockedText, Title: fixStillBlockedText, Type: "error", Timeout: errorNoticeTimeout}
	if b, ok := describeNetwork(res); ok {
		toast.Description = b.Body
	}
	a.notices.Post(toast)
}

// applyFirewallFix runs the fix off the UI thread and applies its result
// on it. silent is the automatic attempt of an elevated process: it only
// logs. It does nothing while a fix is running.
func (a *bridgeApp) applyFirewallFix(allowPublic, silent bool) {
	m := a.network()
	if m.fixer == nil || m.fixing {
		return
	}
	m.fixing = true
	var err error
	fixer, ctx := m.fixer, m.ctx
	m.run()(func() { err = safeApply(ctx, fixer, allowPublic) }, func() { a.finishFirewallFix(err, silent) })
}

// safeApply runs the fixer and turns a panic into an error.
func safeApply(ctx context.Context, fixer firewallFixer, allowPublic bool) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("the firewall fix panicked: %v", r)
		}
	}()
	return fixer.Apply(ctx, allowPublic)
}

// finishFirewallFix reports the fix's result and re-checks.
func (a *bridgeApp) finishFirewallFix(err error, silent bool) {
	m := a.network()
	m.fixing = false
	log := componentLogger(componentFirewall)
	switch {
	case err == nil:
		log.Info("firewall rules updated", "silent", silent)
		m.afterFix = !silent
		a.requestNetCheck(a.currentTime(), false)
	case isCancelled(err):
		log.Info("firewall change cancelled by the user")
		a.notices.Post(ui.Toast{ID: fixCancelledText, Title: fixCancelledText})
	default:
		log.Error("firewall update failed", "err", err, "silent", silent)
		if !silent {
			a.notices.PostError(localizeFormat(a.currentLocale(), "Couldn't update the firewall: %s", firstLine(err.Error())))
		}
	}
	a.invalidateWindow()
}

func isCancelled(err error) bool { return errors.Is(err, winfw.ErrCancelled) }

// firstLine is the text up to the first line break.
func firstLine(text string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(text), "\n")
	return line
}

// openNetworkSettings opens the Windows Network status page.
func (a *bridgeApp) openNetworkSettings(c *ui.Context) {
	open := a.openURL
	if open == nil {
		open = shellOpenURL
	}
	if err := open(networkSettingsURI); err != nil {
		componentLogger(componentApp).Error("open network settings failed", "err", err)
		c.Toast(localize(c.Locale(), networkSettingsText))
	}
}

// copyDiagnostics puts the network diagnostics on the clipboard.
func (a *bridgeApp) copyDiagnostics(c *ui.Context) {
	clip := a.network().clipboard
	if clip == nil {
		clip = mygo.Clipboard
	}
	clip.WriteText(a.diagnostics())
	c.Toast(localize(c.Locale(), diagnosticsCopiedMsg))
}

// diagnostics is the text of Copy Diagnostics and of the banner's Details.
func (a *bridgeApp) diagnostics() string {
	state := a.network().state
	facts := diagnosticsFacts{Version: version, Host: a.host, IP: a.lanIP(), Port: bridgenet.DefaultPort, Server: a.serverLine()}
	return diagnosticsText(facts, state.Result(), state.HasResult())
}

// serverLine says whether the service's IPP server is listening, from
// its latest snapshot.
func (a *bridgeApp) serverLine() string {
	if !a.clientConnected() {
		return "service disconnected"
	}
	status := a.serviceListen
	if !status.Attempted {
		return "not started yet"
	}
	if status.Listening {
		return "listening on " + status.Addr
	}
	if status.Err != "" {
		return "not listening: " + status.Err
	}
	return "not listening"
}
