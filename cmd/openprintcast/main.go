package main

import (
	"os"

	"github.com/egoist/mygo"

	"github.com/ilyasaftr/OpenPrintCast/internal/applog"
)

func main() {
	// Elevated helper commands come before the lock: they must not be turned
	// away by the running instance, and they never start the UI.
	if handled, code := runCommandLine(os.Args[1:]); handled {
		os.Exit(code)
	}
	// The lock comes before everything else, so a second launch never
	// touches the log or the firewall; mygo tells the running instance.
	if !mygo.App.RequestSingleInstanceLock() {
		return
	}
	// Logging next so every later failure lands in the log file.
	logs := startLogging()
	// Last hook of the quit sequence, also run when Windows ends the session.
	mygo.App.OnQuit(func() { _ = logs.Close() })
	componentLogger(componentApp).Info("openprintcast starting", "version", version, "log_path", logs.CurrentPath())
	if err := newBridgeApp(logs).run(); err != nil {
		componentLogger(componentApp).Error("app exited with error", "err", err)
		// os.Exit skips deferred calls and the quit hook, so close the log.
		_ = logs.Close()
		os.Exit(1)
	}
	// A clean return still gets a line: a window that closes on its
	// own must leave evidence of whether the event loop quit, rather
	// than ending the log at "tray ready".
	componentLogger(componentApp).Info("openprintcast exited")
}

// startLogging installs the process logger. When it cannot start, the app
// keeps running on the default logger and gets a logger that does nothing.
func startLogging() loggerHandle {
	return startLoggingAt("")
}

// startLoggingAt is startLogging with an explicit log directory; service
// mode passes the machine-wide data dir, "" keeps the per-user default.
func startLoggingAt(dir string) loggerHandle {
	logs, err := applog.Init(applog.Options{Dir: dir})
	if err != nil {
		componentLogger(componentApp).Warn("file logging unavailable", "err", err)
		return nopLogControl{}
	}
	return logs
}
