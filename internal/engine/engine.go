package engine

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/ipc"
	bridgenet "github.com/ilyasaftr/OpenPrintCast/internal/net"
	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

// Engine is the core of the bridge: config, spooler backend,
// discovered printers, the shared state the IPP server reads, and job
// history. The Windows service runs it (serve --headless runs it in the
// foreground for debugging); the tray is only its IPC client.
type Engine struct {
	// mu guards cfg and printers against IPC clients; the IPP server
	// only ever reads snapshots through SharedState.
	mu      sync.Mutex
	cfg     core.AppConfig
	paths   Paths
	backend winspool.Backend
	host    string
	// mode names this engine in IPC status: "service", "headless"
	// or "standalone" (the tray's in-process fallback).
	mode     string
	noIPC    bool
	version  string
	printers []core.PrinterInfo
	shared   *bridgenet.SharedState
	history  *HistoryRecorder
	// importPending mirrors the import-pending marker file: the
	// one-shot legacy import from the original user's profile is
	// still owed (see ImportPendingFileName). Guarded by mu.
	importPending bool

	eventsMu  sync.Mutex
	listeners map[chan ipc.Event]bool

	// compatCache holds IPP/2.0 verdicts by printer ID (see details.go).
	compatCache map[string]compatEntry
	// onVerboseLogging applies the verbose-logging setting to the host
	// process logger; nil means the host has no logger to switch.
	onVerboseLogging func(bool)
}

// Options parameterises New. The zero value is a headless engine
// over per-user paths, the system backend and all queues.
type Options struct {
	// paths locates config, logs and job history; the zero value means
	// UserDataPaths().
	Paths Paths
	// backend is the spooler; nil means winspool.NewSystemBackend().
	Backend winspool.Backend
	// host labels this PC in advertised printer names; "" means
	// bridgenet.HostLabel().
	Host string
	// localOnly drops per-user printer connections (remote queues) from
	// discovery. Service mode sets it: connections belong to a signed-in
	// user and do not exist in Session 0.
	LocalOnly bool
	// mode names the engine in IPC status; "" means "headless".
	Mode string
	// Version is reported in IPC status.
	Version string
	// OnVerboseLogging is called with the persisted verbosity at
	// startup and whenever a client changes it, so the service log
	// follows the setting the tray switch controls.
	OnVerboseLogging func(bool)
	// WorkerExe, when set, renders each job in a supervised child
	// process (`WorkerExe worker render`) so a driver crash or hang
	// cannot take the service down. Empty renders in-process (tests).
	WorkerExe string
	// WorkerTimeout bounds one render job; zero means
	// DefaultWorkerTimeout.
	WorkerTimeout time.Duration
	// NoIPC skips the IPC listener. The tray's standalone fallback
	// sets it: it talks to its in-process engine directly, and must
	// not squat the service pipe name, so the real service can start
	// later and take over without a pipe fight.
	NoIPC bool
}

// New loads the config from opts.Paths, seeds printers from the
// spooler and builds the shared handoff for the server, mirroring
// newBridgeApp. It persists the discovered printer entries back to the
// config, as the tray does, so toggles and renames survive restarts.
func New(opts Options) *Engine {
	paths := opts.Paths
	if paths.Config == "" {
		paths = UserDataPaths()
	}
	backend := opts.Backend
	if backend == nil {
		backend = winspool.NewSystemBackend()
	}
	if opts.LocalOnly {
		backend = NewLocalOnlyBackend(backend)
	}
	host := opts.Host
	if host == "" {
		host = bridgenet.HostLabel()
	}

	cfg := LoadConfigFile(paths.Config)
	if setter, ok := backend.(RenderSettingsSetter); ok {
		setter.SetRenderSettings(RenderSettingsFrom(cfg))
	}
	ApplyReadSupplyLevels(backend, cfg)
	printers := DiscoverPrinters(backend, host, cfg.Printers)

	shared := bridgenet.NewSharedState(printers, &core.JobLog{})
	shared.SetSpooler(backend)
	// spooler is replaced below once the engine exists to read settings
	// from, when worker isolation is on.
	history := AttachJobHistory(shared.Jobs, paths.History, cfg.KeepJobHistory)

	mode := opts.Mode
	if mode == "" {
		mode = "headless"
	}
	_, markerErr := os.Stat(ImportPendingPath(paths))
	e := &Engine{
		cfg: cfg, paths: paths, backend: backend, host: host, mode: mode, version: opts.Version,
		importPending: markerErr == nil,
		noIPC:         opts.NoIPC,
		printers:      printers, shared: shared, history: history,
		onVerboseLogging: opts.OnVerboseLogging,
	}
	if e.onVerboseLogging != nil {
		e.onVerboseLogging(cfg.VerboseLogging)
	}
	if opts.WorkerExe != "" {
		shared.SetSpooler(workerSpooler{
			backendForwarder: backendForwarder{backend: backend},
			supervisor:       &renderSupervisor{exe: opts.WorkerExe, timeout: opts.WorkerTimeout},
			settings: func() workerSpec {
				cfg := e.Config()
				return workerSpec{
					MaxDPI: cfg.MaxRenderDPI, Reverse: cfg.ReversePageOrder,
					AutoFit: cfg.AutoRotateToFit,
				}
			},
		})
	}
	shared.ObserveListen(func(bridgenet.ListenStatus) {
		listen := e.listenStatus()
		e.emit(ipc.Event{Event: "listen", Listen: &listen})
	})
	shared.Jobs.Observe(func(job core.JobEntry) {
		e.emit(ipc.Event{Event: "job", Job: &job})
	})
	e.publishPrinters()
	e.persistPrinters()
	slog.Default().With("component", "engine").Info("headless engine ready",
		"printers", e.SharedPrinterCount(), "config", paths.Config, "local_only", opts.LocalOnly)
	return e
}

// run serves IPP + mDNS and the IPC channel until ctx is cancelled,
// with the same retry backoff the tray uses. Cancelling ctx withdraws
// the mDNS advertisement through RunForever's shutdown. The IPC listener
// is best-effort: if another engine already owns it (a second headless
// copy), this engine still serves printers and only logs the conflict —
// clients keep talking to the first engine.
func (e *Engine) Run(ctx context.Context) {
	if e.noIPC {
		RunServerForever(ctx, e.shared, bridgenet.DefaultPort)
		return
	}
	if listener, err := ipc.Listen(); err != nil {
		slog.Default().With("component", "engine").Warn("ipc channel unavailable; tray and CLI control will not reach this engine", "err", err)
	} else {
		server := &ipc.Server{Handler: e, Identify: ipc.IdentifyClient}
		go server.Serve(ctx, listener)
		slog.Default().With("component", "engine").Info("ipc channel listening", "mode", e.mode)
	}
	RunServerForever(ctx, e.shared, bridgenet.DefaultPort)
}

// folderPrinter is the Print to Folder destination for this engine's
// config, when shared and a folder is chosen.
func (e *Engine) FolderPrinter() (core.PrinterInfo, bool) {
	return FolderPrinterFor(e.cfg, e.host)
}

// publishPrinters pushes a snapshot copy to the server so the engine
// slice is never shared across goroutines.
func (e *Engine) publishPrinters() {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.publishPrintersLocked()
}

// publishPrintersLocked is publishPrinters with e.mu already held.
func (e *Engine) publishPrintersLocked() {
	snapshot := append([]core.PrinterInfo(nil), e.printers...)
	if folder, ok := e.FolderPrinter(); ok {
		snapshot = append(snapshot, folder)
	}
	e.shared.SetPrinters(snapshot)
}

// sharedPrinterCount counts the destinations currently shared, including
// Print to Folder.
func (e *Engine) SharedPrinterCount() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	n := 0
	for _, p := range e.printers {
		if p.Enabled {
			n++
		}
	}
	if _, ok := e.FolderPrinter(); ok {
		n++
	}
	return n
}

// persistPrinters writes the discovered per-printer customisation back to
// the config file, keyed by Windows name, mirroring the tray. Startup
// discovery is best-effort, so a failure is only logged: serving must
// not depend on it. User-requested mutations use persistPrintersLocked
// and return the failure to their caller instead.
func (e *Engine) persistPrinters() {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.persistPrintersLocked(); err != nil {
		slog.Default().With("component", "config").Warn("could not persist printers", "path", e.paths.Config, "err", err)
	}
}

// persistPrintersLocked is persistPrinters with e.mu already held. The
// live config is updated either way; the error reports that the file
// did not follow, so the change would not survive a restart.
func (e *Engine) persistPrintersLocked() error {
	entries := make([]core.PrinterEntry, 0, len(e.printers))
	for _, p := range e.printers {
		entries = append(entries, core.PrinterEntry{
			WindowsName:     p.WindowsName,
			AirPrintName:    p.AirPrintName,
			Location:        p.Location,
			Enabled:         p.Enabled,
			VirtualOverride: p.VirtualOverride,
		})
	}
	e.cfg.Printers = entries
	return e.cfg.SaveConfig(e.paths.Config)
}

// LocalOnlyBackend hides per-user printer connections from discovery:
// descriptors the spooler marks remote are connections to another print
// server, owned by a signed-in user, and must not be shared from
// Session 0. Everything else passes through to the wrapped backend
// (see backendForwarder), so capability probes (color, duplex,
// orientation, supplies) and the settings setters keep working.
type LocalOnlyBackend struct {
	backendForwarder
}

// NewLocalOnlyBackend wraps backend with local-only discovery.
func NewLocalOnlyBackend(backend winspool.Backend) LocalOnlyBackend {
	return LocalOnlyBackend{backendForwarder{backend: backend}}
}

// ListPrinters returns only machine-wide local queues.
func (b LocalOnlyBackend) ListPrinters() []winspool.PrinterDescriptor {
	all := b.backend.ListPrinters()
	local := make([]winspool.PrinterDescriptor, 0, len(all))
	for _, d := range all {
		if d.IsRemote {
			slog.Default().With("component", "engine").Info("skipping per-user printer connection in service mode", "printer", d.Name)
			continue
		}
		local = append(local, d)
	}
	return local
}

// FolderPrinterFor builds the Print to Folder destination from cfg, or
// reports false when it is not shared or no absolute folder is chosen.
// Shared by the tray model and the headless engine.
func FolderPrinterFor(cfg core.AppConfig, host string) (core.PrinterInfo, bool) {
	if !cfg.FolderEnabled || !filepath.IsAbs(cfg.FolderPath) {
		return core.PrinterInfo{}, false
	}
	color, duplex := true, false
	folder := core.NewPrinterInfo(FolderPrinterID, core.FolderPrinterName,
		"Print to Folder ("+host+")", "", true)
	folder.ColorCapable = &color
	folder.DuplexCapable = &duplex
	folder.FolderPath = cfg.FolderPath
	return folder, true
}

// Config returns a copy of the engine-owned configuration.
func (e *Engine) Config() core.AppConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.cfg
}

// Paths returns the files this engine owns.
func (e *Engine) Paths() Paths { return e.paths }

// Backend returns the spooler backend (read-only queries for clients in
// the same process; mutations go through the control API).
func (e *Engine) Backend() winspool.Backend { return e.backend }

// Host returns the PC label used in advertised printer names.
func (e *Engine) Host() string { return e.host }

// Mode returns "service" or "headless".
func (e *Engine) Mode() string { return e.mode }

// Printers returns a snapshot of discovered printers.
func (e *Engine) Printers() []core.PrinterInfo {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]core.PrinterInfo(nil), e.printers...)
}

// Shared returns the IPP shared state (listen status, job log) for
// in-process readers such as diagnostics.
func (e *Engine) Shared() *bridgenet.SharedState { return e.shared }
