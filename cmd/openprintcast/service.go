package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Windows service identity. The service runs as its virtual service
// account (NT SERVICE\OpenPrintCast): least privilege, no password to
// manage, and never LocalSystem for a network-facing IPP parser.
const (
	serviceName        = "OpenPrintCast"
	serviceDisplayName = "OpenPrintCast (AirPrint bridge)"
	serviceDescription = "Shares this PC's printers as AirPrint / IPP Everywhere printers, " +
		"including before anyone signs in. Managed from the OpenPrintCast app."
	serviceAccount = `NT SERVICE\OpenPrintCast`
	// serviceRunArg is the internal subcommand the service binary path
	// carries; the SCM starts the exe with it and the exe hands control
	// to the service host instead of the tray.
	serviceRunArg = "run"
)

// errServiceUnsupported is returned by the service controller off Windows.
var errServiceUnsupported = errors.New("Windows service mode is only available on Windows")

// serviceSpec is the pure, testable description of the service to
// install; the Windows controller translates it to svc/mgr calls.
type serviceSpec struct {
	Name        string
	DisplayName string
	Description string
	// BinaryPath is the full command line the SCM runs.
	BinaryPath string
	// Account is the logon account; empty would mean LocalSystem, which
	// service mode deliberately never uses.
	Account string
	// Dependencies are services that must start first.
	Dependencies []string
	// DelayedAutoStart starts the service shortly after boot, once the
	// spooler and network are settled.
	DelayedAutoStart bool
	// RecoveryDelays are the restart delays after the 1st, 2nd and
	// subsequent failures.
	RecoveryDelays []string
}

// buildServiceSpec describes the service for the executable at exePath.
func buildServiceSpec(exePath string) serviceSpec {
	return serviceSpec{
		Name:             serviceName,
		DisplayName:      serviceDisplayName,
		Description:      serviceDescription,
		BinaryPath:       `"` + exePath + `" service ` + serviceRunArg,
		Account:          serviceAccount,
		Dependencies:     []string{"Spooler"},
		DelayedAutoStart: true,
		RecoveryDelays:   []string{"10s", "30s", "60s"},
	}
}

// serviceState is what `service status` and `doctor` report.
type serviceState struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	State     string `json:"state"` // running, stopped, starting, stopping, not-installed, unsupported
	Account   string `json:"account,omitempty"`
}

// serviceController manages the Windows service. The production
// implementation is platform-specific; tests use a fake.
type serviceController interface {
	Install(spec serviceSpec) error
	Uninstall() error
	Start() error
	Stop() error
	Status() (serviceState, error)
	// Run hosts the service in this process (the `service run` path the
	// SCM invokes); it blocks until the SCM stops the service.
	Run() error
}

// importUserConfigForService copies the legacy per-user config (and
// job history) into the machine-wide service location when no service
// copy exists yet, so installing the service keeps the user's printer
// choices and finished-job history. It reports whether the config was
// copied. Existing service files are never touched.
func importUserConfigForService() (bool, error) {
	imported, err := importConfigIfAbsent(userDataPaths().Config, serviceDataPaths().Config)
	if err != nil {
		return imported, err
	}
	if _, err := importConfigIfAbsent(userDataPaths().History, serviceDataPaths().History); err != nil {
		return imported, err
	}
	return imported, nil
}

// importConfigIfAbsent copies src to dst when dst does not exist and src
// does, creating dst's directory.
func importConfigIfAbsent(src, dst string) (bool, error) {
	if _, err := os.Stat(dst); err == nil {
		return false, nil
	}
	data, err := os.ReadFile(src)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("read user config: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), configDirMode); err != nil {
		return false, fmt.Errorf("create service data dir: %w", err)
	}
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return false, fmt.Errorf("write service config: %w", err)
	}
	return true, nil
}
