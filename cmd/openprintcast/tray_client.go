package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/ipc"
	bridgenet "github.com/ilyasaftr/OpenPrintCast/internal/net"
	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

// Tray modes. The tray is either standalone (it owns sharing, as it
// always has) or a client of the engine that owns sharing — the Windows
// service or a headless process. Client mode never binds the IPP port or
// the IPC channel, so tray and service work together: the service
// prints before sign-in, the tray is its window.
type trayClient struct {
	mu        sync.Mutex
	ipc       *ipcClient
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

func (c *trayClient) replace(client *ipcClient) {
	c.mu.Lock()
	old := c.ipc
	c.ipc = client
	c.mu.Unlock()
	if old != nil {
		old.Close()
	}
	c.connected.Store(client != nil)
}

// inClientMode reports whether the tray is a service client.
func (a *bridgeApp) inClientMode() bool { return a.client != nil }

// clientConnected reports whether the service link is up right now.
func (a *bridgeApp) clientConnected() bool {
	return a.client != nil && a.client.connected.Load()
}

// newClientBridgeApp builds the tray model from the engine's snapshot.
// Per-user UI preferences (language, last tab, update choices) still
// come from the local config; everything about sharing comes from the
// service and every change goes back over IPC.
func newClientBridgeApp(logs logControl, store configStore, local core.AppConfig,
	status ipcStatus, client *ipcClient) *bridgeApp {
	cfg := status.Config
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
	backend := winspool.NewSystemBackend()
	printers := printersFromIPC(status.Printers)
	shared := bridgenet.NewSharedState(printers, &core.JobLog{})
	shared.Jobs.Restore(status.Jobs)
	shared.SetPaused(status.Paused)

	tc := &trayClient{ipc: client, mode: status.Mode}
	tc.connected.Store(true)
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
		backend:            backend,
		host:               host,
		logs:               logs,
		openPath:           shellOpenPath,
		startupEntry:       mygoStartupItem{},
		myGoUpdaterEnabled: canUseMyGoUpdater(),
		jobHistory:         nopJobHistory{}, // the service owns history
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
	app.printerStatus = newStatusMonitor(backend, app.invalidateFromBackground)
	app.printerCompat = newCompatibilityMonitor(sharedCompatibility{shared}, nil, app.invalidateFromBackground)
	app.setupNetworkCheck()
	app.publishPrinters()
	componentLogger(componentApp).Info("tray connected to engine",
		"mode", status.Mode, "printers", app.sharedPrinterCount())
	return app
}

// printersFromIPC converts wire printers back, dropping the Print to
// Folder destination (the tray derives it from config, as standalone).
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
}

// clientLoop keeps the tray in sync with the engine: an events
// subscription for instant failure notifications, a periodic status
// refresh for live jobs, and reconnect polling when the service stops.
// It never starts a competing server: a dead service shows as
// disconnected until it comes back.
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

func (a *bridgeApp) refreshFromService(ctx context.Context) {
	var status ipcStatus
	if err := a.client.Call("status", nil, &status); err != nil {
		if a.client.connected.Swap(false) {
			componentLogger(componentApp).Warn("lost connection to engine", "err", err)
			mygo.RunOnMain(func() { a.syncTray(); a.invalidateWindow() })
		}
		// Try to reconnect with a fresh connection.
		if fresh, client, ok := probeIPC(500 * time.Millisecond); ok {
			a.client.replace(client)
			componentLogger(componentApp).Info("reconnected to engine", "mode", fresh.Mode)
			mygo.RunOnMain(func() { a.applyServiceSnapshot(fresh) })
		}
		return
	}
	a.client.connected.Store(true)
	mygo.RunOnMain(func() { a.applyServiceSnapshot(status) })
}

func (a *bridgeApp) clientEventLoop(ctx context.Context) {
	for ctx.Err() == nil {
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
	if err := a.client.Call(method, params, nil); err != nil {
		var ipcErr *ipcError
		if errors.As(err, &ipcErr) && ipcErr.Code == "unauthorized" {
			a.notices.PostError("That change needs administrator rights. Run OpenPrintCast as administrator to change service settings.")
		} else {
			a.notices.PostError("Couldn't reach the OpenPrintCast service. Your change was not saved.")
		}
		componentLogger(componentApp).Warn("service call failed", "method", method, "err", err)
		return false
	}
	return true
}

// --- Standalone tray as IPC server -------------------------------------
//
// In standalone mode the tray owns sharing, so it also serves the IPC
// channel: CLI control commands work the same whether the engine is the
// service, headless, or the tray itself. Calls run on the UI thread,
// where the model lives.

type trayIPCAdapter struct {
	app *bridgeApp

	mu        sync.Mutex
	listeners map[chan ipcEvent]bool
}

func (t *trayIPCAdapter) SubscribeEvents() (<-chan ipcEvent, func()) {
	ch := make(chan ipcEvent, 32)
	t.mu.Lock()
	if t.listeners == nil {
		t.listeners = map[chan ipcEvent]bool{}
	}
	t.listeners[ch] = true
	t.mu.Unlock()
	return ch, func() {
		t.mu.Lock()
		delete(t.listeners, ch)
		t.mu.Unlock()
	}
}

func (t *trayIPCAdapter) emit(event ipcEvent) {
	event.Version = ipcProtocolVersion
	t.mu.Lock()
	defer t.mu.Unlock()
	for ch := range t.listeners {
		select {
		case ch <- event:
		default:
		}
	}
}

func (t *trayIPCAdapter) Call(method string, params json.RawMessage) (any, error) {
	type outcome struct {
		result any
		err    error
	}
	done := make(chan outcome, 1)
	mygo.RunOnMain(func() {
		result, err := t.callOnUIThread(method, params)
		done <- outcome{result, err}
	})
	select {
	case out := <-done:
		return out.result, out.err
	case <-time.After(10 * time.Second):
		return nil, &ipcError{Code: "internal", Message: "tray did not answer in time"}
	}
}

func (t *trayIPCAdapter) snapshot() ipcStatus {
	a := t.app
	printers := make([]ipcPrinter, 0, len(a.printers)+1)
	for _, p := range a.printers {
		printers = append(printers, ipcPrinterFrom(p))
	}
	if folder, ok := a.folderPrinter(); ok {
		printers = append(printers, ipcPrinterFrom(folder))
	}
	jobs := a.shared.Jobs.List()
	if jobs == nil {
		jobs = []core.JobEntry{}
	}
	return ipcStatus{
		Version: version, Mode: "standalone", Host: a.host,
		Paused: a.paused, Config: a.cfg, Printers: printers, Jobs: jobs,
	}
}

func (t *trayIPCAdapter) callOnUIThread(method string, params json.RawMessage) (any, error) {
	a := t.app
	decode := func(out any) error {
		if len(params) == 0 {
			return nil
		}
		if err := json.Unmarshal(params, out); err != nil {
			return &ipcError{Code: "bad_request", Message: "unreadable params: " + err.Error()}
		}
		return nil
	}
	switch method {
	case "status":
		return t.snapshot(), nil
	case "printers":
		return t.snapshot().Printers, nil
	case "jobs":
		return t.snapshot().Jobs, nil
	case "config.get":
		return a.cfg, nil
	case "pause":
		a.setPaused(true)
		return map[string]bool{"paused": true}, nil
	case "resume":
		a.setPaused(false)
		return map[string]bool{"paused": false}, nil
	case "printers.share", "printers.unshare":
		var p struct {
			Name string `json:"name"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		for _, printer := range a.printers {
			if printer.WindowsName == p.Name || printer.ID == p.Name {
				a.setPrinterShared(printer.WindowsName, method == "printers.share")
				return t.snapshot().Printers, nil
			}
		}
		return nil, &ipcError{Code: "not_found", Message: "no printer named " + p.Name}
	case "printers.set":
		var p struct {
			Printers []core.PrinterEntry `json:"printers"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		a.printers = applySavedPrinters(a.printers, p.Printers)
		a.printersChanged()
		return t.snapshot().Printers, nil
	case "printers.rescan":
		scanned := seedPrintersWithSaved(a.backend, a.host, a.cfg.Printers)
		a.applyScan(scanned, nil)
		return t.snapshot().Printers, nil
	case "config.set":
		var patch configPatch
		if err := decode(&patch); err != nil {
			return nil, err
		}
		applyPatchToConfig(&a.cfg, patch)
		a.reversePageOrder = a.cfg.ReversePageOrder
		a.autoRotateToFit = a.cfg.AutoRotateToFit
		a.maxRenderDPI = a.cfg.MaxRenderDPI
		if patch.Printers != nil {
			a.printers = applySavedPrinters(a.printers, patch.Printers)
		}
		a.publishPrinters()
		a.persistSettings()
		a.invalidateWindow()
		return a.cfg, nil
	case "config.set_key":
		var p struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		patch, err := patchForKey(p.Key, p.Value)
		if err != nil {
			return nil, err
		}
		applyPatchToConfig(&a.cfg, patch)
		a.reversePageOrder = a.cfg.ReversePageOrder
		a.autoRotateToFit = a.cfg.AutoRotateToFit
		a.maxRenderDPI = a.cfg.MaxRenderDPI
		a.publishPrinters()
		a.persistSettings()
		a.invalidateWindow()
		return a.cfg, nil
	case "jobs.cancel":
		var p struct {
			ID string `json:"id"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		if !a.shared.CancelJob(p.ID) {
			return nil, &ipcError{Code: "not_found",
				Message: "job " + p.ID + " is not running (already finished or unknown)"}
		}
		return map[string]bool{"cancelled": true}, nil
	case "jobs.clear_finished":
		cleared, _ := a.clearFinishedJobs()
		entries := cleared.Entries()
		if entries == nil {
			entries = []core.JobEntry{}
		}
		return entries, nil
	case "jobs.reinstate":
		var p struct {
			Jobs []core.JobEntry `json:"jobs"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		a.shared.Jobs.Reinstate(clearedFromEntries(p.Jobs))
		_ = a.history().Restore(p.Jobs)
		return map[string]bool{"restored": true}, nil
	default:
		return nil, &ipcError{Code: "bad_request", Message: "unknown method " + method}
	}
}

// applyPatchToConfig merges a configPatch into cfg (the tray-side twin
// of engine.applyConfigPatch, without engine live effects).
func applyPatchToConfig(cfg *core.AppConfig, patch configPatch) {
	if patch.MaxRenderDPI != nil {
		cfg.MaxRenderDPI = core.ClampRenderDPI(*patch.MaxRenderDPI)
	}
	if patch.ReversePageOrder != nil {
		cfg.ReversePageOrder = *patch.ReversePageOrder
	}
	if patch.AutoRotateToFit != nil {
		cfg.AutoRotateToFit = *patch.AutoRotateToFit
	}
	if patch.ShowVirtualPrinters != nil {
		cfg.ShowVirtualPrinters = *patch.ShowVirtualPrinters
	}
	if patch.FolderEnabled != nil {
		cfg.FolderEnabled = *patch.FolderEnabled
	}
	if patch.FolderPath != nil {
		cfg.FolderPath = *patch.FolderPath
	}
	if patch.NotifyOnFailure != nil {
		cfg.NotifyOnFailure = *patch.NotifyOnFailure
	}
	if patch.VerboseLogging != nil {
		cfg.VerboseLogging = *patch.VerboseLogging
	}
	if patch.KeepJobHistory != nil {
		cfg.KeepJobHistory = *patch.KeepJobHistory
	}
	if patch.ReadSupplyLevels != nil {
		cfg.ReadSupplyLevels = *patch.ReadSupplyLevels
	}
}

// serveStandaloneIPC serves the IPC channel from the standalone tray so
// CLI control works in every mode. Failure only logs: the tray still
// shares printers, clients just cannot reach it.
func (a *bridgeApp) serveStandaloneIPC(ctx context.Context) {
	a.ipcAdapter = &trayIPCAdapter{app: a}
	a.shared.Jobs.Observe(func(job core.JobEntry) {
		a.ipcAdapter.emit(ipcEvent{Event: "job", Job: &job})
	})
	listener, err := listenIPC()
	if err != nil {
		componentLogger(componentApp).Warn("ipc channel unavailable; CLI control will not reach the tray", "err", err)
		return
	}
	server := &ipc.Server{Handler: a.ipcAdapter, Identify: ipc.IdentifyClient}
	go server.Serve(ctx, listener)
}
