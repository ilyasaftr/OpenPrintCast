package main

import (
	"context"
	"errors"
	"testing"
)

type fakeSignedUpdater struct {
	prereleases bool
	update      signedUpdate
	err         error
	checks      int
	ctxErr      error
}

func (f *fakeSignedUpdater) SetPrereleases(on bool) { f.prereleases = on }
func (f *fakeSignedUpdater) Check(ctx context.Context) (signedUpdate, error) {
	f.checks++
	f.ctxErr = ctx.Err()
	if f.err != nil {
		return nil, f.err
	}
	if f.ctxErr != nil {
		return nil, f.ctxErr
	}
	return f.update, nil
}

type fakeSignedUpdate struct {
	err       error
	installs  int
	onInstall func()
}

func (f *fakeSignedUpdate) Install(context.Context, func(int64, int64)) error {
	f.installs++
	if f.onInstall != nil {
		f.onInstall()
	}
	return f.err
}

func withFakeUpdateService(t *testing.T, fake *fakeServiceController) {
	t.Helper()
	old := updateServiceController
	updateServiceController = func() serviceController { return fake }
	t.Cleanup(func() { updateServiceController = old })
}

func TestInstallSignedMyGoUpdate(t *testing.T) {
	update := &fakeSignedUpdate{}
	updater := &fakeSignedUpdater{update: update}
	if err := installSignedMyGoUpdate(context.Background(), true, updater); err != nil {
		t.Fatal(err)
	}
	if !updater.prereleases || updater.checks != 1 || update.installs != 1 {
		t.Fatalf("beta=%v checks=%d installs=%d", updater.prereleases, updater.checks, update.installs)
	}

	updater = &fakeSignedUpdater{}
	if err := installSignedMyGoUpdate(context.Background(), false, updater); !errors.Is(err, errUpdateNoLongerAvailable) {
		t.Fatalf("no update error = %v", err)
	}
	if updater.checks != 1 {
		t.Fatalf("no-update checks = %d", updater.checks)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	updater = &fakeSignedUpdater{update: &fakeSignedUpdate{}}
	if err := installSignedMyGoUpdate(ctx, false, updater); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled check error = %v", err)
	}
	if updater.ctxErr != context.Canceled || updater.update.(*fakeSignedUpdate).installs != 0 {
		t.Fatalf("cancelled check context=%v update=%+v", updater.ctxErr, updater.update)
	}
}

func TestInstallMyGoUpdateUsesWritableOrElevatedPath(t *testing.T) {
	oldBuild, oldExecutable, oldCanWrite := mygoUpdaterBuild, myGoUpdaterExecutable, myGoUpdaterCanWrite
	oldCanElevate := myGoUpdaterCanElevate
	oldSigned, oldElevated := runSignedUpdate, runElevatedMyGoUpdate
	t.Cleanup(func() {
		mygoUpdaterBuild, myGoUpdaterExecutable, myGoUpdaterCanWrite = oldBuild, oldExecutable, oldCanWrite
		myGoUpdaterCanElevate = oldCanElevate
		runSignedUpdate, runElevatedMyGoUpdate = oldSigned, oldElevated
	})
	mygoUpdaterBuild = "true"
	myGoUpdaterExecutable = func() bool { return true }

	directCalls, elevatedCalls := 0, 0
	myGoUpdaterCanWrite = func() bool { return true }
	runSignedUpdate = func(_ context.Context, beta bool) error {
		directCalls++
		if !beta {
			t.Error("beta preference was not passed to MyGo")
		}
		return nil
	}
	runElevatedMyGoUpdate = func(context.Context, bool) (uint32, error) {
		elevatedCalls++
		return exitOK, nil
	}
	if err := installMyGoUpdate(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if directCalls != 1 || elevatedCalls != 0 {
		t.Fatalf("direct=%d elevated=%d", directCalls, elevatedCalls)
	}

	myGoUpdaterCanWrite = func() bool { return false }
	myGoUpdaterCanElevate = func() bool { return true }
	if err := installMyGoUpdate(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if directCalls != 1 || elevatedCalls != 1 {
		t.Fatalf("direct=%d elevated=%d", directCalls, elevatedCalls)
	}

	runElevatedMyGoUpdate = func(context.Context, bool) (uint32, error) {
		return exitNoMyGoUpdate, nil
	}
	if err := installMyGoUpdate(context.Background(), true); !errors.Is(err, errUpdateNoLongerAvailable) {
		t.Fatalf("elevated no-update error = %v", err)
	}
}

func TestRunMyGoUpdaterCommandLine(t *testing.T) {
	oldRun := runMyGoUpdateCommand
	t.Cleanup(func() { runMyGoUpdateCommand = oldRun })
	var gotBeta bool
	runMyGoUpdateCommand = func(beta bool) error {
		gotBeta = beta
		return nil
	}

	if handled, code := runMyGoUpdaterCommandLine(nil); handled || code != exitOK {
		t.Fatalf("empty args = %v, %d", handled, code)
	}
	if handled, code := runMyGoUpdaterCommandLine([]string{myGoUpdateCommandFlag, myGoUpdateBetaFlag}); !handled || code != exitOK || !gotBeta {
		t.Fatalf("beta helper = %v, %d, beta=%v", handled, code, gotBeta)
	}
	if handled, code := runMyGoUpdaterCommandLine([]string{myGoUpdateCommandFlag, "--unknown"}); !handled || code != exitBadUsage {
		t.Fatalf("invalid helper = %v, %d", handled, code)
	}
}

func TestIsOpenPrintCastExecutable(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{`C:\Program Files\OpenPrintCast\OpenPrintCast.exe`, true},
		{`C:\Users\Public\OpenPrintCast\OpenPrintCast.exe`, true},
		{`OpenPrintCast-amd64.exe`, false},
		{`C:\Program Files\OpenPrintCast\Other.exe`, false},
	}
	for _, test := range tests {
		if got := isOpenPrintCastExecutable(test.path); got != test.want {
			t.Errorf("isOpenPrintCastExecutable(%q) = %v, want %v", test.path, got, test.want)
		}
	}
}

func TestUpdateStopsAndRestartsRunningService(t *testing.T) {
	fake := &fakeServiceController{state: serviceState{Installed: true, Running: true, State: "running"}}
	withFakeUpdateService(t, fake)
	update := &fakeSignedUpdate{onInstall: func() { fake.actions = append(fake.actions, "replace-files") }}
	updater := &fakeSignedUpdater{update: update}
	if err := installSignedMyGoUpdate(context.Background(), false, updater); err != nil {
		t.Fatal(err)
	}
	want := []string{"stop", "replace-files", "start"}
	if len(fake.actions) != len(want) {
		t.Fatalf("calls = %v, want %v", fake.actions, want)
	}
	for i := range want {
		if fake.actions[i] != want[i] {
			t.Fatalf("calls = %v, want %v", fake.actions, want)
		}
	}
}

func TestUpdateAbortsWhenServiceWillNotStop(t *testing.T) {
	fake := &fakeServiceController{
		state:   serviceState{Installed: true, Running: true, State: "running"},
		stopErr: errors.New("access denied"),
	}
	withFakeUpdateService(t, fake)
	update := &fakeSignedUpdate{}
	updater := &fakeSignedUpdater{update: update}
	if err := installSignedMyGoUpdate(context.Background(), false, updater); err == nil {
		t.Fatal("update proceeded although the service would not stop")
	}
	if update.installs != 0 {
		t.Fatal("files were replaced although the service was still running")
	}
}

func TestUpdateRestartsServiceAfterFailedInstall(t *testing.T) {
	fake := &fakeServiceController{state: serviceState{Installed: true, Running: true, State: "running"}}
	withFakeUpdateService(t, fake)
	update := &fakeSignedUpdate{err: errors.New("download corrupt")}
	updater := &fakeSignedUpdater{update: update}
	if err := installSignedMyGoUpdate(context.Background(), false, updater); err == nil {
		t.Fatal("failed install reported success")
	}
	if !fake.state.Running {
		t.Fatalf("service left stopped after failed update: calls %v", fake.actions)
	}
}

func TestUpdateLeavesStoppedServiceStopped(t *testing.T) {
	fake := &fakeServiceController{state: serviceState{Installed: true, State: "stopped"}}
	withFakeUpdateService(t, fake)
	updater := &fakeSignedUpdater{update: &fakeSignedUpdate{}}
	if err := installSignedMyGoUpdate(context.Background(), false, updater); err != nil {
		t.Fatal(err)
	}
	if len(fake.actions) != 0 {
		t.Fatalf("stopped service registration was touched: calls %v", fake.actions)
	}
}

func TestUpdateAbortsWhenServiceStatusUnknown(t *testing.T) {
	fake := &fakeServiceController{statusErr: errors.New("scm unavailable")}
	withFakeUpdateService(t, fake)
	update := &fakeSignedUpdate{}
	updater := &fakeSignedUpdater{update: update}
	if err := installSignedMyGoUpdate(context.Background(), false, updater); err == nil {
		t.Fatal("update proceeded although service status was unknown")
	}
	if update.installs != 0 {
		t.Fatal("files were replaced although shutdown was unconfirmed")
	}
	if _, err := serviceInstalled(); err == nil {
		t.Fatal("serviceInstalled reported absence on a status error")
	}
}
