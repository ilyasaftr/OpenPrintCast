package engine

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"os"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/ipc"
)

// This file is the engine's control surface: everything the IPC server
// (and therefore the tray in client mode and the CLI) can ask the engine
// that owns sharing. Mutations mirror the tray's own semantics — publish
// to SharedState so mDNS re-advertises, persist to the config file — so
// service and tray never disagree about what is shared.

// subscribeEvents registers an event listener; the returned func removes
// it. Slow listeners drop events rather than block the engine: clients
// re-read status on reconnect, so a dropped event is never fatal.
func (e *Engine) SubscribeEvents() (<-chan ipc.Event, func()) {
	ch := make(chan ipc.Event, 32)
	e.eventsMu.Lock()
	if e.listeners == nil {
		e.listeners = map[chan ipc.Event]bool{}
	}
	e.listeners[ch] = true
	e.eventsMu.Unlock()
	return ch, func() {
		e.eventsMu.Lock()
		delete(e.listeners, ch)
		e.eventsMu.Unlock()
	}
}

func (e *Engine) emit(event ipc.Event) {
	event.Version = ipc.ProtocolVersion
	e.eventsMu.Lock()
	defer e.eventsMu.Unlock()
	for ch := range e.listeners {
		select {
		case ch <- event:
		default:
		}
	}
}

// statusSnapshot is the full state a client renders from.
func (e *Engine) StatusSnapshot() ipc.Status {
	e.mu.Lock()
	defer e.mu.Unlock()
	printers := make([]ipc.Printer, 0, len(e.printers)+1)
	for _, p := range e.printers {
		printers = append(printers, ipc.PrinterFrom(p))
	}
	if folder, ok := e.FolderPrinter(); ok {
		printers = append(printers, ipc.PrinterFrom(folder))
	}
	jobs := e.shared.Jobs.List()
	if jobs == nil {
		jobs = []core.JobEntry{}
	}
	return ipc.Status{
		Version: e.version, Mode: e.mode, Host: e.host,
		Paused: e.shared.IsPaused(), Config: e.cfg,
		Printers: printers, Jobs: jobs,
		Details: e.detailsSnapshot(), Listen: e.listenStatus(),
		ConfigPath: e.paths.Config, LogDir: e.paths.LogDir,
		ImportPending: e.importPending,
	}
}

// setPaused flips sharing on or off and tells subscribers.
func (e *Engine) SetPaused(paused bool) {
	e.shared.SetPaused(paused)
	e.emit(ipc.Event{Event: "paused", Paused: &paused})
}

// setPrinterShared turns sharing of one printer on or off, matched by
// Windows name or id, then republishes and persists like the tray does.
func (e *Engine) SetPrinterShared(name string, shared bool) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.clearImportPendingLocked()
	for i := range e.printers {
		if e.printers[i].WindowsName == name || e.printers[i].ID == name {
			e.printers[i].Enabled = shared
			e.publishPrintersLocked()
			err := e.persistPrintersLocked()
			e.emit(ipc.Event{Event: "printers"})
			return persistError(err)
		}
	}
	return &ipc.Error{Code: "not_found", Message: fmt.Sprintf("no printer named %q", name)}
}

// applyPrinterEntries replaces the per-printer customisation (share
// toggles, AirPrint names, locations, virtual overrides) from a client,
// matched by Windows name, then republishes and persists.
func (e *Engine) ApplyPrinterEntries(entries []core.PrinterEntry) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.clearImportPendingLocked()
	byName := make(map[string]core.PrinterEntry, len(entries))
	for _, entry := range entries {
		byName[WindowsNameKey(entry.WindowsName)] = entry
	}
	for i := range e.printers {
		if entry, ok := byName[WindowsNameKey(e.printers[i].WindowsName)]; ok {
			OverlaySaved(&e.printers[i], entry)
		}
	}
	e.invalidateCompat()
	e.publishPrintersLocked()
	err := e.persistPrintersLocked()
	e.emit(ipc.Event{Event: "printers"})
	return persistError(err)
}

// applyConfigPatch merges a patch into the engine config, applies the
// live effects (render settings, supply reading, history recording,
// folder destination) and persists.
func (e *Engine) ApplyConfigPatch(patch ipc.ConfigPatch) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.clearImportPendingLocked()
	cfg := &e.cfg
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
		if e.onVerboseLogging != nil {
			e.onVerboseLogging(cfg.VerboseLogging)
		}
	}
	if patch.ReadSupplyLevels != nil {
		cfg.ReadSupplyLevels = *patch.ReadSupplyLevels
		ApplyReadSupplyLevels(e.backend, *cfg)
	}
	var historyErr error
	if patch.KeepJobHistory != nil {
		if *patch.KeepJobHistory != cfg.KeepJobHistory {
			cfg.KeepJobHistory = *patch.KeepJobHistory
			if e.history != nil {
				e.history.SetEnabled(cfg.KeepJobHistory)
			}
		}
		// An explicit disable always attempts erasure, even when the
		// setting is already off: a previous Clear may have failed
		// after the setting saved, and this request is the retry.
		// Clearing an absent file is a no-op success.
		if !*patch.KeepJobHistory && e.history != nil {
			historyErr = e.history.Clear()
			if historyErr != nil {
				slog.Default().With("component", "history").Warn("could not erase job history", "err", historyErr)
			}
		}
	}
	if setter, ok := e.backend.(RenderSettingsSetter); ok {
		setter.SetRenderSettings(RenderSettingsFrom(*cfg))
	}
	if patch.Printers != nil {
		byName := make(map[string]core.PrinterEntry, len(patch.Printers))
		for _, entry := range patch.Printers {
			byName[WindowsNameKey(entry.WindowsName)] = entry
		}
		for i := range e.printers {
			if entry, ok := byName[WindowsNameKey(e.printers[i].WindowsName)]; ok {
				OverlaySaved(&e.printers[i], entry)
			}
		}
	}
	e.publishPrintersLocked()
	persistErr := e.persistPrintersLocked()
	e.emit(ipc.Event{Event: "config"})
	if historyErr != nil && persistErr != nil {
		// Both halves of the request failed; say so in one error
		// rather than hiding either behind the other.
		return &ipc.Error{Code: "persist_failed", Message: fmt.Sprintf(
			"change applied but could not be saved and will be lost on restart: %v; erasing the stored job history also failed: %v",
			persistErr, historyErr)}
	}
	if historyErr != nil {
		// The setting saved; only erasing the stored file failed, and
		// the client must be able to say so.
		return &ipc.Error{Code: "history_clear_failed", Message: historyErr.Error()}
	}
	return persistError(persistErr)
}

// persistError reports a mutation that is live in memory but did not
// reach the config file, so it would silently revert on restart. The
// caller must be able to tell the user instead of reporting success.
func persistError(err error) error {
	if err == nil {
		return nil
	}
	return &ipc.Error{Code: "persist_failed", Message: "change applied but could not be saved and will be lost on restart: " + err.Error()}
}

// setConfigKey applies one `config set key value` from the CLI. Keys use
// the config file's JSON names.
func (e *Engine) SetConfigKey(key, value string) error {
	patch, err := ipc.PatchForKey(key, value)
	if err != nil {
		return err
	}
	return e.ApplyConfigPatch(patch)
}

// rescan re-enumerates the spooler (Scan Again from a client),
// overlaying the saved choices, then republishes and persists.
func (e *Engine) Rescan() ([]ipc.Printer, error) {
	e.mu.Lock()
	e.printers = DiscoverPrinters(e.backend, e.host, e.cfg.Printers)
	e.invalidateCompat()
	e.publishPrintersLocked()
	err := e.persistPrintersLocked()
	e.mu.Unlock()
	e.emit(ipc.Event{Event: "printers"})
	return e.StatusSnapshot().Printers, persistError(err)
}

// cancelJob stops an in-flight job by id.
func (e *Engine) CancelJob(id string) bool {
	return e.shared.CancelJob(id)
}

// clearFinishedJobs drops finished jobs from the log and stored history,
// returning what was dropped so a client can offer Undo.
func (e *Engine) ClearFinishedJobs() ([]core.JobEntry, error) {
	cleared := e.shared.Jobs.TakeFinished()
	var historyErr error
	if e.history != nil {
		historyErr = e.history.Clear()
		if historyErr != nil {
			slog.Default().With("component", "history").Warn("could not erase job history", "err", historyErr)
		}
	}
	entries := cleared.Entries()
	if entries == nil {
		entries = []core.JobEntry{}
	}
	e.emit(ipc.Event{Event: "jobs"})
	return entries, historyErr
}

// reinstateJobs puts cleared jobs back (Undo of Clear Finished).
func (e *Engine) ReinstateJobs(entries []core.JobEntry) error {
	e.shared.Jobs.Reinstate(ClearedFromEntries(entries))
	var historyErr error
	if e.history != nil {
		historyErr = e.history.Restore(entries)
		if historyErr != nil {
			slog.Default().With("component", "history").Warn("could not restore job history", "err", historyErr)
		}
	}
	e.emit(ipc.Event{Event: "jobs"})
	return historyErr
}

// ClearedFromEntries rebuilds a ClearedJobs from plain entries. The
// original positions are lost over IPC, so restored jobs append in
// order; ids already present are skipped by Reinstate.
func ClearedFromEntries(entries []core.JobEntry) core.ClearedJobs {
	log := &core.JobLog{}
	for _, entry := range entries {
		log.Push(entry)
	}
	return log.TakeFinished()
}

// clearImportPendingLocked ends the one-shot legacy import window:
// an administrator changing service settings (or the import itself
// landing) means the service config is authoritative now, and a
// later tray must not overwrite it with a legacy profile. Removing
// the marker is best-effort; the in-memory flag is what this process
// enforces, and a marker that survives removal failure would only
// re-offer the same legacy import after a restart.
func (e *Engine) clearImportPendingLocked() {
	if !e.importPending {
		return
	}
	e.importPending = false
	if err := os.Remove(ImportPendingPath(e.paths)); err != nil && !os.IsNotExist(err) {
		slog.Default().With("component", "config").Warn(
			"could not remove legacy import marker", "err", err)
	}
}

// ImportLegacy applies the original user's pre-service config and
// history, once, while the import is pending. It runs in the tray's
// user context by design (the elevated installer may have run under
// another administrator's profile), so the pending gate — set only
// when install found no trusted service config, cleared by the
// import or any administrator settings change — is the
// authorization. History is adopted only into an empty job log, so
// jobs the service already recorded are never displaced.
func (e *Engine) ImportLegacy(imported ipc.LegacyImport) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.importPending {
		return &ipc.Error{Code: "import_not_pending",
			Message: "the legacy settings import is not pending"}
	}
	cfg := imported.Config
	cfg.Normalize()
	e.cfg = cfg
	e.printers = DiscoverPrinters(e.backend, e.host, cfg.Printers)
	e.invalidateCompat()
	if setter, ok := e.backend.(RenderSettingsSetter); ok {
		setter.SetRenderSettings(RenderSettingsFrom(cfg))
	}
	ApplyReadSupplyLevels(e.backend, cfg)
	if e.onVerboseLogging != nil {
		e.onVerboseLogging(cfg.VerboseLogging)
	}
	if e.history != nil {
		e.history.SetEnabled(cfg.KeepJobHistory)
	}
	if cfg.KeepJobHistory && len(imported.History) > 0 && len(e.shared.Jobs.List()) == 0 {
		e.shared.Jobs.Restore(imported.History)
		if e.history != nil {
			if err := e.history.Restore(imported.History); err != nil {
				slog.Default().With("component", "history").Warn(
					"could not store imported job history", "err", err)
			}
		}
	}
	e.clearImportPendingLocked()
	e.publishPrintersLocked()
	e.persistPrintersLocked()
	e.emit(ipc.Event{Event: "config"})
	slog.Default().With("component", "config").Info(
		"imported legacy per-user settings", "printers", len(cfg.Printers),
		"history", len(imported.History))
	return nil
}

// ipcCall dispatches one authorized IPC method.
func (e *Engine) Call(method string, params json.RawMessage) (any, error) {
	decode := func(out any) error {
		if len(params) == 0 {
			return nil
		}
		if err := json.Unmarshal(params, out); err != nil {
			return &ipc.Error{Code: "bad_request", Message: "unreadable params: " + err.Error()}
		}
		return nil
	}
	switch method {
	case "status":
		return e.StatusSnapshot(), nil
	case "printers":
		return e.StatusSnapshot().Printers, nil
	case "jobs":
		return e.StatusSnapshot().Jobs, nil
	case "config.get":
		e.mu.Lock()
		defer e.mu.Unlock()
		return e.cfg, nil
	case "pause":
		e.SetPaused(true)
		return map[string]bool{"paused": true}, nil
	case "resume":
		e.SetPaused(false)
		return map[string]bool{"paused": false}, nil
	case "printers.share", "printers.unshare":
		var p struct {
			Name string `json:"name"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		if err := e.SetPrinterShared(p.Name, method == "printers.share"); err != nil {
			return nil, err
		}
		return e.StatusSnapshot().Printers, nil
	case "printers.rescan":
		printers, err := e.Rescan()
		if err != nil {
			return nil, err
		}
		return printers, nil
	case "printers.set":
		var p struct {
			Printers []core.PrinterEntry `json:"printers"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		if err := e.ApplyPrinterEntries(p.Printers); err != nil {
			return nil, err
		}
		return e.StatusSnapshot().Printers, nil
	case "config.import_legacy":
		var imported ipc.LegacyImport
		if err := decode(&imported); err != nil {
			return nil, err
		}
		if err := e.ImportLegacy(imported); err != nil {
			return nil, err
		}
		return e.StatusSnapshot(), nil
	case "config.set":
		var patch ipc.ConfigPatch
		if err := decode(&patch); err != nil {
			return nil, err
		}
		if err := e.ApplyConfigPatch(patch); err != nil {
			return nil, err
		}
		return e.StatusSnapshot().Config, nil
	case "config.set_key":
		var p struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		if err := e.SetConfigKey(p.Key, p.Value); err != nil {
			return nil, err
		}
		return e.StatusSnapshot().Config, nil
	case "jobs.cancel":
		var p struct {
			ID string `json:"id"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		if !e.CancelJob(p.ID) {
			return nil, &ipc.Error{Code: "not_found",
				Message: "job " + p.ID + " is not running (already finished or unknown)"}
		}
		return map[string]bool{"cancelled": true}, nil
	case "jobs.clear_finished":
		entries, historyErr := e.ClearFinishedJobs()
		return map[string]any{"jobs": entries, "history_error": errText(historyErr)}, nil
	case "jobs.reinstate":
		var p struct {
			Jobs []core.JobEntry `json:"jobs"`
		}
		if err := decode(&p); err != nil {
			return nil, err
		}
		historyErr := e.ReinstateJobs(p.Jobs)
		return map[string]any{"restored": true, "history_error": errText(historyErr)}, nil
	default:
		return nil, &ipc.Error{Code: "bad_request", Message: "unknown method " + method}
	}
}

// errText is err's message, or "" when there is no error; it lets a
// result carry a partial failure (the jobs changed, the history file
// did not) without failing the whole call.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}
