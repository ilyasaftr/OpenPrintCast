package main

import (
	"encoding/json"
	"sync"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// fakeLogControl records verbosity changes and serves a settable path.
type fakeLogControl struct {
	mu      sync.Mutex
	path    string
	verbose []bool
}

func (f *fakeLogControl) SetVerbose(v bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.verbose = append(f.verbose, v)
}

func (f *fakeLogControl) CurrentPath() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.path
}

func (f *fakeLogControl) setPath(path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.path = path
}

func (f *fakeLogControl) calls() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]bool(nil), f.verbose...)
}

// fakeStartupItem is a login item that remembers its state and can fail.
type fakeStartupItem struct {
	enabled bool
	err     error
	calls   []bool
}

func (f *fakeStartupItem) Enabled() bool { return f.enabled }

func (f *fakeStartupItem) SetEnabled(on bool) error {
	f.calls = append(f.calls, on)
	if f.err != nil {
		return f.err
	}
	f.enabled = on
	return nil
}

// openRecorder is a pathOpener that records the paths it was given.
type openRecorder struct {
	paths []string
	err   error
}

func (r *openRecorder) open(path string) error {
	r.paths = append(r.paths, path)
	return r.err
}

// fakeHistoryStore is a historyStore that records what it is told and can
// fail Clear.
type fakeHistoryStore struct {
	mu       sync.Mutex
	observed []string
	clears   int
	clearErr error

	restored   [][]string
	restoreErr error
}

func (f *fakeHistoryStore) Observe(entry core.JobEntry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.observed = append(f.observed, entry.ID)
}

func (f *fakeHistoryStore) Clear() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.clears++
	return f.clearErr
}

func (f *fakeHistoryStore) Restore(entries []core.JobEntry) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	ids := make([]string, len(entries))
	for i, e := range entries {
		ids[i] = e.ID
	}
	f.restored = append(f.restored, ids)
	return f.restoreErr
}

func (f *fakeHistoryStore) restores() [][]string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([][]string(nil), f.restored...)
}

func (f *fakeHistoryStore) state() (observed []string, clears int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.observed...), f.clears
}

// fakeEngine stands in for the service behind IPC in tray tests: it
// records calls, applies config patches and printer entries to its own
// config (persisted at path, so tests can read what the service saved)
// and drives a fake job history when one is set.
type fakeEngine struct {
	mu          sync.Mutex
	cfg         core.AppConfig
	path        string
	calls       []string
	patches     []configPatch
	printerSets [][]core.PrinterEntry
	history     jobHistory
	jobs        *core.JobLog
	rescan      []core.PrinterInfo
	err         error
}

func (f *fakeEngine) Close() {}

func (f *fakeEngine) Call(method string, params, out any) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, method)
	if f.err != nil {
		return f.err
	}
	decode := func(dst any) {
		if params == nil {
			return
		}
		data, _ := json.Marshal(params)
		_ = json.Unmarshal(data, dst)
	}
	respond := func(value any) error {
		if out == nil {
			return nil
		}
		data, err := json.Marshal(value)
		if err != nil {
			return err
		}
		return json.Unmarshal(data, out)
	}
	switch method {
	case "status":
		status := ipcStatus{Version: version, Mode: "service", Host: "PC", Config: f.cfg}
		if f.jobs != nil {
			status.Jobs = f.jobs.List()
		}
		return respond(status)
	case "config.set":
		var patch configPatch
		decode(&patch)
		f.patches = append(f.patches, patch)
		applyPatchForTest(&f.cfg, patch)
		if f.path != "" {
			_ = f.cfg.SaveConfig(f.path)
		}
		if patch.KeepJobHistory != nil && f.history != nil {
			f.history.SetEnabled(*patch.KeepJobHistory)
			if !*patch.KeepJobHistory {
				if err := f.history.Clear(); err != nil {
					return &ipcError{Code: "history_clear_failed", Message: err.Error()}
				}
			}
		}
		return respond(f.cfg)
	case "printers.set":
		var p struct {
			Printers []core.PrinterEntry `json:"printers"`
		}
		decode(&p)
		f.printerSets = append(f.printerSets, p.Printers)
		f.cfg.Printers = p.Printers
		if f.path != "" {
			_ = f.cfg.SaveConfig(f.path)
		}
		return respond([]ipcPrinter{})
	case "printers.rescan":
		// Like the engine: saved choices overlay the discovery and
		// the result persists.
		printers := applySavedPrinters(append([]core.PrinterInfo(nil), f.rescan...), f.cfg.Printers)
		if f.path != "" {
			_ = f.cfg.SaveConfig(f.path)
		}
		wire := make([]ipcPrinter, 0, len(printers))
		for _, printer := range printers {
			wire = append(wire, ipcPrinterFrom(printer))
		}
		return respond(wire)
	case "jobs.clear_finished":
		// Like the engine: the receipt is what its own log dropped,
		// predecessors included.
		var cleared core.ClearedJobs
		if f.jobs != nil {
			cleared = f.jobs.TakeFinished()
		}
		historyErr := ""
		if f.history != nil {
			if err := f.history.Clear(); err != nil {
				historyErr = err.Error()
			}
		}
		items := cleared.Items()
		if items == nil {
			items = []core.ClearedJob{}
		}
		return respond(map[string]any{"jobs": items, "history_error": historyErr})
	case "jobs.reinstate":
		var p struct {
			Jobs []core.ClearedJob `json:"jobs"`
		}
		decode(&p)
		cleared := core.ClearedJobsFromItems(p.Jobs)
		restored := 0
		if f.jobs != nil {
			restored = f.jobs.Reinstate(cleared)
		}
		historyErr := ""
		if f.history != nil {
			if err := f.history.Restore(cleared.Entries()); err != nil {
				historyErr = err.Error()
			}
		}
		return respond(map[string]any{"restored": restored, "history_error": historyErr})
	case "jobs.cancel":
		return respond(map[string]bool{"cancelled": true})
	default:
		return respond(map[string]bool{"ok": true})
	}
}

// applyPatchForTest merges a config patch the way the engine does,
// minus live effects.
func applyPatchForTest(cfg *core.AppConfig, patch configPatch) {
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

// fakeEngineOf returns the fake engine behind a test app's client.
func fakeEngineOf(app *bridgeApp) *fakeEngine {
	if app.client == nil {
		return nil
	}
	fake, _ := app.client.ipc.(*fakeEngine)
	return fake
}
