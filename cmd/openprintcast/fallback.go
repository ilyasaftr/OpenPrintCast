package main

import (
	"context"
	"encoding/json"
	"time"

	"github.com/ilyasaftr/OpenPrintCast/internal/engine"
)

// Standalone fallback: when the Windows service is not installed, not
// running, or does not answer, the tray runs the engine in-process
// and shares printers itself, exactly like the pre-service app. The
// setup banner stays as an offer to install/start/repair the
// service, not a dead end with printers=0.
//
// Mode rules, in order:
//   - Service answers IPC: client mode. Machine config in
//     %ProgramData%\OpenPrintCast wins; mutations need admin.
//   - Service does not answer after a bounded retry: standalone
//     fallback. Per-user config wins, settings change without admin,
//     per-user printer connections are shared like before. The
//     fallback engine serves no IPC pipe, so it never squats the
//     service pipe name.
//   - Service is enabled from the banner: the fallback stops first,
//     releasing port 631, and only then does the elevated setup
//     install/start the service, so the service binds the port
//     cleanly instead of failing with "port already in use" against
//     this app and retrying while the tray reports a conflict. If
//     setup fails or the administrator prompt is cancelled, the
//     fallback starts again and standalone sharing resumes.
//   - Service appears later (started elsewhere, e.g. services.msc
//     or the installer): the poll loop hands over — stop the
//     fallback, releasing port 631, then connect as a client. The
//     service's IPP server retries on a short backoff and takes the
//     port; there is a brief sharing gap during handover.
//   - Service dies mid-session: the next failed refresh starts the
//     fallback again, and handover repeats when it returns.
//   - Fallback itself fails to start: disconnected setup state, as
//     before, with the banner offering the fix.
//
// Config never merges at runtime: each mode reads and writes only its
// own file. Installing the service marks a one-shot import pending
// when no trusted machine config exists, and the tray performs it
// from the original user's profile over IPC (see maybeImportLegacy);
// after that the machine config is the service's, and standalone
// changes made later stay in the per-user file and apply again only
// in fallback.

const standaloneMode = "standalone"

// probeAttempts bounds how long startup waits for a service that is
// still starting (delayed auto-start at boot) before falling back,
// so the fallback does not steal port 631 from a service that was
// about to answer.
const probeAttempts = 5

// probeWithRetry probes until ok or attempts run out, sleeping
// between tries. Pure apart from the injected probe and sleep.
func probeWithRetry(probe func() (ipcStatus, *ipcClient, bool), attempts int, sleep func()) (ipcStatus, *ipcClient, bool) {
	for i := 0; i < attempts; i++ {
		if status, client, ok := probe(); ok {
			return status, client, true
		}
		if i+1 < attempts {
			sleep()
		}
	}
	return ipcStatus{}, nil, false
}

// fallbackEngine is a running in-process engine plus its stop.
type fallbackEngine struct {
	engine *engine.Engine
	cancel context.CancelFunc
	done   chan struct{}
}

// stop cancels the engine and waits for it to release port 631,
// bounded so handover cannot hang the poll loop.
func (f *fallbackEngine) stop() {
	f.cancel()
	select {
	case <-f.done:
	case <-time.After(10 * time.Second):
		componentLogger(componentApp).Warn("standalone fallback did not stop in time; handing over anyway")
	}
}

// localEngineCaller is the tray's link to its fallback engine: the
// same Call surface as IPC, dispatched in-process. No pipe, no
// authorization check — it is the same user and process, like the
// pre-service app. Service mode keeps its pipe ACL and admin model
// untouched.
type localEngineCaller struct{ engine *engine.Engine }

func (c localEngineCaller) Call(method string, params, out any) error {
	var raw json.RawMessage
	if params != nil {
		data, err := json.Marshal(params)
		if err != nil {
			return err
		}
		raw = data
	}
	result, err := c.engine.Call(method, raw)
	if err != nil {
		return err
	}
	if out == nil || result == nil {
		return nil
	}
	data, err := json.Marshal(result)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, out)
}

func (c localEngineCaller) Close() {}

// startFallbackEngine builds and runs the standalone engine over
// per-user paths. Worker isolation stays on, as in service mode.
func startFallbackEngine(logs logControl) (*fallbackEngine, ipcStatus) {
	exe, _ := serviceExePath()
	var onVerbose func(bool)
	if logs != nil {
		onVerbose = logs.SetVerbose
	}
	eng := engine.New(engine.Options{
		Paths:            userDataPaths(),
		Mode:             standaloneMode,
		Version:          version,
		NoIPC:            true,
		WorkerExe:        exe,
		OnVerboseLogging: onVerbose,
	})
	ctx, cancel := context.WithCancel(context.Background())
	fb := &fallbackEngine{engine: eng, cancel: cancel, done: make(chan struct{})}
	go func() {
		defer close(fb.done)
		eng.Run(ctx)
	}()
	return fb, eng.StatusSnapshot()
}

// fallbackActive reports whether the tray is sharing standalone.
func (a *bridgeApp) fallbackActive() bool { return a.fallback.Load() != nil }

// stopFallback stops the standalone engine, releasing port 631, and
// reports whether one was running. The caller owns what replaces it:
// handover connects to the service, tray-initiated setup runs the
// elevated install/start next, and a failed setup starts the
// fallback again. Safe off the UI thread; stop waits for the engine
// to release the port.
func (a *bridgeApp) stopFallback() bool {
	fb := a.fallback.Swap(nil)
	if fb == nil {
		return false
	}
	fb.stop()
	return true
}

// startFallback switches the tray to standalone sharing. UI-thread
// or startup only; the poll loop hands over through
// refreshFromService.
func (a *bridgeApp) startFallback() bool {
	start := a.startFallbackFn
	if start == nil {
		start = func() (*fallbackEngine, ipcStatus) { return startFallbackEngine(a.logs) }
	}
	fb, status := start()
	if fb == nil {
		return false
	}
	a.fallback.Store(fb)
	a.client.replace(localEngineCaller{engine: fb.engine})
	a.client.mode = standaloneMode
	componentLogger(componentApp).Info("standalone fallback sharing started",
		"printers", fb.engine.SharedPrinterCount())
	a.applyServiceSnapshot(status)
	return true
}
