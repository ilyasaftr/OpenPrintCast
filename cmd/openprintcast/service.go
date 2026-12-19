package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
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
	// PrepareDataDir establishes the protected machine-wide data
	// directory before install/repair and before any config import:
	// it verifies the provenance of pre-existing files, locks the
	// directory down, and quarantines files that cannot be trusted
	// as service data (see dataDirPrep). Administrator rights are
	// required, as for install itself.
	PrepareDataDir() (dataDirPrep, error)
	Start() error
	Stop() error
	Status() (serviceState, error)
	// Run hosts the service in this process (the `service run` path the
	// SCM invokes); it blocks until the SCM stops the service.
	Run() error
}

// dataDirPrep is the outcome of preparing the machine-wide data
// directory for install/repair.
type dataDirPrep struct {
	// ConfigPresent reports a trusted service config already exists,
	// so no legacy import is owed. When false, the caller marks the
	// one-shot legacy import pending for the tray (the original
	// user's process) instead of importing from this possibly
	// differently-elevated profile.
	ConfigPresent bool
	// Quarantined names pre-existing files moved aside because their
	// provenance could not be trusted (see quarantinePlan).
	Quarantined []string
}

// pathProvenance is what install can prove about a pre-existing path
// in the machine-wide data directory before trusting its contents.
// %ProgramData% lets any local user pre-create the directory and a
// config inside it; existence alone proves nothing.
type pathProvenance struct {
	Exists bool
	// Symlink is a link or junction: its target is outside the
	// lockdown, so it is never trusted as service data.
	Symlink bool
	// OwnerTrusted: owned by SYSTEM, Administrators or a service
	// account — principals a standard user cannot impersonate as
	// file owner.
	OwnerTrusted bool
	// UntrustedWrite: the DACL grants write-ish access to a principal
	// other than SYSTEM, Administrators, a service account or
	// CREATOR OWNER (which resolves to the already-checked owner).
	UntrustedWrite bool
}

// trusted reports whether the path's contents may be treated as
// legitimate service data: it exists, is not a link, is owned by a
// trusted principal, and no untrusted principal could rewrite it.
// A legitimate leftover from a previous install (including after
// uninstall, which keeps the data) satisfies this: the lockdown set
// owner Administrators and a protected DACL, and files the service
// rewrote are owned by its virtual account. A standard user's
// pre-created directory or config does not: they own it, and they
// cannot set the owner to Administrators.
func (p pathProvenance) trusted() bool {
	return p.Exists && !p.Symlink && p.OwnerTrusted && !p.UntrustedWrite
}

// quarantinePlan decides which pre-existing data files must be moved
// aside before the service trusts the directory. If the directory
// itself is untrusted, every file in it is suspect — whoever could
// write the directory could replace even an admin-owned file — so
// all existing files are quarantined. In a trusted directory, only
// individually untrusted files are. Absent files need nothing.
func quarantinePlan(dir pathProvenance, files map[string]pathProvenance) []string {
	var names []string
	for name, prov := range files {
		if !prov.Exists {
			continue
		}
		if (dir.Exists && !dir.trusted()) || !prov.trusted() {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// quarantineFiles renames each named file in dir to
// "<name>.untrusted-<timestamp>" (with a counter on collision),
// preserving it for inspection or manual recovery instead of deleting
// what might be a legitimate-but-unprovable config. It runs after the
// directory lockdown, so the quarantined files inherit the protected
// DACL and the planter cannot read or restore them.
func quarantineFiles(dir string, names []string, now time.Time) ([]string, error) {
	stamp := now.Format("20060102-150405")
	var done []string
	for _, name := range names {
		src := filepath.Join(dir, name)
		dst := src + ".untrusted-" + stamp
		for i := 2; ; i++ {
			if _, err := os.Lstat(dst); os.IsNotExist(err) {
				break
			}
			dst = fmt.Sprintf("%s.untrusted-%s-%d", src, stamp, i)
		}
		if err := os.Rename(src, dst); err != nil {
			return done, fmt.Errorf("quarantine untrusted %s: %w", src, err)
		}
		done = append(done, name)
	}
	return done, nil
}

// trustedOwnerSID reports whether a SID string names a principal a
// standard user cannot make the owner of a file they plant: SYSTEM
// (S-1-5-18), built-in Administrators (S-1-5-32-544), or any NT
// SERVICE virtual account (S-1-5-80-*; the service's own files are
// owned by NT SERVICE\OpenPrintCast, and that SID stays recognisable
// after uninstall deletes the registration).
func trustedOwnerSID(sid string) bool {
	return sid == "S-1-5-18" || sid == "S-1-5-32-544" ||
		strings.HasPrefix(sid, "S-1-5-80-")
}

// writeAccessMask is the file-access bits that let a principal change
// a file's contents, delete it, or rewrite its ACL: FILE_WRITE_DATA,
// FILE_APPEND_DATA, FILE_DELETE_CHILD, FILE_WRITE_EA,
// FILE_WRITE_ATTRIBUTES, DELETE, WRITE_DAC, WRITE_OWNER,
// GENERIC_WRITE and GENERIC_ALL.
const writeAccessMask = 0x0002 | 0x0004 | 0x0040 | 0x0010 | 0x0100 |
	0x00010000 | 0x00040000 | 0x00080000 | 0x40000000 | 0x10000000

// aceGrantsUntrustedWrite reports whether one allow ACE grants write
// access to a principal outside the trusted set. CREATOR OWNER
// (S-1-3-0) is not untrusted here: it resolves to the object's
// owner, which trustedOwnerSID already judged, and ProgramData's
// inherited DACL carries it on every legitimate pre-lockdown folder.
func aceGrantsUntrustedWrite(sid string, mask uint32) bool {
	if mask&writeAccessMask == 0 {
		return false
	}
	return !trustedOwnerSID(sid) && sid != "S-1-3-0"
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
