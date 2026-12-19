package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"github.com/ilyasaftr/OpenPrintCast/internal/winfw"
)

const (
	myGoUpdateCommandFlag = "--openprintcast-install-update"
	myGoUpdateBetaFlag    = "--include-prereleases"
	myGoUpdateTimeout     = 20 * time.Minute
	exitNoMyGoUpdate      = 3
)

var errUpdateNoLongerAvailable = errors.New("the signed update is no longer available")
var errUpdateInstallNeedsWritablePath = errors.New("updates require a writable install directory or a protected Program Files installation")

func usesMyGoUpdater() bool { return mygoUpdaterBuild == "true" }

func isOpenPrintCastExecutable(exe string) bool {
	base := exe[strings.LastIndexAny(exe, `/\`)+1:]
	return strings.EqualFold(base, "OpenPrintCast.exe")
}

type signedUpdate interface {
	Install(context.Context, func(downloaded, total int64)) error
}

type signedUpdater interface {
	SetPrereleases(bool)
	Check(context.Context) (signedUpdate, error)
}

type myGoUpdaterAdapter struct{}

func (myGoUpdaterAdapter) SetPrereleases(include bool) {
	mygo.Updater.SetPrereleases(include)
}

func (myGoUpdaterAdapter) Check(ctx context.Context) (signedUpdate, error) {
	update, err := mygo.Updater.Check(ctx)
	if update == nil || err != nil {
		return nil, err
	}
	return update, err
}

var (
	myGoUpdaterExecutable = currentExecutableIsOpenPrintCast
	myGoUpdaterCanWrite   = func() bool { return mygo.Updater.Enabled() }
	myGoUpdaterCanElevate = canElevateMyGoUpdate
	runSignedUpdate       = func(ctx context.Context, includePrereleases bool) error {
		return installSignedMyGoUpdate(ctx, includePrereleases, myGoUpdaterAdapter{})
	}
	runElevatedMyGoUpdate = runElevatedMyGoUpdateProcess
	runMyGoUpdateCommand  = runMyGoUpdateCommandWithLogging
	// updateServiceController is the service controller the updater stops before
	// replacing files and restarts after; tests replace it.
	updateServiceController = func() serviceController { return newServiceController() }
)

func currentExecutableIsOpenPrintCast() bool {
	if !usesMyGoUpdater() {
		return false
	}
	exe, err := os.Executable()
	return err == nil && isOpenPrintCastExecutable(exe)
}

// canUseMyGoUpdater selects signed installation only for an executable that
// MyGo can update directly or that is protected by Program Files ACLs.
func canUseMyGoUpdater() bool {
	return myGoUpdaterExecutable() && (myGoUpdaterCanWrite() || myGoUpdaterCanElevate())
}

// installMyGoUpdate uses MyGo directly when the install directory is
// writable. Program Files installations run the same signed update in a
// UAC-approved copy of this executable.
func installMyGoUpdate(ctx context.Context, includePrereleases bool) error {
	if !myGoUpdaterExecutable() {
		return mygo.ErrUpdatesDisabled
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if myGoUpdaterCanWrite() {
		installed, err := serviceInstalled()
		if err != nil {
			// Unknown is not absent: updating without knowing
			// whether the service must stop first can replace
			// files under a running service and skip its restart.
			return err
		}
		if !installed {
			return runSignedUpdate(ctx, includePrereleases)
		}
	}
	// A service is installed: stopping and restarting it around the
	// file replacement needs administrator rights even when the install
	// directory itself is writable, so the update goes elevated.
	if !myGoUpdaterCanElevate() {
		return errUpdateInstallNeedsWritablePath
	}

	// The elevated helper owns its bounded context: quitting the UI must not
	// interrupt an update after the user has approved the UAC prompt.
	code, err := runElevatedMyGoUpdate(ctx, includePrereleases)
	if err != nil {
		return err
	}
	switch code {
	case exitOK:
		return nil
	case exitNoMyGoUpdate:
		return errUpdateNoLongerAvailable
	default:
		return fmt.Errorf("elevated MyGo updater exited with code %d", code)
	}
}

// canElevateMyGoUpdate limits UAC relaunches to a MyGo executable beneath the
// system Program Files directory. Other non-writable paths may not be
// protected from replacement by an unprivileged user.
func canElevateMyGoUpdate() bool {
	exe, err := os.Executable()
	return err == nil && isOpenPrintCastExecutable(exe) && winfw.IsInProgramFiles(exe)
}

// installLatestMyGoUpdate is the only path that downloads and installs an
// update. MyGo verifies its signature against the public key embedded at
// build time before replacing installed files.
func installLatestMyGoUpdate(ctx context.Context, includePrereleases bool) error {
	if !myGoUpdaterExecutable() {
		return mygo.ErrUpdatesDisabled
	}
	return runSignedUpdate(ctx, includePrereleases)
}

func installSignedMyGoUpdate(ctx context.Context, includePrereleases bool, updater signedUpdater) error {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, myGoUpdateTimeout)
	defer cancel()

	cleanMyGoUpdateLeftovers()
	updater.SetPrereleases(includePrereleases)
	update, err := updater.Check(ctx)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if update == nil {
		return errUpdateNoLongerAvailable
	}
	// The service runs this same executable, so it must be stopped
	// before MyGo replaces the files and restarted on the new binary
	// after. A stop failure aborts before anything is replaced.
	wasRunning, err := stopServiceForUpdate()
	if err != nil {
		return err
	}
	installErr := update.Install(ctx, nil)
	if restartErr := restartServiceAfterUpdate(wasRunning); restartErr != nil {
		if installErr != nil {
			return fmt.Errorf("update failed (%v) and the service could not be restarted: %w", installErr, restartErr)
		}
		return fmt.Errorf("update installed, but the service could not be restarted (use Repair Service in the app): %w", restartErr)
	}
	return installErr
}

// serviceInstalled reports whether the Windows service exists. A
// failed status query is an error, not absence: the caller must not
// take the plain writable path on a guess. Off Windows the controller
// reports not-installed without an error.
func serviceInstalled() (bool, error) {
	state, err := updateServiceController().Status()
	if err != nil {
		return false, fmt.Errorf("check whether the OpenPrintCast service is installed before updating: %w", err)
	}
	return state.Installed, nil
}

// stopServiceForUpdate stops the service when it is running and reports
// whether it was. No service, or a stopped one, is not an error.
func stopServiceForUpdate() (bool, error) {
	controller := updateServiceController()
	state, err := controller.Status()
	if err != nil {
		return false, fmt.Errorf("check the OpenPrintCast service state before updating: %w", err)
	}
	if !state.Installed || state.State == "stopped" {
		return false, nil
	}
	if err := controller.Stop(); err != nil {
		return false, fmt.Errorf("stop the OpenPrintCast service before updating: %w", err)
	}
	return true, nil
}

// restartServiceAfterUpdate starts the service again when it was
// running before the update. The registration is left alone: the
// binary path does not change across an in-place update, and
// reinstalling would reset a service the user had set to manual or
// disabled back to delayed auto-start, and could leave no service at
// all if the reinstall failed. A service that was stopped stays
// stopped and picks up the new binary when it next starts.
func restartServiceAfterUpdate(wasRunning bool) error {
	if !wasRunning {
		return nil
	}
	return updateServiceController().Start()
}

func runElevatedMyGoUpdateProcess(ctx context.Context, includePrereleases bool) (uint32, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, myGoUpdateTimeout)
	defer cancel()
	return winfw.RunElevatedWithTimeout(ctx, myGoUpdateCommand(includePrereleases), myGoUpdateTimeout)
}

func cleanMyGoUpdateLeftovers() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	paths, err := filepath.Glob(filepath.Join(filepath.Dir(exe), ".*.old-*"))
	if err != nil {
		return
	}
	for _, path := range paths {
		_ = os.RemoveAll(path)
	}
}

func safeInstallMyGoUpdate(ctx context.Context, includePrereleases bool) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("signed update installation panicked: %v", r)
		}
	}()
	return installMyGoUpdate(ctx, includePrereleases)
}

func runMyGoUpdateCommandWithLogging(includePrereleases bool) error {
	logs := startLogging()
	defer func() { _ = logs.Close() }()
	if err := installLatestMyGoUpdate(context.Background(), includePrereleases); err != nil {
		componentLogger(componentUpdate).Error("elevated signed update failed", "err", err)
		return err
	}
	return nil
}

func myGoUpdateCommand(includePrereleases bool) string {
	if includePrereleases {
		return myGoUpdateCommandFlag + " " + myGoUpdateBetaFlag
	}
	return myGoUpdateCommandFlag
}

// runMyGoUpdaterCommandLine handles the elevated helper before the
// single-instance lock or UI starts. Its only accepted input is the beta
// preference; update URLs and files always come from MyGo's signed manifest.
func runMyGoUpdaterCommandLine(args []string) (handled bool, code int) {
	if len(args) == 0 || args[0] != myGoUpdateCommandFlag {
		return false, exitOK
	}

	includePrereleases := false
	switch {
	case len(args) == 1:
	case len(args) == 2 && args[1] == myGoUpdateBetaFlag:
		includePrereleases = true
	default:
		return true, exitBadUsage
	}

	if err := runMyGoUpdateCommand(includePrereleases); err != nil {
		if errors.Is(err, errUpdateNoLongerAvailable) {
			return true, exitNoMyGoUpdate
		}
		return true, exitFailed
	}
	return true, exitOK
}
