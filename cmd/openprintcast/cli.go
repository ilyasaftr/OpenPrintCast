package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/engine"
	"github.com/ilyasaftr/OpenPrintCast/internal/jobhistory"
	bridgenet "github.com/ilyasaftr/OpenPrintCast/internal/net"
	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

// cliEnv carries the CLI's dependencies so dispatch and output stay
// unit-testable off Windows with fakes.
type cliEnv struct {
	out     io.Writer
	errOut  io.Writer
	backend func() winspool.Backend
	service serviceController
	// serve runs the headless engine until ctx is cancelled.
	serve func(ctx context.Context, paths dataPaths, localOnly bool) error
	// paths resolves the data layout for a mode.
	paths    func(serviceMode bool) dataPaths
	host     func() string
	exePath  func() (string, error)
	spooler  func() (string, error)
	portFree func(port int) bool
	// ipc dials the running engine for control commands; nil (tests)
	// means no engine is reachable.
	ipc func(timeout time.Duration) (*ipcClient, error)
	// setupLog records a service install/repair outcome with its
	// error detail; nil in tests. The tray runs repair elevated and
	// hidden, so without this the toast failure has no recorded
	// reason anywhere the user can read.
	setupLog func(action string, code int, detail string)
}

// defaultCLIEnv wires the production dependencies.
func defaultCLIEnv() cliEnv {
	return cliEnv{
		out:     os.Stdout,
		errOut:  os.Stderr,
		backend: func() winspool.Backend { return winspool.NewSystemBackend() },
		service: newServiceController(),
		serve: func(ctx context.Context, paths dataPaths, localOnly bool) error {
			logs := startLoggingAt(paths.LogDir)
			defer logs.Close()
			exe, _ := serviceExePath()
			eng := engine.New(engine.Options{Paths: paths, LocalOnly: localOnly, Version: version, OnVerboseLogging: logs.SetVerbose, WorkerExe: exe})
			eng.Run(ctx)
			return nil
		},
		ipc:      dialIPC,
		setupLog: logServiceSetup,
		paths:    dataPathsFor,
		host:     bridgenet.HostLabel,
		exePath:  serviceExePath,
		spooler:  spoolerState,
		portFree: func(port int) bool {
			ln, err := net.Listen("tcp", fmt.Sprintf(":%d", port))
			if err != nil {
				return false
			}
			ln.Close()
			return true
		},
	}
}

// cliCommands are the subcommands the CLI implements. Control commands
// (pause, share, config, jobs cancel) talk to the running engine over
// IPC; read commands work from the data files when no engine answers.
var cliCommands = map[string]bool{
	"serve": true, "status": true, "printers": true, "jobs": true,
	"doctor": true, "logs": true, "service": true, "worker": true,
	"pause": true, "resume": true, "share": true, "unshare": true,
	"config": true,
	"help":   true, "-h": true, "--help": true,
}

// runCLI dispatches a CLI subcommand. handled=false means args are not a
// CLI command (no args, or a flag the tray/updater/firewall helpers own)
// and startup should continue as before.
func runCLI(args []string, env cliEnv) (handled bool, code int) {
	if len(args) == 0 {
		return false, exitOK
	}
	cmd, rest := args[0], args[1:]
	if !cliCommands[cmd] {
		if strings.HasPrefix(cmd, "-") {
			return false, exitOK // tray, updater and firewall flags
		}
		fmt.Fprintf(env.errOut, "unknown command %q\n\n", cmd)
		fmt.Fprint(env.errOut, cliHelp)
		return true, exitBadUsage
	}
	switch cmd {
	case "help", "-h", "--help":
		fmt.Fprint(env.out, cliHelp)
		return true, exitOK
	case "serve":
		return true, cliServe(rest, env)
	case "status":
		return true, cliStatus(rest, env)
	case "printers":
		return true, cliPrinters(rest, env)
	case "jobs":
		return true, cliJobs(rest, env)
	case "doctor":
		return true, cliDoctor(rest, env)
	case "logs":
		return true, cliLogs(rest, env)
	case "service":
		return true, cliService(rest, env)
	case "pause":
		return true, cliPauseResume(rest, env, true)
	case "resume":
		return true, cliPauseResume(rest, env, false)
	case "share":
		return true, cliShare(rest, env, true)
	case "unshare":
		return true, cliShare(rest, env, false)
	case "config":
		return true, cliConfig(rest, env)
	case "worker":
		// Internal: the engine spawns `worker render` per job; it is
		// handled before the CLI so its pipe protocol stays clean.
		return true, usageError(env, "worker render (internal)")
	}
	return true, exitBadUsage
}

// cliFlags are the flags the read commands share.
type cliFlags struct {
	json        bool
	serviceMode bool
	rest        []string
}

// parseCLIFlags extracts --json and --service; anything else is left in
// rest for the command to validate.
func parseCLIFlags(args []string) cliFlags {
	var flags cliFlags
	for _, arg := range args {
		switch arg {
		case "--json":
			flags.json = true
		case "--service":
			flags.serviceMode = true
		default:
			flags.rest = append(flags.rest, arg)
		}
	}
	return flags
}

// usageError reports a bad invocation of one command.
func usageError(env cliEnv, usage string) int {
	fmt.Fprintf(env.errOut, "usage: OpenPrintCast.exe %s\n", usage)
	return exitBadUsage
}

// writeJSON prints v as indented JSON for --json output.
func writeJSON(env cliEnv, v any) int {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		fmt.Fprintf(env.errOut, "encode output: %v\n", err)
		return exitFailed
	}
	fmt.Fprintln(env.out, string(data))
	return exitOK
}

// cliServe runs the headless engine in the foreground until interrupted.
// It is an advanced/debug command; the Windows service is the supported
// always-on mode.
func cliServe(args []string, env cliEnv) int {
	flags := parseCLIFlags(args)
	for _, arg := range flags.rest {
		if arg != "--headless" {
			return usageError(env, "serve --headless [--service]")
		}
	}
	// Ordinary headless debugging stays in the per-user data; only
	// --service touches the machine-wide service config, matching the
	// help text. engine.New persists printer discovery into whichever
	// config it is given, so this choice is not cosmetic.
	paths := env.paths(flags.serviceMode)
	fmt.Fprintf(env.out, "OpenPrintCast %s serving headless on port %d (config %s); Ctrl+C to stop\n",
		version, bridgenet.DefaultPort, paths.Config)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := env.serve(ctx, paths, flags.serviceMode); err != nil {
		fmt.Fprintf(env.errOut, "serve: %v\n", err)
		return exitFailed
	}
	return exitOK
}

// statusReport is the `status` output, human and JSON alike.
type statusReport struct {
	Version        string       `json:"version"`
	Mode           string       `json:"mode"` // service, headless, or not-running
	Host           string       `json:"host"`
	Port           int          `json:"port"`
	ConfigPath     string       `json:"config_path"`
	LogDir         string       `json:"log_dir"`
	PrintersTotal  int          `json:"printers_total"`
	PrintersShared int          `json:"printers_shared"`
	Paused         bool         `json:"paused"`
	Service        serviceState `json:"service"`
}

func cliStatus(args []string, env cliEnv) int {
	flags := parseCLIFlags(args)
	if len(flags.rest) > 0 {
		return usageError(env, "status [--json] [--service]")
	}
	paths := env.paths(true)
	// A running engine (service or headless) is the source of truth;
	// file inspection is the fallback when nothing answers.
	if env.ipc != nil {
		if client, err := env.ipc(ipcDialTimeout); err == nil {
			defer client.Close()
			if live, err := client.Status(); err == nil {
				return cliStatusLive(env, flags, paths, live)
			}
		}
	}
	cfg := loadConfig(paths.Config)
	printers := discoverPrinters(localOnlyBackend{Backend: env.backend()}, env.host(), cfg.Printers)
	shared := 0
	for _, p := range printers {
		if p.Enabled {
			shared++
		}
	}
	if _, ok := folderPrinterFor(cfg, env.host()); ok {
		shared++
	}
	state, err := env.service.Status()
	if err != nil {
		fmt.Fprintf(env.errOut, "service status: %v\n", err)
		return exitFailed
	}
	mode := "not-running"
	report := statusReport{
		Version: version, Mode: mode, Host: env.host(), Port: bridgenet.DefaultPort,
		ConfigPath: paths.Config, LogDir: paths.LogDir,
		PrintersTotal: len(printers), PrintersShared: shared, Service: state,
	}
	if flags.json {
		return writeJSON(env, report)
	}
	fmt.Fprintf(env.out, "OpenPrintCast %s on %s (port %d)\n", report.Version, report.Host, report.Port)
	fmt.Fprintf(env.out, "Mode: %s\nConfig: %s\nLogs: %s\n", report.Mode, report.ConfigPath, report.LogDir)
	fmt.Fprintf(env.out, "Printers: %d shared of %d discovered\n", report.PrintersShared, report.PrintersTotal)
	fmt.Fprintf(env.out, "Windows service: %s\n", report.Service.State)
	return exitOK
}

// cliStatusLive renders status from the running engine's snapshot.
func cliStatusLive(env cliEnv, flags cliFlags, paths dataPaths, live ipcStatus) int {
	shared := 0
	for _, p := range live.Printers {
		if p.Enabled {
			shared++
		}
	}
	state, err := env.service.Status()
	if err != nil {
		state = serviceState{State: "unknown"}
	}
	report := statusReport{
		Version: live.Version, Mode: live.Mode, Host: live.Host,
		Port: bridgenet.DefaultPort, ConfigPath: paths.Config, LogDir: paths.LogDir,
		PrintersTotal: len(live.Printers), PrintersShared: shared,
		Paused: live.Paused, Service: state,
	}
	if flags.json {
		return writeJSON(env, report)
	}
	fmt.Fprintf(env.out, "OpenPrintCast %s on %s (port %d)\n", report.Version, report.Host, report.Port)
	fmt.Fprintf(env.out, "Mode: %s (engine running)\nConfig: %s\nLogs: %s\n", report.Mode, report.ConfigPath, report.LogDir)
	fmt.Fprintf(env.out, "Printers: %d shared of %d discovered\n", report.PrintersShared, report.PrintersTotal)
	if report.Paused {
		fmt.Fprintln(env.out, "Sharing: paused")
	}
	fmt.Fprintf(env.out, "Windows service: %s\n", report.Service.State)
	return exitOK
}

// printerReport is one row of `printers` output.
type printerReport struct {
	ID           string `json:"id"`
	WindowsName  string `json:"windows_name"`
	AirPrintName string `json:"airprint_name"`
	Location     string `json:"location,omitempty"`
	Enabled      bool   `json:"enabled"`
	Virtual      bool   `json:"virtual"`
	Remote       bool   `json:"remote"` // per-user connection; excluded in service mode
	Default      bool   `json:"default"`
	Driver       string `json:"driver,omitempty"`
}

// cliPrinterReports lists what is shared. A running engine is the
// source of truth — its snapshot already includes the Print to Folder
// destination, which backend discovery never sees. Offline, discovery
// over the service config plus the folder destination from that same
// config gives the same list.
func cliPrinterReports(env cliEnv) []printerReport {
	if env.ipc != nil {
		if client, err := env.ipc(ipcDialTimeout); err == nil {
			defer client.Close()
			if live, err := client.Status(); err == nil {
				reports := make([]printerReport, 0, len(live.Printers))
				for _, p := range live.Printers {
					reports = append(reports, printerReport{
						ID: p.ID, WindowsName: p.WindowsName, AirPrintName: p.AirPrintName,
						Location: p.Location, Enabled: p.Enabled, Virtual: p.IsVirtual,
						Remote: p.IsRemote, Default: p.IsDefault, Driver: p.DriverName,
					})
				}
				return reports
			}
		}
	}
	paths := env.paths(true)
	cfg := loadConfig(paths.Config)
	backend := localOnlyBackend{Backend: env.backend()}
	printers := discoverPrinters(backend, env.host(), cfg.Printers)
	if folder, ok := folderPrinterFor(cfg, env.host()); ok {
		printers = append(printers, folder)
	}
	reports := make([]printerReport, 0, len(printers))
	for _, p := range printers {
		reports = append(reports, printerReport{
			ID: p.ID, WindowsName: p.WindowsName, AirPrintName: p.AirPrintName,
			Location: p.Location, Enabled: p.Enabled, Virtual: p.IsVirtual,
			Remote: p.IsRemote, Default: p.IsDefault, Driver: p.DriverName,
		})
	}
	return reports
}

func cliPrinters(args []string, env cliEnv) int {
	flags := parseCLIFlags(args)
	if len(flags.rest) > 0 && (flags.rest[0] == "share" || flags.rest[0] == "unshare") {
		rest := append([]string{}, flags.rest[1:]...)
		if flags.json {
			rest = append(rest, "--json")
		}
		return cliShare(rest, env, flags.rest[0] == "share")
	}
	if len(flags.rest) > 0 {
		return usageError(env, "printers [--json] [--service] | printers share|unshare <name>")
	}
	reports := cliPrinterReports(env)
	if flags.json {
		return writeJSON(env, reports)
	}
	if len(reports) == 0 {
		fmt.Fprintln(env.out, "No printers discovered.")
		return exitOK
	}
	for _, r := range reports {
		shared := "not shared"
		if r.Enabled {
			shared = "shared"
		}
		notes := []string{shared}
		if r.Default {
			notes = append(notes, "default")
		}
		if r.Virtual {
			notes = append(notes, "virtual")
		}
		if r.Remote {
			notes = append(notes, "per-user connection")
		}
		fmt.Fprintf(env.out, "%s — %s (%s)\n", r.WindowsName, r.AirPrintName, strings.Join(notes, ", "))
	}
	return exitOK
}

func cliJobs(args []string, env cliEnv) int {
	flags := parseCLIFlags(args)
	if len(flags.rest) > 0 {
		if flags.rest[0] == "cancel" {
			return cliJobsCancel(args, env, flags)
		}
		return usageError(env, "jobs [--json] [--service] | jobs cancel <job id>")
	}
	paths := env.paths(true)
	store := jobhistory.Open(paths.History, core.MaxLogEntries)
	entries, skipped, err := store.Load()
	if err != nil {
		fmt.Fprintf(env.errOut, "read job history: %v\n", err)
		return exitFailed
	}
	if skipped > 0 {
		fmt.Fprintf(env.errOut, "warning: skipped %d unreadable job history lines\n", skipped)
	}
	if flags.json {
		if entries == nil {
			entries = []core.JobEntry{}
		}
		return writeJSON(env, entries)
	}
	if len(entries) == 0 {
		fmt.Fprintln(env.out, "No finished jobs recorded.")
		return exitOK
	}
	for _, e := range entries {
		when := time.Unix(e.CreatedAt, 0).Format("2006-01-02 15:04")
		line := fmt.Sprintf("%s  %-10s  %s  %s", when, e.Status, e.PrinterID, e.Filename)
		if e.Reason != "" {
			line += " — " + e.Reason
		}
		fmt.Fprintln(env.out, line)
	}
	return exitOK
}

// doctorCheck is one `doctor` result.
type doctorCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

func cliDoctor(args []string, env cliEnv) int {
	flags := parseCLIFlags(args)
	if len(flags.rest) > 0 {
		return usageError(env, "doctor [--json] [--service]")
	}
	paths := env.paths(true)
	var checks []doctorCheck
	add := func(name string, ok bool, detail string) {
		checks = append(checks, doctorCheck{Name: name, OK: ok, Detail: detail})
	}

	if _, err := os.Stat(paths.Config); err == nil {
		add("config", true, paths.Config)
	} else {
		add("config", true, paths.Config+" (absent; defaults will be used)")
	}
	if err := os.MkdirAll(paths.LogDir, configDirMode); err != nil {
		add("log directory", false, fmt.Sprintf("%s: %v", paths.LogDir, err))
	} else {
		add("log directory", true, paths.LogDir)
	}
	cfg := loadConfig(paths.Config)
	printers := discoverPrinters(localOnlyBackend{Backend: env.backend()}, env.host(), cfg.Printers)
	shared := 0
	for _, p := range printers {
		if p.Enabled {
			shared++
		}
	}
	add("printers", len(printers) > 0,
		fmt.Sprintf("%d discovered, %d shared", len(printers), shared))
	if env.portFree(bridgenet.DefaultPort) {
		add("IPP port", true, fmt.Sprintf("port %d is free", bridgenet.DefaultPort))
	} else {
		add("IPP port", true, fmt.Sprintf("port %d is in use (OpenPrintCast or another IPP server is likely running)", bridgenet.DefaultPort))
	}
	if state, err := env.spooler(); err == nil {
		add("Print Spooler", state == "running", state)
	} else {
		add("Print Spooler", true, "not applicable on this platform")
	}
	if state, err := env.service.Status(); err == nil {
		add("Windows service", state.Installed && state.Running, state.State)
	} else {
		add("Windows service", false, err.Error())
	}

	allOK := true
	for _, c := range checks {
		if !c.OK {
			allOK = false
		}
	}
	if flags.json {
		code := writeJSON(env, checks)
		if code != exitOK {
			return code
		}
	} else {
		for _, c := range checks {
			mark := "ok  "
			if !c.OK {
				mark = "FAIL"
			}
			fmt.Fprintf(env.out, "[%s] %s: %s\n", mark, c.Name, c.Detail)
		}
	}
	if !allOK {
		return exitFailed
	}
	return exitOK
}

func cliLogs(args []string, env cliEnv) int {
	flags := parseCLIFlags(args)
	tail := 50
	for i := 0; i < len(flags.rest); i++ {
		if flags.rest[i] == "--tail" && i+1 < len(flags.rest) {
			n, err := strconv.Atoi(flags.rest[i+1])
			if err != nil || n < 0 {
				return usageError(env, "logs [--tail N] [--service]")
			}
			tail = n
			i++
			continue
		}
		return usageError(env, "logs [--tail N] [--service]")
	}
	paths := env.paths(true)
	path, err := newestLogFile(paths.LogDir)
	if err != nil {
		fmt.Fprintf(env.errOut, "logs: %v\n", err)
		return exitFailed
	}
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintf(env.errOut, "read log: %v\n", err)
		return exitFailed
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	if tail < len(lines) {
		lines = lines[len(lines)-tail:]
	}
	for _, line := range lines {
		fmt.Fprintln(env.out, line)
	}
	return exitOK
}

// newestLogFile finds the most recently modified *.log in dir.
func newestLogFile(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", fmt.Errorf("read log directory %s: %w", dir, err)
	}
	type candidate struct {
		path string
		mod  time.Time
	}
	var candidates []candidate
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".log") {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		candidates = append(candidates, candidate{filepath.Join(dir, entry.Name()), info.ModTime()})
	}
	if len(candidates) == 0 {
		return "", fmt.Errorf("no log files in %s", dir)
	}
	sort.Slice(candidates, func(i, j int) bool { return candidates[i].mod.After(candidates[j].mod) })
	return candidates[0].path, nil
}

// logServiceSetup writes a service install/repair outcome to the
// machine-wide log, where the tray user can read it (Users have read
// on the data dir). The elevated setup child is hidden, so this is
// the only place its failure reason survives.
func logServiceSetup(action string, code int, detail string) {
	logs := startLoggingAt(serviceDataPaths().LogDir)
	defer func() { _ = logs.Close() }()
	if code == exitOK {
		componentLogger(componentApp).Info("service setup finished", "action", action)
		return
	}
	componentLogger(componentApp).Error("service setup failed",
		"action", action, "exit_code", code, "detail", strings.TrimSpace(detail))
}

func cliService(args []string, env cliEnv) int {
	if len(args) == 0 {
		return usageError(env, "service install|uninstall|start|stop|repair|status")
	}
	switch args[0] {
	case "install", "repair":
		// Tee stderr so the failure reason reaches the log file as
		// well as the terminal or installer's captured output.
		var detail bytes.Buffer
		env.errOut = io.MultiWriter(env.errOut, &detail)
		var code int
		if args[0] == "install" {
			code = cliServiceInstall(env)
		} else {
			code = cliServiceRepair(env)
		}
		if env.setupLog != nil {
			env.setupLog(args[0], code, detail.String())
		}
		return code
	case "uninstall":
		return cliServiceAction(env, "uninstalled", env.service.Uninstall)
	case "start":
		return cliServiceAction(env, "started", env.service.Start)
	case "stop":
		return cliServiceAction(env, "stopped", env.service.Stop)
	case "status":
		state, err := env.service.Status()
		if err != nil {
			fmt.Fprintf(env.errOut, "service status: %v\n", err)
			return exitFailed
		}
		if len(args) > 1 && args[1] == "--json" {
			return writeJSON(env, state)
		}
		fmt.Fprintf(env.out, "Windows service %s: %s\n", serviceName, state.State)
		if state.Installed {
			fmt.Fprintf(env.out, "Account: %s\nConfig: %s\n", state.Account, serviceDataPaths().Config)
		}
		return exitOK
	case serviceRunArg:
		// Internal: the SCM starts the service with this subcommand.
		if err := env.service.Run(); err != nil {
			fmt.Fprintf(env.errOut, "service run: %v\n", err)
			return exitFailed
		}
		return exitOK
	default:
		return usageError(env, "service install|uninstall|start|stop|repair|status")
	}
}

// cliServiceInstall prepares the protected data directory, creates
// the service and starts it. Administrator rights are required; the
// SCM error says so when they are missing.
func cliServiceInstall(env cliEnv) int {
	return cliServiceInstallOrRepair(env, false)
}

// cliServiceRepair makes the service registration match this binary
// and starts it, keeping the machine-wide config and logs. An
// existing service is updated in place rather than deleted and
// recreated, so install-over-top cannot fail on a registration merely
// marked for deletion while another process holds a handle to it. It
// also works when no service is installed yet, which is why the
// installer and the tray setup banner both call it.
func cliServiceRepair(env cliEnv) int {
	return cliServiceInstallOrRepair(env, true)
}

func cliServiceInstallOrRepair(env cliEnv, repair bool) int {
	// Protected directory first, provenance before trust: a local
	// user can pre-create %ProgramData%\OpenPrintCast\config.json
	// before first install, and its contents (shared printers, the
	// Print to Folder path) must never become authoritative merely
	// by existing. PrepareDataDir locks the directory down and
	// quarantines untrusted files; legitimate service files from a
	// previous install are preserved.
	prep, err := env.service.PrepareDataDir()
	if err != nil {
		fmt.Fprintf(env.errOut, "prepare service data: %v\n", err)
		return exitFailed
	}
	for _, name := range prep.Quarantined {
		fmt.Fprintf(env.out, "Moved aside untrusted pre-existing %s in %s (kept as %s.untrusted-*).\n",
			name, serviceDataDir(), name)
	}
	// No config import from this process: it runs elevated, and when
	// UAC used another administrator's credentials its profile is
	// that administrator's, not the installing user's. When no
	// trusted service config exists, mark the one-shot import
	// pending instead; the tray, running as the original user,
	// performs it over IPC on first connect. Silent installs import
	// on the first tray launch.
	importPending := false
	if !prep.ConfigPresent {
		marker := importPendingPath(env.paths(true))
		if err := os.WriteFile(marker, []byte("legacy settings import pending\n"), 0o600); err != nil {
			fmt.Fprintf(env.errOut, "mark settings import pending: %v\n", err)
			return exitFailed
		}
		importPending = true
	}
	exe, err := env.exePath()
	if err != nil {
		fmt.Fprintf(env.errOut, "locate executable: %v\n", err)
		return exitFailed
	}
	spec := buildServiceSpec(exe)
	if repair {
		err = env.service.Repair(spec)
	} else {
		err = env.service.Install(spec)
	}
	if err != nil {
		verb := "install"
		if repair {
			verb = "repair"
		}
		fmt.Fprintf(env.errOut, "%s service: %v\n", verb, err)
		return exitFailed
	}
	fmt.Fprintf(env.out, "Installed Windows service %s (account %s, delayed auto-start).\n", serviceName, serviceAccount)
	if err := env.service.Start(); err != nil {
		fmt.Fprintf(env.errOut, "service installed but could not start: %v\n", err)
		return exitFailed
	}
	fmt.Fprintln(env.out, "Service started. Printing now works before anyone signs in.")
	if importPending {
		fmt.Fprintln(env.out, "Your existing OpenPrintCast settings will be imported when you open the app.")
	}
	fmt.Fprintln(env.out, "Note: per-user printer connections are not shared in service mode; use local USB or TCP/IP queues.")
	return exitOK
}

func cliServiceAction(env cliEnv, done string, action func() error) int {
	if err := action(); err != nil {
		fmt.Fprintf(env.errOut, "service: %v\n", err)
		return exitFailed
	}
	fmt.Fprintf(env.out, "Windows service %s %s.\n", serviceName, done)
	return exitOK
}

// cliHelp is the --help text. It documents the PowerShell console quirk
// of a GUI-subsystem exe used as a CLI.
const cliHelp = `OpenPrintCast — share this PC's printers as AirPrint / IPP Everywhere.

Usage:
  OpenPrintCast.exe                  Start the tray app (default)
  OpenPrintCast.exe <command>        Run a command below and exit

Commands:
  status [--json]                    Version, mode, printers, service state
  printers [--json]                  Discovered printers and sharing state
  jobs [--json]                      Finished job history
  doctor [--json]                    Check config, printers, port, spooler, service
  logs [--tail N]                    Print the newest service log (default 50 lines)
  serve --headless [--service]       Run the engine in the foreground (debug/CI)
  service install                    Install + start the Windows service (admin)
  service uninstall|start|stop       Manage the Windows service (admin)
  service repair                     Reinstall + start the service (admin)
  service status [--json]            Windows service state
  pause | resume                     Pause/resume sharing (running engine, admin)
  share <printer name>               Share a printer (running engine, admin)
  unshare <printer name>             Stop sharing a printer (admin)
  printers share|unshare <name>      Same as share/unshare
  jobs cancel <job id>               Cancel a running job
  config get [key] [--json]          Show engine settings (running engine)
  config set <key> <value>           Change a setting (admin), e.g.
                                     config set reverse_page_order true
  help                               This text

The Windows service owns sharing and its data lives in
%ProgramData%\OpenPrintCast; status, printers, jobs, doctor and logs
inspect that. --service is accepted for compatibility and changes
nothing, except on serve --headless, where it uses the service data
and local printers only.
--json prints machine-readable output; exit codes are 0 ok, 1 failed,
2 bad usage.

Control commands (pause, share, config set, jobs cancel) talk to the
running service or headless engine; the tray app uses the same channel,
so tray and service work together. Changing settings needs an elevated
(administrator) terminal; viewing status and cancelling jobs do not.

PowerShell note: this is a GUI program, so PowerShell returns the prompt
immediately and command output can interleave with it. Pipe through
Out-String to avoid that, e.g.  OpenPrintCast.exe status | Out-String
Redirection and pipes (status --json > out.json) work normally.
`
