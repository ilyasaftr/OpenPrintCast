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

// normalizeCaller turns a typed nil *ipcClient into a nil interface.
// Storing the typed nil would pass every nil check and panic on the
// first call, exactly when startup could not reach the engine and the
// tray most needs its reconnect path.
func normalizeCaller(client ipcCaller) ipcCaller {
	if client == nil {
		return nil
	}
	if typed, ok := client.(*ipcClient); ok && typed == nil {
		return nil
	}
	return client
}

func (c *trayClient) Call(method string, params, out any) error {
	client := c.current()
	if client == nil {
		return errIPCUnavailable
	}
	return client.Call(method, params, out)
}

// current is the caller in use right now, or nil while disconnected.
func (c *trayClient) current() ipcCaller {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.ipc
}

func (c *trayClient) replace(client ipcCaller) {
	client = normalizeCaller(client)
	c.mu.Lock()
	old := c.ipc
	c.ipc = client
	c.mu.Unlock()
	if old != nil && old != client {
		old.Close()
	}
	c.connected.Store(client != nil)
}

// replaceIfCurrent swaps in client only when failed is still the
// caller in use, reporting whether it did. Two refreshes can fail on
// the same dead connection and both probe for a replacement; the
// second must not close the first recovery's live connection out from
// under a command using it. The caller closes client when this
// reports false.
func (c *trayClient) replaceIfCurrent(failed, client ipcCaller) bool {
	client = normalizeCaller(client)
	c.mu.Lock()
	if c.ipc != failed {
		c.mu.Unlock()
		return false
	}
	c.ipc = client
	c.mu.Unlock()
	if failed != nil && failed != client {
		failed.Close()
	}
	c.connected.Store(client != nil)
	return true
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
	client = normalizeCaller(client)
	cfg := status.Config
	if client == nil {
		// Setup state: no snapshot yet, so show the last local config
		// behind the setup banner until the service answers.
		cfg = local
	}
	cfg.Language = local.Language
	cfg.LastTab = local.LastTab
	cfg.AutoUpdateCheck = local.AutoUpdateCheck
	cfg.UpdateBeta = local.UpdateBeta
	cfg.SkippedUpdate = local.SkippedUpdate
	cfg.LastUpdateCheck = local.LastUpdateCheck
	cfg.LastSettingsSection = "" // deprecated; Settings opens on General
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
		settingsSection:    sectionGeneral, // Settings always opens on General; revealUpdates is the one exception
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
	a.cfg.LastSettingsSection = "" // deprecated; Settings opens on General
	a.cfg.Language = local.Language
	a.cfg.LastTab = local.LastTab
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
	// The snapshot is authoritative for verbose logging too: a change
	// made through the CLI (or a rejected tray edit snapping back)
	// must reach the tray logger, not just the switch.
	a.logger().SetVerbose(a.cfg.VerboseLogging)
	// A successful snapshot proves the printer list is readable again,
	// so a scan failure left over from before a reconnect or handover
	// must not keep warning over a list that renders.
	a.scanState().ClearFailure()
	// Mirror publication only: applying a snapshot must never request
	// another one, or the tray refreshes in an unbounded cycle.
	a.publishPrintersMirror()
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
		a.markMutationAcked()
		a.requestServiceRefresh()
	}()
}

// nextRefreshStamp stamps a status refresh as it starts.
func (a *bridgeApp) nextRefreshStamp() uint64 {
	a.syncMu.Lock()
	defer a.syncMu.Unlock()
	a.refreshCounter++
	return a.refreshCounter
}

// markMutationAcked records that the engine acknowledged a change the
// tray made: any snapshot that started before now may predate it and
// must not overwrite it when it lands.
func (a *bridgeApp) markMutationAcked() {
	a.syncMu.Lock()
	defer a.syncMu.Unlock()
	a.ackedCounter = a.refreshCounter
}

// snapshotCurrent reports whether the snapshot stamped stamp may be
// applied: it started after the last acknowledged mutation and is not
// older than the newest snapshot already applied. Applying records it.
func (a *bridgeApp) snapshotCurrent(stamp uint64) bool {
	a.syncMu.Lock()
	defer a.syncMu.Unlock()
	if stamp <= a.ackedCounter || stamp < a.appliedCounter {
		return false
	}
	a.appliedCounter = stamp
	return true
}

// applySnapshotIfCurrent applies a refresh's snapshot on the UI thread
// unless it is stale, in which case a fresh snapshot is requested to
// reconcile the model with the engine.
func (a *bridgeApp) applySnapshotIfCurrent(stamp uint64, status ipcStatus) {
	if !a.snapshotCurrent(stamp) {
		a.requestServiceRefresh()
		return
	}
	a.applyServiceSnapshot(status)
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
	if !a.refreshMu.TryLock() {
		return
	}
	defer a.refreshMu.Unlock()
	if a.setupActive.Load() {
		// Elevated setup is installing/starting the service (the
		// administrator prompt may not even be answered yet) and the
		// fallback was stopped to release port 631 for it. Polling
		// now would restart the fallback and steal the port back, so
		// the service would fail to bind with "port already in use".
		// startServiceSetup's completion reconciles: it reconnects
		// on success and restarts the fallback on failure.
		return
	}
	if a.fallbackActive() {
		a.refreshFallback(ctx)
		return
	}
	stamp := a.nextRefreshStamp()
	failed := a.client.current()
	var status ipcStatus
	if err := a.client.Call("status", nil, &status); err != nil {
		a.refreshServiceState()
		// Only the refresh that still owns the dead connection acts
		// on the failure: a concurrent refresh may already have
		// reconnected (or started the fallback), and its live
		// connection must not be closed or marked disconnected here.
		if a.client.current() != failed {
			return
		}
		if a.client.connected.Swap(false) {
			componentLogger(componentApp).Warn("lost connection to engine", "err", err)
			mygo.RunOnMain(func() { a.syncTray(); a.invalidateWindow() })
		}
		// Try to reconnect with a fresh connection, swapping it in
		// only if the failed one is still current.
		if fresh, client, ok := probeIPC(500 * time.Millisecond); ok {
			if !a.client.replaceIfCurrent(failed, client) {
				client.Close() // another recovery already reconnected
				return
			}
			a.client.mode = fresh.Mode
			componentLogger(componentApp).Info("reconnected to engine", "mode", fresh.Mode)
			mygo.RunOnMain(func() { a.applySnapshotIfCurrent(stamp, fresh) })
			return
		}
		if a.client.current() != failed {
			return // recovered while probing; do not fall back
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
	mygo.RunOnMain(func() { a.applySnapshotIfCurrent(stamp, status) })
}

// refreshFallback keeps the tray in sync with its standalone engine
// and watches for the real service appearing. When it answers, the
// fallback stops (releasing port 631; the service's IPP server
// retries and takes it) and the tray becomes its client.
func (a *bridgeApp) refreshFallback(ctx context.Context) {
	stamp := a.nextRefreshStamp()
	if fresh, client, ok := probeIPC(500 * time.Millisecond); ok {
		componentLogger(componentApp).Info("service appeared; handing over from standalone fallback", "mode", fresh.Mode)
		a.stopFallback()
		a.client.replace(client)
		a.client.mode = fresh.Mode
		a.refreshServiceState()
		mygo.RunOnMain(func() { a.applySnapshotIfCurrent(stamp, fresh) })
		return
	}
	a.refreshServiceState()
	var status ipcStatus
	if err := a.client.Call("status", nil, &status); err != nil {
		componentLogger(componentApp).Warn("standalone fallback status failed", "err", err)
		return
	}
	mygo.RunOnMain(func() { a.applySnapshotIfCurrent(stamp, status) })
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
	if event.Event == "paused" && event.Paused != nil {
		// Keep the mirror's paused flag current between snapshots, so
		// a pause made elsewhere (the CLI) is reflected at once — the
		// announcer also matches the pause-rejection reason itself,
		// for a job event that outruns even this.
		paused := *event.Paused
		a.shared.SetPaused(paused)
		mygo.RunOnMain(func() {
			a.paused = paused
			a.syncTray()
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
			a.markMutationAcked()
		} else if errors.As(err, &ipcErr) && ipcErr.Code == "unauthorized" {
			a.notices.PostError("That change needs administrator rights. Run OpenPrintCast as administrator to change service settings.")
		} else {
			a.notices.PostError("Couldn't reach the OpenPrintCast service. Your change was not saved.")
		}
		componentLogger(componentApp).Warn("service call failed", "method", method, "err", err)
		// Reconcile from the engine so a rejected edit snaps back to
		// the service's state instead of lingering until the next poll.
		a.requestServiceRefresh()
		return err
	}
	a.markMutationAcked()
	a.requestServiceRefresh()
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
// and reports the outcome as a toast. When the standalone fallback is
// sharing, it stops first (releasing port 631) and only then does the
// elevated setup install/start the service, so the service binds the
// port cleanly instead of failing with "port already in use" against
// this app. On failure or a cancelled prompt the fallback starts
// again; on success a refresh connects the tray to the service.
func (a *bridgeApp) startServiceSetup() {
	if a.setupBusy {
		return
	}
	a.setupBusy = true
	a.setupActive.Store(true)
	action := a.setupAction()
	hadFallback := a.fallbackActive()
	run := a.runSetup
	if run == nil {
		run = runElevatedServiceSetup
	}
	runner := a.setupRunner
	if runner == nil {
		runner = runOffUIThread
	}
	var err error
	runner(func() {
		if hadFallback {
			a.stopFallback()
			// The tray must not keep pointing at the stopped local
			// engine: disconnected until the service answers (or
			// the fallback restarts after a failed setup).
			a.client.replace(nil)
		}
		err = run(action)
	}, func() {
		a.setupBusy = false
		a.setupActive.Store(false)
		if err != nil {
			componentLogger(componentApp).Warn("service setup failed", "action", action, "err", err)
			if errors.Is(err, winfw.ErrCancelled) {
				a.notices.PostError(localize(a.currentLocale(), "The administrator prompt was cancelled."))
			} else {
				a.notices.PostError(localize(a.currentLocale(), "Couldn't set up the OpenPrintCast service."))
			}
			if hadFallback && !a.fallbackActive() {
				// Standalone sharing resumes; the banner offers
				// the service again.
				a.startFallback()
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
