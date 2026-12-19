package main

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/ipc"
	bridgenet "github.com/ilyasaftr/OpenPrintCast/internal/net"
)

// version is the bridge version reported at startup. Release builds stamp
// the tag in via -ldflags "-X main.version=..."; dev builds say "dev".
var version = "dev"

// mygoUpdaterBuild is set only by signed release builds. Source and
// development builds retain the release-page fallback.
var mygoUpdaterBuild = "false"

// bridgeApp is the tray's view-model over the service's IPC snapshots:
// printer selection, job snapshots, the paused flag, render settings,
// and the window/tray handles. Sharing itself lives in the service;
// shared is only a local mirror of its printers and jobs for rendering,
// never a server.
type bridgeApp struct {
	printers          []core.PrinterInfo
	tab               int
	settingsSection   string
	paused            bool
	printerQuery      string
	printerSearch     ui.Handle
	editingPrinter    string
	printerDialogOpen bool
	draftName         string
	draftLocation     string
	draftVirtual      bool
	sheetTab          int
	sheetFocusFrames  int

	reversePageOrder bool
	autoRotateToFit  bool
	maxRenderDPI     int

	jobsList ui.ListState

	// clock reads the time the Jobs table dates its rows against (nil:
	// the system clock); tests set it to a fixed moment.
	clock func() time.Time

	// failures counts jobs that failed while the Jobs page was not shown,
	// for the Jobs tab's badge (nil: no badge).
	failures unseenFailures

	shared   *bridgenet.SharedState
	canceler jobCanceler
	store    configStore
	cfg      core.AppConfig
	locale   *localeState

	// details caches the service's live per-printer state (supplies,
	// device facts) by Windows name, from the latest snapshot.
	details map[string]ipc.PrinterDetails
	// serviceListen, serviceConfigPath and serviceLogDir describe the
	// engine from its latest snapshot: whether IPP is listening and
	// where its config and logs live.
	serviceListen     ipc.ListenStatus
	serviceConfigPath string
	serviceLogDir     string
	// service is the SCM state behind the setup banner when the engine
	// is unreachable; setupBusy guards the elevated setup action on
	// the UI thread. setupActive is its poll-loop-visible twin: while
	// elevated setup runs, the poll must not restart the standalone
	// fallback or probe for the service (see refreshFromService).
	service     serviceState
	setupBusy   bool
	setupActive atomic.Bool
	// importAttempted guards the one-shot legacy settings import so
	// snapshot polls do not repeat it (see maybeImportLegacy).
	importAttempted atomic.Bool
	// runSetup replaces the elevated service setup in tests (nil: the
	// production helper); serviceStatus replaces the SCM query.
	runSetup      func(action string) error
	serviceStatus func() (serviceState, error)
	// setupRunner runs setup off the UI thread (nil: a goroutine).
	setupRunner scanRunner

	// printerStatus caches live printer conditions for the view, fed
	// from the service's snapshots. nil means no status is known (the
	// view then says "Status unknown").
	printerStatus *statusMonitor
	printerNames  nameSnapshot

	// printerCompat caches whether each shared printer's driver reports
	// what IPP/2.0 needs, fed from the service's snapshots. nil means
	// nothing is known (the view then shows no warning).
	printerCompat *compatibilityMonitor
	printerList   printerSnapshot

	// scans tracks Scan Again (created on first use); scanner and runScan
	// replace the spooler scan and its goroutine in tests (nil: the
	// production ones); emptyScanSeen remembers an empty scan answer.
	// scanSavedAtStart is the saved printer choices as they were when
	// the running scan began, so choices changed mid-scan can be told
	// apart from the cached ones the service result already reflects.
	scans            *scanState
	scanner          printerScanner
	runScan          scanRunner
	emptyScanSeen    bool
	scanSavedAtStart []core.PrinterEntry

	// syncMu guards the snapshot ordering counters. refreshCounter
	// stamps each status refresh as it starts; ackedCounter is the
	// stamp at the last mutation the engine acknowledged, so a
	// snapshot that started before that acknowledgement can be
	// recognised as stale and dropped instead of overwriting the
	// acknowledged change. appliedCounter is the newest snapshot
	// stamp applied, so an older response landing late cannot
	// overwrite a newer one.
	syncMu sync.Mutex
	// refreshMu serializes status refreshes: the ticker and explicit
	// requests can race, and two recoveries must not close each
	// other's connection or hand over twice. A refresh that finds one
	// already running drops out; the running one (or the stale-
	// snapshot rejection it triggers) reconciles, and the poll is
	// the backstop.
	refreshMu      sync.Mutex
	refreshCounter uint64
	ackedCounter   uint64
	appliedCounter uint64

	// net is the reachability check and the firewall fix (created on first
	// use; see network).
	net *networkModel

	// notices queues messages for the UI thread to show as toasts; errors
	// found outside the view (a failed save) reach the user through it.
	notices noticeQueue

	// closeHint explains, once per run, that closing the window keeps the
	// app in the tray (its zero value gives no hint).
	closeHint trayHint

	// host and ip describe how other devices reach this PC; ip is cached
	// because finding it opens a socket (see lanIP).
	host string
	ip   string
	ipAt time.Time

	// logs controls the process logger and names the file the tray's Open
	// Log File item opens; openPath opens it. nil means no logger and the
	// system shell.
	logs     logControl
	openPath pathOpener

	// startupEntry is the sign-in item behind the Start with Windows switch
	// (nil: always off) and openAtLogin the state that switch shows.
	startupEntry startupItem
	openAtLogin  bool

	// announcer notifies about failed jobs from the server goroutine;
	// the settings switch only flips its enabled flag.
	announcer *jobFailureAnnouncer

	// notifyHealth remembers that the system refuses notifications; the
	// notifiers write it and Settings reads it (nil: notifications work).
	notifyHealth *notificationHealth

	// update checks for new versions (nil: update checking is not set up),
	// openURL opens the download page (nil: the system shell) and
	// revealUpdates asks the Settings page to show its Updates section
	// once, as the tray's Check for Updates does.
	update              updateService
	openURL             urlOpener
	revealUpdates       bool
	myGoUpdaterEnabled  bool
	updateInstallBusy   bool
	updateInstallFailed bool
	updateInstallBeta   bool

	// raiseWindow replaces show when a tab is brought up, in tests (nil:
	// show).
	raiseWindow func()

	// client is the tray's link to the engine that owns sharing: the
	// service over IPC, or the in-process standalone fallback when
	// the service does not answer. It is always set in production.
	client *trayClient
	// fallback is the running standalone engine, nil in service
	// mode. startFallbackFn replaces it in tests.
	fallback        atomic.Pointer[fallbackEngine]
	startFallbackFn func() (*fallbackEngine, ipcStatus)

	win      *mygo.Window
	tray     *mygo.Tray
	quitting bool
	ctx      context.Context
	cancel   context.CancelFunc
}

// newBridgeApp builds the tray model. It probes the service first
// (bounded retry, so a delayed-auto-start service at boot wins); if
// the service answers, the tray is its client. If not, the tray
// starts the standalone fallback engine in-process and shares like
// the pre-service app, with the setup banner offering to install or
// start the service and the poll loop handing over when it appears.
// Only if the fallback itself cannot start does the tray open
// disconnected in the setup state.
func newBridgeApp(logs logControl) *bridgeApp {
	store := newFileConfigStore()
	local := store.Load()
	if status, client, ok := probeWithRetry(
		func() (ipcStatus, *ipcClient, bool) { return probeIPC(400 * time.Millisecond) },
		probeAttempts,
		func() { time.Sleep(400 * time.Millisecond) },
	); ok {
		return newClientBridgeApp(logs, store, local, status, client)
	}
	componentLogger(componentApp).Warn("service unreachable; starting standalone fallback")
	app := newClientBridgeApp(logs, store, local, ipcStatus{}, nil)
	if !app.startFallback() {
		componentLogger(componentApp).Warn("standalone fallback unavailable; tray opens in setup state")
	}
	return app
}
