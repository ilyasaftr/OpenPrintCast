package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/jobhistory"
	bridgenet "github.com/ilyasaftr/OpenPrintCast/internal/net"
	"github.com/ilyasaftr/OpenPrintCast/internal/winfw"
)

// The tray is a client of the engine that owns sharing — the Windows
// service over IPC when it answers, otherwise its own in-process
// standalone fallback (see fallback.go). In service mode it never
// binds the IPP port or serves IPC, so tray and service work
// together: the service prints before sign-in, the tray is its
// window.
// ipcCaller is the tray's link to the engine; *ipc.Client is the
// production one, tests inject a fake engine.
type ipcCaller interface {
	Call(method string, params, out any) error
	Close()
}

type trayClient struct {
	mu        sync.Mutex
	ipc       ipcCaller
	mode      string // engine mode reported over IPC: service or headless
	connected atomic.Bool
}

func (c *trayClient) Call(method string, params, out any) error {
	c.mu.Lock()
	client := c.ipc
	c.mu.Unlock()
	if client == nil {
		return errIPCUnavailable
	}
	return client.Call(method, params, out)
}

func (c *trayClient) replace(client ipcCaller) {
	c.mu.Lock()
	old := c.ipc
	c.ipc = client
	c.mu.Unlock()
	if old != nil {
		old.Close()
	}
	c.connected.Store(client != nil)
}

// clientConnected reports whether the service link is up right now.
func (a *bridgeApp) clientConnected() bool {
	return a.client != nil && a.client.connected.Load()
}

// newClientBridgeApp builds the tray model from the engine's snapshot.
// Per-user UI preferences (language, last tab, update choices) still
// come from the local config; everything about sharing comes from the
// service and every change goes back over IPC.
func newClientBridgeApp(logs logControl, store configStore, local core.AppConfig,
	status ipcStatus, client ipcCaller) *bridgeApp {
	cfg := status.Config
	if client == nil {
		// Setup state: no snapshot yet, so show the last local config
		// behind the setup banner until the service answers.
		cfg = local
	}
	cfg.Language = local.Language
	cfg.LastTab = local.LastTab
	cfg.LastSettingsSection = local.LastSettingsSection
	cfg.AutoUpdateCheck = local.AutoUpdateCheck
	cfg.UpdateBeta = local.UpdateBeta
	cfg.SkippedUpdate = local.SkippedUpdate
	cfg.LastUpdateCheck = local.LastUpdateCheck
	cfg.Language = normalizeLanguage(cfg.Language)
	mygo.Updater.SetPrereleases(cfg.UpdateBeta)
	mygo.App.SetLocale(localeTag(cfg.Language))
	applyLoggingConfig(logs, cfg)

	host := status.Host
	if host == "" {
		host = bridgenet.HostLabel()
	}
	printers := printersFromIPC(status.Printers)
	shared := bridgenet.NewSharedState(printers, &core.JobLog{})
	shared.Jobs.Restore(status.Jobs)
	shared.SetPaused(status.Paused)

	tc := &trayClient{ipc: client, mode: status.Mode}
	tc.connected.Store(client != nil)
	app := &bridgeApp{
		printers:           printers,
		tab:                tabFromName(cfg.LastTab),
		settingsSection:    sectionIDOrDefault(cfg.LastSettingsSection),
		paused:             status.Paused,
		reversePageOrder:   cfg.ReversePageOrder,
		autoRotateToFit:    cfg.AutoRotateToFit,
		maxRenderDPI:       cfg.MaxRenderDPI,
		shared:             shared,
		canceler:           ipcJobCanceler{client: tc},
		store:              store,
		cfg:                cfg,
		locale:             newLocaleState(localeTag(cfg.Language)),
		host:               host,
		logs:               logs,
		openPath:           shellOpenPath,
		startupEntry:       mygoStartupItem{},
		myGoUpdaterEnabled: canUseMyGoUpdater(),
		client:             tc,
	}
	app.notifyHealth = &notificationHealth{}
	app.closeHint = trayHint{notifier: systemNotifier{onClick: app.show, health: app.notifyHealth}, locale: app.locale.Locale}
	app.update = newUpdateService(app, resolveUpdateSetup(version, updateFeedURL, os.Getenv))
	app.announcer = newJobFailureAnnouncer(
		systemNotifier{onClick: app.showJobs, health: app.notifyHealth}, shared, shared, cfg.NotifyOnFailure, app.locale.Locale,
	)
	tally := &failureTally{changed: app.invalidateFromBackground}
	app.failures = tally
	app.printerStatus = newStatusMonitor(nil, app.invalidateFromBackground)
	app.printerCompat = newCompatibilityMonitor(nil, nil, app.invalidateFromBackground)
	app.printerStatus.onNudge = app.requestServiceRefresh
	app.printerCompat.onNudge = app.requestServiceRefresh
	app.setupNetworkCheck()
	if client != nil {
		app.applyServiceSnapshot(status)
	} else {
		app.publishPrinters()
	}
	app.service = app.queryServiceState()
	componentLogger(componentApp).Info("tray ready",
		"connected", client != nil, "mode", status.Mode, "printers", app.sharedPrinterCount())
	return app
}

// printersFromIPC converts wire printers back, dropping the Print to
// Folder destination (the tray derives it from config).
func printersFromIPC(wire []ipcPrinter) []core.PrinterInfo {
	printers := make([]core.PrinterInfo, 0, len(wire))
	for _, p := range wire {
		if p.WindowsName == core.FolderPrinterName {
			continue
		}
		printers = append(printers, p.ToCore())
	}
	return printers
}

// ipcJobCanceler cancels jobs through the engine.
type ipcJobCanceler struct{ client *trayClient }

func (c ipcJobCanceler) CancelJob(id string) bool {
	var result map[string]bool
	err := c.client.Call("jobs.cancel", map[string]string{"id": id}, &result)
	return err == nil && result["cancelled"]
}

// applyServiceSnapshot folds a fresh engine snapshot into the tray
// model. UI-thread only. Local UI preferences survive; sharing state is
// the service's.
func (a *bridgeApp) applyServiceSnapshot(status ipcStatus) {
	local := a.cfg
	a.cfg = status.Config
	a.cfg.Language = local.Language
	a.cfg.LastTab = local.LastTab
	a.cfg.LastSettingsSection = local.LastSettingsSection
	a.cfg.AutoUpdateCheck = local.AutoUpdateCheck
	a.cfg.UpdateBeta = local.UpdateBeta
	a.cfg.SkippedUpdate = local.SkippedUpdate
	a.cfg.LastUpdateCheck = local.LastUpdateCheck
	a.printers = printersFromIPC(status.Printers)
	a.paused = status.Paused
	a.reversePageOrder = a.cfg.ReversePageOrder
	a.autoRotateToFit = a.cfg.AutoRotateToFit
	a.maxRenderDPI = a.cfg.MaxRenderDPI
	a.shared.SetPaused(status.Paused)
	a.details = make(map[string]ipcPrinterDetails, len(status.Details))
	for _, d := range status.Details {
		a.details[d.WindowsName] = d
	}
	if a.printerStatus != nil {
		a.printerStatus.applyDetails(status.Details)
	}
	if a.printerCompat != nil {
		a.printerCompat.applyDetails(a.printers, status.Details)
	}
	listenChanged := a.serviceListen != status.Listen
	a.serviceListen = status.Listen
	a.serviceConfigPath = status.ConfigPath
	a.serviceLogDir = status.LogDir
	if listenChanged {
		a.onServerListenChanged()
	}
	// Replace the job mirror wholesale; restored entries never notify.
	mirror := &core.JobLog{}
	mirror.Restore(status.Jobs)
	a.shared.Jobs = mirror
	if a.announcer != nil {
		a.announcer.SetEnabled(a.cfg.NotifyOnFailure)
	}
	a.publishPrinters()
	a.syncTray()
	a.invalidateWindow()
	a.maybeImportLegacy(status)
}

// maybeImportLegacy performs the one-shot legacy settings import when
// the service reports it pending. This tray runs as the original
// user — including when the installer elevated with another
// administrator's credentials — so its per-user config and history
// are the installing user's, which the elevated installer could not
// read. It runs at most once per tray process; the engine clears the
// pending state as it applies, and a tray with no legacy config still
// imports (defaults) so the window closes instead of staying open
// for a later user. Silent installs reach here on first tray launch.
func (a *bridgeApp) maybeImportLegacy(status ipcStatus) {
	if !status.ImportPending || status.Mode != "service" {
		return
	}
	if !a.importAttempted.CompareAndSwap(false, true) {
		return
	}
	go func() {
		paths := userDataPaths()
		imported := legacyImport{Config: loadConfig(paths.Config)}
		if entries, _, err := jobhistory.Open(paths.History, core.MaxLogEntries).Load(); err == nil {
			imported.History = entries
		}
		if err := a.client.Call("config.import_legacy", imported, nil); err != nil {
			var ipcErr *ipcError
			if errors.As(err, &ipcErr) && ipcErr.Code == "import_not_pending" {
				return // another tray or an admin change closed the window
			}
			componentLogger(componentApp).Warn("legacy settings import failed; will retry", "err", err)
			a.importAttempted.Store(false)
			return
		}
		componentLogger(componentApp).Info("imported legacy settings into the service")
		a.requestServiceRefresh()
	}()
}

// clientLoop keeps the tray in sync with the engine: an events
// subscription for instant failure notifications, a periodic status
// refresh for live jobs, reconnect polling when the service stops,
// standalone fallback while it is gone, and handover when it returns.
func (a *bridgeApp) clientLoop(ctx context.Context) {
	go a.clientEventLoop(ctx)
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			a.refreshFromService(ctx)
		}
	}
}

// requestServiceRefresh asks for a snapshot now instead of at the next
// poll, as after a scan. It never blocks the caller.
func (a *bridgeApp) requestServiceRefresh() {
	if a.ctx == nil {
		return
	}
	go a.refreshFromService(a.ctx)
}

func (a *bridgeApp) refreshFromService(ctx context.Context) {
	if a.fallbackActive() {
		a.refreshFallback(ctx)
		return
	}
	var status ipcStatus
	if err := a.client.Call("status", nil, &status); err != nil {
		a.refreshServiceState()
		if a.client.connected.Swap(false) {
			componentLogger(componentApp).Warn("lost connection to engine", "err", err)
			mygo.RunOnMain(func() { a.syncTray(); a.invalidateWindow() })
		}
		// Try to reconnect with a fresh connection.
		if fresh, client, ok := probeIPC(500 * time.Millisecond); ok {
			a.client.replace(client)
			a.client.mode = fresh.Mode
			componentLogger(componentApp).Info("reconnected to engine", "mode", fresh.Mode)
			mygo.RunOnMain(func() { a.applyServiceSnapshot(fresh) })
			return
		}
		// The service is gone: keep sharing standalone instead of
		// sitting disconnected. Handover repeats when it returns.
		mygo.RunOnMain(func() {
			if !a.fallbackActive() && a.startFallback() {
				a.service = a.queryServiceState()
				a.syncTray()
				a.invalidateWindow()
			}
		})
		return
	}
	a.client.connected.Store(true)
	mygo.RunOnMain(func() { a.applyServiceSnapshot(status) })
}

// refreshFallback keeps the tray in sync with its standalone engine
// and watches for the real service appearing. When it answers, the
// fallback stops (releasing port 631; the service's IPP server
// retries and takes it) and the tray becomes its client.
func (a *bridgeApp) refreshFallback(ctx context.Context) {
	if fresh, client, ok := probeIPC(500 * time.Millisecond); ok {
		componentLogger(componentApp).Info("service appeared; handing over from standalone fallback", "mode", fresh.Mode)
		fb := a.fallback.Load()
		a.fallback.Store(nil)
		fb.stop()
		a.client.replace(client)
		a.client.mode = fresh.Mode
		a.refreshServiceState()
		mygo.RunOnMain(func() { a.applyServiceSnapshot(fresh) })
		return
	}
	a.refreshServiceState()
	var status ipcStatus
	if err := a.client.Call("status", nil, &status); err != nil {
		componentLogger(componentApp).Warn("standalone fallback status failed", "err", err)
		return
	}
	mygo.RunOnMain(func() { a.applyServiceSnapshot(status) })
}

func (a *bridgeApp) clientEventLoop(ctx context.Context) {
	for ctx.Err() == nil {
		if fb := a.fallback.Load(); fb != nil {
			// Standalone: subscribe in-process, no pipe involved.
			events, unsubscribe := fb.engine.SubscribeEvents()
		eventsLoop:
			for {
				select {
				case <-ctx.Done():
					unsubscribe()
					return
				case <-fb.done:
					break eventsLoop
				case event := <-events:
					a.onServiceEvent(event)
				}
			}
			unsubscribe()
			continue
		}
		err := subscribeIPCEvents(ctx, func(event ipcEvent) {
			a.onServiceEvent(event)
		})
		if ctx.Err() != nil {
			return
		}
		componentLogger(componentApp).Warn("engine event stream ended; will resubscribe", "err", err)
		select {
		case <-ctx.Done():
			return
		case <-time.After(3 * time.Second):
		}
	}
}

// onServiceEvent handles one pushed event: failure notifications and
// the jobs badge react at once; the next status refresh reconciles the
// rest.
func (a *bridgeApp) onServiceEvent(event ipcEvent) {
	if event.Event == "listen" && event.Listen != nil {
		listen := *event.Listen
		mygo.RunOnMain(func() {
			a.serviceListen = listen
			a.onServerListenChanged()
			a.invalidateWindow()
		})
		return
	}
	if event.Event == "job" && event.Job != nil {
		job := *event.Job
		if a.announcer != nil {
			a.announcer.OnJob(job)
		}
		if tally, ok := a.failures.(*failureTally); ok {
			tally.OnJob(job)
		}
	}
	a.invalidateFromBackground()
}

// clientCall runs one mutating IPC call from the UI thread and reports
// failure as a toast, returning whether it worked. The pipe is local, so
// the call is fast; the deadline in ipcClient.call bounds the worst case.
func (a *bridgeApp) clientCall(method string, params any) bool {
	return a.clientCallErr(method, params) == nil
}

// clientCallErr is clientCall returning the failure, for callers that
// tell partial failures apart (a history file that could not be erased
// is not "your change was not saved").
func (a *bridgeApp) clientCallErr(method string, params any) error {
	if err := a.client.Call(method, params, nil); err != nil {
		var ipcErr *ipcError
		if errors.As(err, &ipcErr) && ipcErr.Code == "history_clear_failed" {
			// The setting saved; the caller tells the user the stored
			// history could not be erased.
		} else if errors.As(err, &ipcErr) && ipcErr.Code == "unauthorized" {
			a.notices.PostError("That change needs administrator rights. Run OpenPrintCast as administrator to change service settings.")
		} else {
			a.notices.PostError("Couldn't reach the OpenPrintCast service. Your change was not saved.")
		}
		componentLogger(componentApp).Warn("service call failed", "method", method, "err", err)
		return err
	}
	return nil
}

// --- Service setup ------------------------------------------------------
//
// When the engine is unreachable the tray offers the one action that
// fixes it, chosen from the SCM state: install when there is no
// service, start when it is stopped, repair (reinstall) when it claims
// to run but does not answer. The action runs elevated through the same
// helper pattern as the firewall fix; the poll loop then connects.

const serviceSetupTimeout = 2 * time.Minute

// setupAction is the CLI verb that fixes the current service state.
// Unknown (the SCM query failed) maps to repair, never install: the
// service may well exist, install would fail on that, while repair is
// idempotent — it creates a missing service and updates an existing
// one in place, then starts it.
func (a *bridgeApp) setupAction() string {
	switch {
	case a.service.State == "unknown":
		return "repair"
	case !a.service.Installed:
		return "install"
	case a.service.Running:
		return "repair"
	default:
		return "start"
	}
}

// refreshServiceState re-reads the SCM state for the setup banner. It
// is called off the UI thread (the poll loop) and at startup.
func (a *bridgeApp) queryServiceState() serviceState {
	query := a.serviceStatus
	if query == nil {
		query = newServiceController().Status
	}
	state, err := query()
	if err != nil {
		return serviceState{State: "unknown"}
	}
	return state
}

func (a *bridgeApp) refreshServiceState() {
	state := a.queryServiceState()
	mygo.RunOnMain(func() {
		if a.service != state {
			a.service = state
			a.syncTray()
			a.invalidateWindow()
		}
	})
}

// startServiceSetup runs the setup action elevated, off the UI thread,
// and reports the outcome as a toast. The poll loop connects the tray
// once the service answers.
func (a *bridgeApp) startServiceSetup() {
	if a.setupBusy {
		return
	}
	a.setupBusy = true
	action := a.setupAction()
	run := a.runSetup
	if run == nil {
		run = runElevatedServiceSetup
	}
	runner := a.setupRunner
	if runner == nil {
		runner = runOffUIThread
	}
	var err error
	runner(func() { err = run(action) }, func() {
		a.setupBusy = false
		if err != nil {
			componentLogger(componentApp).Warn("service setup failed", "action", action, "err", err)
			if errors.Is(err, winfw.ErrCancelled) {
				a.notices.PostError(localize(a.currentLocale(), "The administrator prompt was cancelled."))
			} else {
				a.notices.PostError(localize(a.currentLocale(), "Couldn't set up the OpenPrintCast service."))
			}
		} else {
			a.requestServiceRefresh()
		}
		a.invalidateWindow()
	})
}

// runElevatedServiceSetup runs `service <action>` in an elevated copy
// of this executable, which the user approves in the Windows prompt.
func runElevatedServiceSetup(action string) error {
	ctx, cancel := context.WithTimeout(context.Background(), serviceSetupTimeout)
	defer cancel()
	code, err := winfw.RunElevatedWithTimeout(ctx, "service "+action, serviceSetupTimeout)
	if err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("service %s failed (exit code %d)", action, code)
	}
	return nil
}
