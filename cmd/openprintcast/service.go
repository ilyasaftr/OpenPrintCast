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
	// Repair makes the installed service match spec and leaves it
	// stopped; the caller starts it. Unlike delete-and-recreate, it
	// updates an existing service in place, so an install-over-top
	// cannot fail on a service merely marked for deletion while some
	// other process still holds a handle to it.
	Repair(spec serviceSpec) error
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

// servicePresence is what the SCM database holds for our service name.
// A deleted service stays present-but-marked until every open handle
// to it closes (services.msc, Task Manager, a tray event stream), and
// creating a service with that name fails with
// ERROR_SERVICE_MARKED_FOR_DELETE (1072) in the meantime. That state
// is exactly what an install-over-top hits when repair used to delete
// and immediately recreate.
type servicePresence int

const (
	serviceAbsent servicePresence = iota
	servicePresent
	serviceMarkedForDelete
)

// repairStep is the next move repair makes for a presence.
type repairStep int

const (
	repairCreate repairStep = iota
	repairUpdateInPlace
	repairWaitForDeletion
)

// repairStepFor decides repair's move: create when absent, update in
// place when present (never delete a healthy registration), and wait
// for a marked-for-deletion service to actually disappear before
// creating, because creating sooner fails with 1072.
func repairStepFor(presence servicePresence) repairStep {
	switch presence {
	case servicePresent:
		return repairUpdateInPlace
	case serviceMarkedForDelete:
		return repairWaitForDeletion
	default:
		return repairCreate
	}
}

// dataAccessLevel is how much access a principal gets to the
// machine-wide data directory. The Windows controller maps these to
// file access masks; keeping the plan here makes it unit-testable.
type dataAccessLevel int

const (
	dataAccessRead dataAccessLevel = iota
	dataAccessModify
	dataAccessFull
)

// dataAccessGrant is one principal's access to the service data
// directory and, by inheritance, everything under it.
type dataAccessGrant struct {
	Account string
	Level   dataAccessLevel
}

// serviceDataGrants is the lockdown plan for
// %ProgramData%\OpenPrintCast: full for SYSTEM and Administrators,
// modify for the virtual service account (it writes config and logs),
// read for other local users (the tray's Open Log). No other
// principal, and no inherited entries, so a local user cannot
// pre-create or rewrite the config the service trusts. Order is
// stable so tests and error messages can rely on it.
func serviceDataGrants() []dataAccessGrant {
	return []dataAccessGrant{
		{Account: "SYSTEM", Level: dataAccessFull},
		{Account: "Administrators", Level: dataAccessFull},
		{Account: serviceAccount, Level: dataAccessModify},
		{Account: "Users", Level: dataAccessRead},
	}
}

// pollServiceGone calls probe until it reports the service absent,
// sleeping between attempts. It returns the last presence seen so the
// caller can say precisely what is still blocking creation.
func pollServiceGone(probe func() (servicePresence, error), attempts int, sleep func()) (servicePresence, error) {
	presence := serviceMarkedForDelete
	for i := 0; i < attempts; i++ {
		var err error
		presence, err = probe()
		if err != nil {
			return presence, err
		}
		if presence == serviceAbsent {
			return presence, nil
		}
		if i+1 < attempts {
			sleep()
		}
	}
	return presence, nil
}
