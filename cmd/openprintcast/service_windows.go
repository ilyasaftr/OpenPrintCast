//go:build windows

package main

import (
	"context"
	"fmt"
	"github.com/ilyasaftr/OpenPrintCast/internal/engine"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// windowsServiceController is the production serviceController, backed by
// the Service Control Manager.
type windowsServiceController struct{}

func newServiceController() serviceController { return windowsServiceController{} }

// Install creates the service from spec. The caller imports the user
// config first; Install creates the data directory and grants the
// virtual service account modify access to it (the account exists once
// the service does, so the grant comes after creation).
func (windowsServiceController) Install(spec serviceSpec) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("connect to service manager (administrator rights required): %w", err)
	}
	defer m.Disconnect()

	if existing, err := m.OpenService(spec.Name); err == nil {
		existing.Close()
		return fmt.Errorf("service %s is already installed", spec.Name)
	}

	exe, args := splitBinaryPath(spec.BinaryPath)
	s, err := m.CreateService(spec.Name, exe, mgr.Config{
		StartType:        mgr.StartAutomatic,
		DelayedAutoStart: spec.DelayedAutoStart,
		ErrorControl:     mgr.ErrorNormal,
		Dependencies:     spec.Dependencies,
		ServiceStartName: spec.Account,
		DisplayName:      spec.DisplayName,
		Description:      spec.Description,
	}, args...)
	if err != nil {
		return fmt.Errorf("create service: %w", err)
	}
	defer s.Close()

	// Any failure after creation deletes the half-installed service,
	// so a retry is not blocked by "already installed".
	rollback := func(err error) error {
		_ = s.Delete()
		return err
	}
	actions := make([]mgr.RecoveryAction, 0, len(spec.RecoveryDelays))
	for _, delay := range spec.RecoveryDelays {
		d, err := time.ParseDuration(delay)
		if err != nil {
			return rollback(fmt.Errorf("recovery delay %q: %w", delay, err))
		}
		actions = append(actions, mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: d})
	}
	// Reset the failure count after a day of healthy running.
	if err := s.SetRecoveryActions(actions, 24*60*60); err != nil {
		return rollback(fmt.Errorf("set recovery actions: %w", err))
	}
	if err := grantServiceDataAccess(); err != nil {
		return rollback(err)
	}
	return nil
}

// grantServiceDataAccess creates %ProgramData%\OpenPrintCast and locks
// it down: owned by Administrators, no inherited entries, full access
// for SYSTEM and Administrators, modify for the virtual service
// account, read for other local users (the tray's Open Log). Without
// this, ProgramData's default ACL lets any local user pre-create the
// directory or the config file and keep write access to settings the
// service then trusts, including the Print to Folder destination.
func grantServiceDataAccess() error {
	dir := serviceDataDir()
	if err := os.MkdirAll(dir, configDirMode); err != nil {
		return fmt.Errorf("create service data dir: %w", err)
	}
	steps := [][]string{
		{dir, "/setowner", "Administrators", "/T", "/Q"},
		{dir, "/inheritance:r", "/grant:r",
			"SYSTEM:(OI)(CI)F", "Administrators:(OI)(CI)F",
			serviceAccount + ":(OI)(CI)M", "Users:(OI)(CI)R",
			"/T", "/Q"},
	}
	for _, args := range steps {
		out, err := exec.Command("icacls", args...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("lock down %s (icacls %s): %w: %s",
				dir, strings.Join(args[1:], " "), err, strings.TrimSpace(string(out)))
		}
	}
	return nil
}

// Uninstall stops the service if needed and deletes it. The machine-wide
// config and logs are kept, so reinstalling picks up where it left off.
func (windowsServiceController) Uninstall() error {
	m, s, err := openService()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	defer s.Close()
	if status, err := s.Query(); err == nil && status.State != svc.Stopped {
		if _, err := s.Control(svc.Stop); err == nil {
			waitForState(s, svc.Stopped, 30*time.Second)
		}
	}
	if err := s.Delete(); err != nil {
		return fmt.Errorf("delete service (administrator rights required): %w", err)
	}
	return nil
}

// Start starts the service and waits until it reports running.
func (windowsServiceController) Start() error {
	m, s, err := openService()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	defer s.Close()
	if err := s.Start(); err != nil {
		return fmt.Errorf("start service: %w", err)
	}
	if !waitForState(s, svc.Running, 30*time.Second) {
		return fmt.Errorf("service did not reach running state")
	}
	return nil
}

// Stop asks the service to stop and waits until it has.
func (windowsServiceController) Stop() error {
	m, s, err := openService()
	if err != nil {
		return err
	}
	defer m.Disconnect()
	defer s.Close()
	if _, err := s.Control(svc.Stop); err != nil {
		return fmt.Errorf("stop service: %w", err)
	}
	if !waitForState(s, svc.Stopped, 30*time.Second) {
		return fmt.Errorf("service did not stop in time")
	}
	return nil
}

// Status reports whether the service is installed and its SCM state.
func (windowsServiceController) Status() (serviceState, error) {
	m, err := mgr.Connect()
	if err != nil {
		return serviceState{}, fmt.Errorf("connect to service manager: %w", err)
	}
	defer m.Disconnect()
	s, err := m.OpenService(serviceName)
	if err != nil {
		return serviceState{Installed: false, State: "not-installed"}, nil
	}
	defer s.Close()
	status, err := s.Query()
	if err != nil {
		return serviceState{}, fmt.Errorf("query service: %w", err)
	}
	state := serviceState{
		Installed: true,
		Running:   status.State == svc.Running,
		State:     svcStateName(status.State),
		Account:   serviceAccount,
	}
	return state, nil
}

// Run hosts the service in this process; the SCM invokes it through the
// `service run` subcommand in the service binary path.
func (windowsServiceController) Run() error {
	return svc.Run(serviceName, &serviceHandler{})
}

// spoolerState reports the Print Spooler service state for `doctor`.
func spoolerState() (string, error) {
	m, err := mgr.Connect()
	if err != nil {
		return "", err
	}
	defer m.Disconnect()
	s, err := m.OpenService("Spooler")
	if err != nil {
		return "", err
	}
	defer s.Close()
	status, err := s.Query()
	if err != nil {
		return "", err
	}
	return svcStateName(status.State), nil
}

func openService() (*mgr.Mgr, *mgr.Service, error) {
	m, err := mgr.Connect()
	if err != nil {
		return nil, nil, fmt.Errorf("connect to service manager (administrator rights required): %w", err)
	}
	s, err := m.OpenService(serviceName)
	if err != nil {
		m.Disconnect()
		return nil, nil, fmt.Errorf("service %s is not installed", serviceName)
	}
	return m, s, nil
}

// waitForState polls until the service reaches want or the timeout ends.
func waitForState(s *mgr.Service, want svc.State, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		status, err := s.Query()
		if err == nil && status.State == want {
			return true
		}
		time.Sleep(250 * time.Millisecond)
	}
	return false
}

func svcStateName(state svc.State) string {
	switch state {
	case svc.Running:
		return "running"
	case svc.Stopped:
		return "stopped"
	case svc.StartPending:
		return "starting"
	case svc.StopPending:
		return "stopping"
	case svc.Paused:
		return "paused"
	default:
		return fmt.Sprintf("state-%d", uint32(state))
	}
}

// splitBinaryPath splits a quoted `"C:\path\OpenPrintCast.exe" service run`
// command line into the executable and its arguments, as mgr.CreateService
// wants them separately.
func splitBinaryPath(binaryPath string) (string, []string) {
	rest := strings.TrimSpace(binaryPath)
	if strings.HasPrefix(rest, `"`) {
		if end := strings.Index(rest[1:], `"`); end >= 0 {
			exe := rest[1 : 1+end]
			return exe, strings.Fields(rest[1+end+1:])
		}
	}
	fields := strings.Fields(rest)
	if len(fields) == 0 {
		return "", nil
	}
	return fields[0], fields[1:]
}

// serviceHandler is the svc.Handler the SCM drives. It runs the headless
// engine with machine-wide paths and local-only printer scope, and on
// stop/shutdown cancels the engine context so mDNS is withdrawn and the
// IPP server closes before reporting stopped.
type serviceHandler struct{}

func (h *serviceHandler) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	const accepts = svc.AcceptStop | svc.AcceptShutdown
	changes <- svc.Status{State: svc.StartPending}

	paths := serviceDataPaths()
	logs := startLoggingAt(paths.LogDir)
	defer logs.Close()
	componentLogger(componentApp).Info("openprintcast service starting",
		"version", version, "config", paths.Config, "log_path", logs.CurrentPath())

	exe, _ := serviceExePath()
	eng := engine.New(engine.Options{Paths: paths, LocalOnly: true, Mode: "service", Version: version, OnVerboseLogging: logs.SetVerbose, WorkerExe: exe})

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		eng.Run(ctx)
	}()

	changes <- svc.Status{State: svc.Running, Accepts: accepts}
	for {
		select {
		case request := <-requests:
			switch request.Cmd {
			case svc.Interrogate:
				changes <- request.CurrentStatus
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending}
				cancel()
				select {
				case <-done:
				case <-time.After(20 * time.Second):
					componentLogger(componentApp).Warn("engine did not stop in time; reporting stopped anyway")
				}
				componentLogger(componentApp).Info("openprintcast service stopped")
				return false, 0
			}
		case <-done:
			// The engine only returns when its context is cancelled, so
			// reaching here without a stop request means it died.
			componentLogger(componentApp).Error("headless engine exited unexpectedly")
			return false, 1
		}
	}
}

// serviceExePath is the executable the service should run: this one,
// resolved through symlinks as the startup entry does.
func serviceExePath() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return exe, nil
}
