//go:build windows

package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"github.com/ilyasaftr/OpenPrintCast/internal/engine"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

// Least-privilege SCM access. mgr.Connect opens the SCM with
// SC_MANAGER_ALL_ACCESS and mgr.OpenService demands
// SERVICE_ALL_ACCESS; both fail with Access is denied for a
// non-elevated caller, which broke even `service status` and made a
// manual `service repair` report a misleading administrator error.
// Every operation below asks only for the rights it uses, the same
// pattern internal/ipc uses for its SCM PID query. Mutating
// operations still need elevation because the service DACL grants
// those rights to Administrators, but the failure then names the
// actual operation instead of the connection.
const (
	scmConnect       = windows.SC_MANAGER_CONNECT
	scmCreateService = windows.SC_MANAGER_CONNECT | windows.SC_MANAGER_CREATE_SERVICE

	svcQuery  = windows.SERVICE_QUERY_STATUS
	svcStart  = windows.SERVICE_QUERY_STATUS | windows.SERVICE_START
	svcStop   = windows.SERVICE_QUERY_STATUS | windows.SERVICE_STOP
	svcDelete = windows.SERVICE_QUERY_STATUS | windows.SERVICE_STOP | windows.DELETE
	// svcRepair also needs SERVICE_START: ChangeServiceConfig2 with
	// SERVICE_CONFIG_FAILURE_ACTIONS requires it on the handle when a
	// recovery action is SC_ACTION_RESTART (all of ours are), even
	// though the caller is an administrator and ChangeServiceConfig
	// just succeeded on the same handle. Without it, repair of an
	// existing service failed at "set recovery actions: Access is
	// denied" and setup aborted with the service left stopped.
	svcRepair = windows.SERVICE_QUERY_STATUS | windows.SERVICE_START |
		windows.SERVICE_STOP | windows.SERVICE_QUERY_CONFIG |
		windows.SERVICE_CHANGE_CONFIG
)

// connectSCM opens the SCM with exactly the given access.
func connectSCM(access uint32) (*mgr.Mgr, error) {
	h, err := windows.OpenSCManager(nil, nil, access)
	if err != nil {
		return nil, err
	}
	return &mgr.Mgr{Handle: h}, nil
}

// openServiceWith opens the named service with exactly the given
// access, unlike mgr.OpenService which demands SERVICE_ALL_ACCESS.
func openServiceWith(m *mgr.Mgr, name string, access uint32) (*mgr.Service, error) {
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, err
	}
	h, err := windows.OpenService(m.Handle, namePtr, access)
	if err != nil {
		return nil, err
	}
	return &mgr.Service{Name: name, Handle: h}, nil
}

// errnoOf extracts the Win32 error code from err, or 0.
func errnoOf(err error) syscall.Errno {
	var errno syscall.Errno
	if errors.As(err, &errno) {
		return errno
	}
	return 0
}

// presenceOf reports what the SCM holds for the service name,
// distinguishing a service merely marked for deletion (handles still
// open elsewhere) from a live registration.
func presenceOf(m *mgr.Mgr, name string) (servicePresence, error) {
	s, err := openServiceWith(m, name, svcQuery)
	if err != nil {
		switch errnoOf(err) {
		case windows.ERROR_SERVICE_DOES_NOT_EXIST:
			return serviceAbsent, nil
		case windows.ERROR_SERVICE_MARKED_FOR_DELETE:
			return serviceMarkedForDelete, nil
		default:
			return serviceAbsent, err
		}
	}
	defer s.Close()
	if _, err := s.Query(); err != nil {
		if errnoOf(err) == windows.ERROR_SERVICE_MARKED_FOR_DELETE {
			return serviceMarkedForDelete, nil
		}
		return serviceAbsent, err
	}
	return servicePresent, nil
}

// waitServiceGone polls until the service registration disappears,
// bounded. A service marked for deletion only disappears once every
// open handle closes, so the error says what to close.
func waitServiceGone(m *mgr.Mgr, name string, timeout time.Duration) error {
	attempts := int(timeout / (500 * time.Millisecond))
	if attempts < 1 {
		attempts = 1
	}
	presence, err := pollServiceGone(
		func() (servicePresence, error) { return presenceOf(m, name) },
		attempts,
		func() { time.Sleep(500 * time.Millisecond) },
	)
	if err != nil {
		return fmt.Errorf("check whether service %s is gone: %w", name, err)
	}
	if presence != serviceAbsent {
		return fmt.Errorf("service %s is still marked for deletion after %s; "+
			"close Services (services.msc) and Task Manager if they are open, then run setup again",
			name, timeout)
	}
	return nil
}

// setRecovery applies spec's recovery actions to an open service.
func setRecovery(s *mgr.Service, spec serviceSpec) error {
	actions := make([]mgr.RecoveryAction, 0, len(spec.RecoveryDelays))
	for _, delay := range spec.RecoveryDelays {
		d, err := time.ParseDuration(delay)
		if err != nil {
			return fmt.Errorf("recovery delay %q: %w", delay, err)
		}
		actions = append(actions, mgr.RecoveryAction{Type: mgr.ServiceRestart, Delay: d})
	}
	// Reset the failure count after a day of healthy running.
	if err := s.SetRecoveryActions(actions, 24*60*60); err != nil {
		return fmt.Errorf("set recovery actions: %w", err)
	}
	return nil
}

// stopAndWait stops an open service and waits for STOPPED, treating
// an already-stopped service as success and a timeout as an error
// instead of pressing on into delete/create races.
func stopAndWait(s *mgr.Service) error {
	status, err := s.Query()
	if err == nil && status.State == svc.Stopped {
		return nil
	}
	if _, err := s.Control(svc.Stop); err != nil &&
		errnoOf(err) != windows.ERROR_SERVICE_NOT_ACTIVE {
		return fmt.Errorf("stop service: %w", err)
	}
	if !waitForState(s, svc.Stopped, 30*time.Second) {
		return fmt.Errorf("service did not stop within 30 seconds")
	}
	return nil
}

// windowsServiceController is the production serviceController, backed by
// the Service Control Manager.
type windowsServiceController struct{}

func newServiceController() serviceController { return windowsServiceController{} }

// Install creates the service from spec. The caller imports the user
// config first; Install creates the data directory and grants the
// virtual service account modify access to it (the account exists once
// the service does, so the grant comes after creation). A previous
// registration still marked for deletion is waited out first, so a
// retry after a failed setup is not blocked by it.
func (windowsServiceController) Install(spec serviceSpec) error {
	m, err := connectSCM(scmCreateService)
	if err != nil {
		return fmt.Errorf("connect to service manager to create the service (administrator rights required): %w", err)
	}
	defer m.Disconnect()
	return installWithMgr(m, spec)
}

func installWithMgr(m *mgr.Mgr, spec serviceSpec) error {
	presence, err := presenceOf(m, spec.Name)
	if err != nil {
		return fmt.Errorf("check existing service: %w", err)
	}
	switch repairStepFor(presence) {
	case repairUpdateInPlace:
		return fmt.Errorf("service %s is already installed; use service repair to reinstall it", spec.Name)
	case repairWaitForDeletion:
		if err := waitServiceGone(m, spec.Name, 30*time.Second); err != nil {
			return err
		}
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
		if errnoOf(err) == windows.ERROR_SERVICE_MARKED_FOR_DELETE {
			// Lost a race with a deletion still draining: wait it
			// out and create once more instead of failing setup.
			if waitErr := waitServiceGone(m, spec.Name, 30*time.Second); waitErr != nil {
				return waitErr
			}
			return installWithMgr(m, spec)
		}
		return fmt.Errorf("create service: %w", err)
	}

	// Any failure after creation deletes the half-installed service,
	// so a retry is not blocked by "already installed". The handle is
	// closed before returning so the deletion can actually complete.
	rollback := func(err error) error {
		_ = s.Delete()
		_ = s.Close()
		return err
	}
	if err := setRecovery(s, spec); err != nil {
		return rollback(err)
	}
	if err := grantServiceDataAccess(); err != nil {
		return rollback(err)
	}
	return s.Close()
}

// Repair makes the installed service match spec and leaves it
// stopped for the caller to start. An existing registration is
// updated in place — stop, rewrite config, recovery actions, data
// access — never deleted and recreated, because deletion only marks
// the service while any handle is open (services.msc, Task Manager,
// the tray) and recreating then fails with
// ERROR_SERVICE_MARKED_FOR_DELETE. That delete-and-recreate race is
// what broke install-over-top. A missing service is created; one
// already marked for deletion is waited out, then created.
func (windowsServiceController) Repair(spec serviceSpec) error {
	m, err := connectSCM(scmCreateService)
	if err != nil {
		return fmt.Errorf("connect to service manager to repair the service (administrator rights required): %w", err)
	}
	defer m.Disconnect()

	presence, err := presenceOf(m, spec.Name)
	if err != nil {
		return fmt.Errorf("check existing service: %w", err)
	}
	switch repairStepFor(presence) {
	case repairCreate:
		return installWithMgr(m, spec)
	case repairWaitForDeletion:
		if err := waitServiceGone(m, spec.Name, 30*time.Second); err != nil {
			return err
		}
		return installWithMgr(m, spec)
	}

	s, err := openServiceWith(m, spec.Name, svcRepair)
	if err != nil {
		if errnoOf(err) == windows.ERROR_SERVICE_MARKED_FOR_DELETE {
			if waitErr := waitServiceGone(m, spec.Name, 30*time.Second); waitErr != nil {
				return waitErr
			}
			return installWithMgr(m, spec)
		}
		return fmt.Errorf("open service to repair it (administrator rights required): %w", err)
	}
	defer s.Close()

	if err := stopAndWait(s); err != nil {
		return err
	}
	// Preserve fields repair does not own (service type, load order
	// group, SID type); rewrite the ones spec defines. Password stays
	// empty, which ChangeServiceConfig treats as unchanged, and the
	// virtual account has none anyway.
	config, err := s.Config()
	if err != nil {
		return fmt.Errorf("read service config: %w", err)
	}
	config.StartType = mgr.StartAutomatic
	config.DelayedAutoStart = spec.DelayedAutoStart
	config.ErrorControl = mgr.ErrorNormal
	config.BinaryPathName = spec.BinaryPath
	config.Dependencies = spec.Dependencies
	config.ServiceStartName = spec.Account
	config.DisplayName = spec.DisplayName
	config.Description = spec.Description
	config.Password = ""
	if err := s.UpdateConfig(config); err != nil {
		return fmt.Errorf("update service config: %w", err)
	}
	if err := setRecovery(s, spec); err != nil {
		return err
	}
	return grantServiceDataAccess()
}

// PrepareDataDir establishes the protected data directory before
// install/repair trusts anything in it. Provenance is judged first,
// while the pre-existing ACLs still describe who could have planted
// the files; then the directory is locked down; then untrusted files
// are quarantined inside the locked directory. Legitimate files from
// a previous install (owner Administrators or the service account,
// no untrusted write access) are preserved untouched, so repair and
// reinstall keep the machine config. The service account grant is
// included only when the account already resolves — on first install
// it does not exist until the service is created, and Install/Repair
// re-apply the full lockdown afterwards.
func (windowsServiceController) PrepareDataDir() (dataDirPrep, error) {
	dir := serviceDataDir()
	paths := serviceDataPaths()
	if err := enablePrivileges("SeTakeOwnershipPrivilege", "SeRestorePrivilege"); err != nil {
		return dataDirPrep{}, fmt.Errorf("prepare %s: enable take-ownership privilege (administrator rights required): %w", dir, err)
	}
	dirProv, err := provenanceOf(dir)
	if err != nil {
		return dataDirPrep{}, err
	}
	if dirProv.Symlink {
		return dataDirPrep{}, fmt.Errorf("prepare %s: the data directory is a link or junction; remove it and run setup again", dir)
	}
	filePaths := map[string]string{
		filepath.Base(paths.Config):          paths.Config,
		filepath.Base(paths.Config) + ".bak": paths.Config + ".bak",
		filepath.Base(paths.History):         paths.History,
	}
	fileProv := make(map[string]pathProvenance, len(filePaths))
	for name, path := range filePaths {
		prov, err := provenanceOf(path)
		if err != nil {
			return dataDirPrep{}, err
		}
		fileProv[name] = prov
	}
	grants := serviceDataGrants()
	if _, err := sidForAccount(serviceAccount); err != nil {
		// First install: the virtual account does not exist yet.
		grants = grants[:0:0]
		for _, grant := range serviceDataGrants() {
			if grant.Account != serviceAccount {
				grants = append(grants, grant)
			}
		}
	}
	if err := lockDownServiceData(grants); err != nil {
		return dataDirPrep{}, err
	}
	quarantined, err := quarantineFiles(dir, quarantinePlan(dirProv, fileProv), time.Now())
	if err != nil {
		return dataDirPrep{}, err
	}
	return dataDirPrep{
		ConfigPresent: fileProv[filepath.Base(paths.Config)].trusted(),
		Quarantined:   quarantined,
	}, nil
}

// provenanceOf reads a path's owner and DACL without following links
// and reduces them to the pure pathProvenance verdict inputs. A path
// that does not exist is simply absent; a security descriptor that
// cannot be read is an error, never a guess in the trusting
// direction.
func provenanceOf(path string) (pathProvenance, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return pathProvenance{}, nil
	}
	if err != nil {
		return pathProvenance{}, fmt.Errorf("inspect %s: %w", path, err)
	}
	prov := pathProvenance{Exists: true, Symlink: info.Mode()&fs.ModeSymlink != 0}
	if prov.Symlink {
		return prov, nil
	}
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION|windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		return prov, fmt.Errorf("read security of %s (administrator rights required): %w", path, err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return prov, fmt.Errorf("read owner of %s: %w", path, err)
	}
	prov.OwnerTrusted = owner != nil && trustedOwnerSID(owner.String())
	dacl, _, err := sd.DACL()
	if err != nil {
		return prov, fmt.Errorf("read DACL of %s: %w", path, err)
	}
	if dacl == nil {
		// A null DACL grants everyone full access.
		prov.UntrustedWrite = true
		return prov, nil
	}
	for i := uint32(0); i < uint32(dacl.AceCount); i++ {
		var ace *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(dacl, i, &ace); err != nil {
			return prov, fmt.Errorf("read DACL of %s: %w", path, err)
		}
		if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE {
			continue
		}
		sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart))
		if aceGrantsUntrustedWrite(sid.String(), uint32(ace.Mask)) {
			prov.UntrustedWrite = true
			break
		}
	}
	return prov, nil
}

// grantServiceDataAccess creates %ProgramData%\OpenPrintCast and locks
// it down per serviceDataGrants: owned by Administrators, protected
// DACL with no inherited entries. Without this, ProgramData's default
// ACL lets any local user pre-create the directory or the config file
// and keep write access to settings the service then trusts,
// including the Print to Folder destination.
//
// This uses the security API, not icacls: on repair over an existing
// lockdown, config.json is owned by the virtual service account with
// a DACL that denies the elevated admin WRITE_OWNER, and
// `icacls /setowner /T` fails on it with Access is denied because
// icacls never enables SeTakeOwnershipPrivilege. Enabling that
// privilege (plus SeRestorePrivilege, which also grants WRITE_DAC)
// lets an administrator take ownership of each existing file first,
// then rewrite its DACL, so repair is idempotent over its own
// previous lockdown. The walk is preorder: the directory is fixed
// before its entries are read, and each subdirectory before its own,
// so a locked-down subtree cannot hide its contents from the walk.
func grantServiceDataAccess() error {
	return lockDownServiceData(serviceDataGrants())
}

// lockDownServiceData applies the given grants to the data directory
// and everything under it. PrepareDataDir uses it before the service
// account exists (grants without that account); Install/Repair then
// re-apply the full plan once the account can be resolved.
func lockDownServiceData(grants []dataAccessGrant) error {
	dir := serviceDataDir()
	if err := os.MkdirAll(dir, configDirMode); err != nil {
		return fmt.Errorf("create service data dir: %w", err)
	}
	if err := enablePrivileges("SeTakeOwnershipPrivilege", "SeRestorePrivilege"); err != nil {
		return fmt.Errorf("lock down %s: enable take-ownership privilege: %w", dir, err)
	}
	adminSID, err := windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	if err != nil {
		return fmt.Errorf("lock down %s: resolve Administrators SID: %w", dir, err)
	}
	dacl, err := serviceDataDACL(grants)
	if err != nil {
		return fmt.Errorf("lock down %s: build DACL: %w", dir, err)
	}
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return fmt.Errorf("lock down %s: read %s: %w", dir, path, err)
		}
		if entry.Type()&fs.ModeSymlink != 0 {
			// Never follow a link out of the data dir; a planted
			// symlink must not redirect the lockdown (or the
			// service's trust) at a file elsewhere.
			return nil
		}
		return lockDownPath(dir, path, adminSID, dacl)
	})
	if err != nil {
		return err
	}
	return nil
}

// lockDownPath sets one path's owner to Administrators, then replaces
// its DACL with the protected lockdown DACL. Owner first: taking
// ownership is what grants the right to rewrite a DACL that denies
// the caller, and the enabled privileges make the owner change itself
// succeed on service-owned files.
func lockDownPath(dir, path string, adminSID *windows.SID, dacl *windows.ACL) error {
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.OWNER_SECURITY_INFORMATION, adminSID, nil, nil, nil); err != nil {
		return fmt.Errorf("lock down %s: set owner of %s to Administrators: %w", dir, path, err)
	}
	if err := windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION,
		nil, nil, dacl, nil); err != nil {
		return fmt.Errorf("lock down %s: set DACL of %s: %w", dir, path, err)
	}
	return nil
}

// serviceDataDACL builds the lockdown DACL from serviceDataGrants,
// every grant inheritable by subdirectories and files so anything the
// service creates later lands inside the same policy.
func serviceDataDACL(grants []dataAccessGrant) (*windows.ACL, error) {
	var pinner runtime.Pinner
	defer pinner.Unpin()
	entries := make([]windows.EXPLICIT_ACCESS, 0, len(grants))
	for _, grant := range grants {
		sid, err := sidForAccount(grant.Account)
		if err != nil {
			return nil, fmt.Errorf("resolve %s: %w", grant.Account, err)
		}
		pinner.Pin(sid)
		entries = append(entries, windows.EXPLICIT_ACCESS{
			AccessPermissions: dataAccessMask(grant.Level),
			AccessMode:        windows.GRANT_ACCESS,
			Inheritance:       windows.SUB_CONTAINERS_AND_OBJECTS_INHERIT,
			Trustee: windows.TRUSTEE{
				TrusteeForm:  windows.TRUSTEE_IS_SID,
				TrusteeType:  windows.TRUSTEE_IS_GROUP,
				TrusteeValue: windows.TrusteeValueFromSID(sid),
			},
		})
	}
	return windows.ACLFromEntries(entries, nil)
}

// sidForAccount resolves a grant account to a SID, using well-known
// SIDs where one exists so a renamed built-in group cannot break or
// redirect the grant.
func sidForAccount(account string) (*windows.SID, error) {
	switch account {
	case "SYSTEM":
		return windows.CreateWellKnownSid(windows.WinLocalSystemSid)
	case "Administrators":
		return windows.CreateWellKnownSid(windows.WinBuiltinAdministratorsSid)
	case "Users":
		return windows.CreateWellKnownSid(windows.WinBuiltinUsersSid)
	default:
		sid, _, _, err := windows.LookupSID("", account)
		return sid, err
	}
}

// dataAccessMask maps a grant level to file access rights. Modify is
// icacls M: read, write, execute and delete, but not WRITE_DAC or
// WRITE_OWNER, so the service cannot loosen its own lockdown.
func dataAccessMask(level dataAccessLevel) windows.ACCESS_MASK {
	switch level {
	case dataAccessFull:
		return windows.GENERIC_ALL
	case dataAccessModify:
		return windows.FILE_GENERIC_READ | windows.FILE_GENERIC_WRITE |
			windows.FILE_GENERIC_EXECUTE | windows.DELETE
	default:
		return windows.FILE_GENERIC_READ
	}
}

// enablePrivileges turns on named privileges in this process token.
// Administrators hold SeTakeOwnershipPrivilege and
// SeRestorePrivilege but disabled; without enabling them, taking
// ownership of a service-owned file whose DACL denies WRITE_OWNER
// fails with Access is denied even elevated. A privilege the token
// does not hold at all (unelevated caller) is left disabled and the
// later security call fails naming its step, which is the honest
// error for that caller.
func enablePrivileges(names ...string) error {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(),
		windows.TOKEN_ADJUST_PRIVILEGES|windows.TOKEN_QUERY, &token); err != nil {
		return err
	}
	defer token.Close()
	for _, name := range names {
		namePtr, err := windows.UTF16PtrFromString(name)
		if err != nil {
			return err
		}
		var luid windows.LUID
		if err := windows.LookupPrivilegeValue(nil, namePtr, &luid); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		privileges := windows.Tokenprivileges{
			PrivilegeCount: 1,
			Privileges: [1]windows.LUIDAndAttributes{
				{Luid: luid, Attributes: windows.SE_PRIVILEGE_ENABLED},
			},
		}
		if err := windows.AdjustTokenPrivileges(token, false, &privileges, 0, nil, nil); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

// Uninstall stops the service if needed and deletes it, waiting
// until the registration actually disappears. The machine-wide
// config and logs are kept, so reinstalling picks up where it left off.
func (windowsServiceController) Uninstall() error {
	m, err := connectSCM(scmConnect)
	if err != nil {
		return fmt.Errorf("connect to service manager to uninstall the service (administrator rights required): %w", err)
	}
	defer m.Disconnect()
	s, err := openServiceWith(m, serviceName, svcDelete)
	if err != nil {
		if errnoOf(err) == windows.ERROR_SERVICE_DOES_NOT_EXIST {
			return nil
		}
		return fmt.Errorf("open service to uninstall it (administrator rights required): %w", err)
	}
	if err := stopAndWait(s); err != nil {
		_ = s.Close()
		return err
	}
	if err := s.Delete(); err != nil {
		_ = s.Close()
		return fmt.Errorf("delete service (administrator rights required): %w", err)
	}
	// Our own handle would keep the marked-for-deletion service
	// alive, so close it before waiting for the name to disappear.
	_ = s.Close()
	return waitServiceGone(m, serviceName, 15*time.Second)
}

// Start starts the service and waits until it reports running. An
// already-running service is success, so install-over-top and repair
// retries are idempotent.
func (windowsServiceController) Start() error {
	m, s, err := openService(svcStart)
	if err != nil {
		return err
	}
	defer m.Disconnect()
	defer s.Close()
	if status, err := s.Query(); err == nil && status.State == svc.Running {
		return nil
	}
	if err := s.Start(); err != nil &&
		errnoOf(err) != windows.ERROR_SERVICE_ALREADY_RUNNING {
		return fmt.Errorf("start service: %w", err)
	}
	if !waitForState(s, svc.Running, 30*time.Second) {
		return fmt.Errorf("service did not reach running state within 30 seconds")
	}
	return nil
}

// Stop asks the service to stop and waits until it has.
func (windowsServiceController) Stop() error {
	m, s, err := openService(svcStop)
	if err != nil {
		return err
	}
	defer m.Disconnect()
	defer s.Close()
	return stopAndWait(s)
}

// Status reports whether the service is installed and its SCM state.
// It asks only for connect + query-status, so it works unelevated.
func (windowsServiceController) Status() (serviceState, error) {
	m, err := connectSCM(scmConnect)
	if err != nil {
		return serviceState{}, fmt.Errorf("connect to service manager: %w", err)
	}
	defer m.Disconnect()
	s, err := openServiceWith(m, serviceName, svcQuery)
	if err != nil {
		if errnoOf(err) == windows.ERROR_SERVICE_DOES_NOT_EXIST {
			return serviceState{Installed: false, State: "not-installed"}, nil
		}
		return serviceState{}, fmt.Errorf("open service: %w", err)
	}
	defer s.Close()
	status, err := s.Query()
	if err != nil {
		return serviceState{}, fmt.Errorf("query service: %w", err)
	}
	return serviceState{
		Installed: true,
		Running:   status.State == svc.Running,
		State:     svcStateName(status.State),
		Account:   serviceAccount,
	}, nil
}

// spoolerState reports the Print Spooler service state for `doctor`.
func spoolerState() (string, error) {
	m, err := connectSCM(scmConnect)
	if err != nil {
		return "", err
	}
	defer m.Disconnect()
	s, err := openServiceWith(m, "Spooler", svcQuery)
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

func openService(access uint32) (*mgr.Mgr, *mgr.Service, error) {
	m, err := connectSCM(scmConnect)
	if err != nil {
		return nil, nil, fmt.Errorf("connect to service manager: %w", err)
	}
	s, err := openServiceWith(m, serviceName, access)
	if err != nil {
		m.Disconnect()
		if errnoOf(err) == windows.ERROR_SERVICE_DOES_NOT_EXIST {
			return nil, nil, fmt.Errorf("service %s is not installed", serviceName)
		}
		return nil, nil, fmt.Errorf("open service (administrator rights required for this operation): %w", err)
	}
	return m, s, nil
}

// Run hosts the service in this process; the SCM invokes it through the
// `service run` subcommand in the service binary path.
func (windowsServiceController) Run() error {
	return svc.Run(serviceName, &serviceHandler{})
}

// spoolerState reports the Print Spooler service state for `doctor`.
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
