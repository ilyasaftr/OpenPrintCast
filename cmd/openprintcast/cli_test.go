package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

// descriptorBackend serves fixed printer descriptors to the CLI/engine.
type descriptorBackend struct {
	descriptors []winspool.PrinterDescriptor
}

func (b descriptorBackend) ListPrinters() []winspool.PrinterDescriptor { return b.descriptors }
func (b descriptorBackend) SpoolBuffer(string, []byte, string) error   { return nil }
func (b descriptorBackend) QueryStatus(string) winspool.PrinterStatus {
	return winspool.PrinterStatusUnknown
}

// fakeServiceController records service actions for CLI tests.
type fakeServiceController struct {
	state      serviceState
	installed  *serviceSpec
	actions    []string
	stopErr    error
	statusErr  error
	prepare    dataDirPrep
	prepareErr error
}

func (f *fakeServiceController) Install(spec serviceSpec) error {
	f.installed = &spec
	f.actions = append(f.actions, "install")
	f.state.Installed = true
	return nil
}
func (f *fakeServiceController) Repair(spec serviceSpec) error {
	f.installed = &spec
	f.actions = append(f.actions, "repair")
	f.state.Installed = true
	return nil
}
func (f *fakeServiceController) Uninstall() error {
	f.actions = append(f.actions, "uninstall")
	f.state = serviceState{State: "not-installed"}
	return nil
}
func (f *fakeServiceController) Start() error {
	f.actions = append(f.actions, "start")
	f.state.Running = true
	f.state.State = "running"
	return nil
}
func (f *fakeServiceController) Stop() error {
	f.actions = append(f.actions, "stop")
	if f.stopErr != nil {
		return f.stopErr
	}
	f.state.Running = false
	f.state.State = "stopped"
	return nil
}
func (f *fakeServiceController) Run() error { f.actions = append(f.actions, "run"); return nil }
func (f *fakeServiceController) Status() (serviceState, error) {
	return f.state, f.statusErr
}
func (f *fakeServiceController) PrepareDataDir() (dataDirPrep, error) {
	f.actions = append(f.actions, "prepare")
	return f.prepare, f.prepareErr
}

// testCLIEnv builds a cliEnv over temp paths and fakes.
func testCLIEnv(t *testing.T) (cliEnv, *bytes.Buffer, *bytes.Buffer, *fakeServiceController) {
	t.Helper()
	dir := t.TempDir()
	paths := dataPaths{
		Config:  filepath.Join(dir, configFileName),
		LogDir:  dir,
		History: filepath.Join(dir, "jobs.jsonl"),
	}
	out, errOut := &bytes.Buffer{}, &bytes.Buffer{}
	service := &fakeServiceController{state: serviceState{Installed: true, Running: true, State: "running", Account: serviceAccount}}
	env := cliEnv{
		out:    out,
		errOut: errOut,
		backend: func() winspool.Backend {
			return descriptorBackend{descriptors: []winspool.PrinterDescriptor{
				{Name: "Office Laser", DriverName: "LaserDrv", PortName: "USB001", IsDefault: true},
				{Name: `\\server\Shared`, DriverName: "LaserDrv", PortName: "TS001", IsRemote: true},
			}}
		},
		service: service,
		serve: func(ctx context.Context, p dataPaths, localOnly bool) error {
			<-ctx.Done()
			return nil
		},
		paths:    func(bool) dataPaths { return paths },
		host:     func() string { return "TESTPC" },
		exePath:  func() (string, error) { return `C:\Program Files\OpenPrintCast\OpenPrintCast.exe`, nil },
		spooler:  func() (string, error) { return "running", nil },
		portFree: func(int) bool { return true },
	}
	return env, out, errOut, service
}

func TestRunCLIDispatch(t *testing.T) {
	env, out, errOut, _ := testCLIEnv(t)

	if handled, _ := runCLI(nil, env); handled {
		t.Error("no args must fall through to the tray")
	}
	if handled, _ := runCLI([]string{"--mygo-opened-at-login"}, env); handled {
		t.Error("tray flags must fall through")
	}
	if handled, code := runCLI([]string{"bogus"}, env); !handled || code != exitBadUsage {
		t.Errorf("unknown command: handled=%v code=%d, want true/%d", handled, code, exitBadUsage)
	}
	if !strings.Contains(errOut.String(), "unknown command") {
		t.Errorf("unknown command should say so, got %q", errOut.String())
	}
	if handled, code := runCLI([]string{"pause"}, env); !handled || code != exitFailed {
		t.Errorf("pause without engine: handled=%v code=%d, want true/%d", handled, code, exitFailed)
	}
	if !strings.Contains(errOut.String(), "service not running") {
		t.Errorf("pause without engine should explain, got %q", errOut.String())
	}
	if handled, code := runCLI([]string{"--help"}, env); !handled || code != exitOK {
		t.Errorf("help: handled=%v code=%d", handled, code)
	}
	if !strings.Contains(out.String(), "Out-String") {
		t.Error("help must document the PowerShell Out-String quirk")
	}
}

func TestCLIStatusJSON(t *testing.T) {
	env, out, _, _ := testCLIEnv(t)
	if _, code := runCLI([]string{"status", "--json"}, env); code != exitOK {
		t.Fatalf("status code = %d", code)
	}
	var report statusReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil {
		t.Fatalf("status JSON: %v\n%s", err, out.String())
	}
	if report.Mode != "not-running" || report.Port != 631 || report.Host != "TESTPC" {
		t.Errorf("unexpected report: %+v", report)
	}
	// The per-user connection in the fixture is not a service printer.
	if report.PrintersTotal != 1 || report.PrintersShared != 1 {
		t.Errorf("printers total/shared = %d/%d, want 1/1", report.PrintersTotal, report.PrintersShared)
	}
	if !report.Service.Running {
		t.Error("service should report running")
	}
}

func TestCLIPrintersServiceModeExcludesRemote(t *testing.T) {
	env, out, _, _ := testCLIEnv(t)
	if _, code := runCLI([]string{"printers", "--json", "--service"}, env); code != exitOK {
		t.Fatalf("printers code = %d", code)
	}
	var reports []printerReport
	if err := json.Unmarshal(out.Bytes(), &reports); err != nil {
		t.Fatalf("printers JSON: %v", err)
	}
	if len(reports) != 1 || reports[0].WindowsName != "Office Laser" {
		t.Errorf("service mode must exclude per-user connections, got %+v", reports)
	}
}

func TestCLIJobsEmptyJSON(t *testing.T) {
	env, out, _, _ := testCLIEnv(t)
	if _, code := runCLI([]string{"jobs", "--json"}, env); code != exitOK {
		t.Fatalf("jobs code = %d", code)
	}
	var entries []core.JobEntry
	if err := json.Unmarshal(out.Bytes(), &entries); err != nil {
		t.Fatalf("jobs JSON: %v", err)
	}
	if len(entries) != 0 {
		t.Errorf("want no jobs, got %v", entries)
	}
	if _, code := runCLI([]string{"jobs", "cancel", "job-1"}, env); code != exitFailed {
		t.Errorf("jobs cancel stub code = %d, want %d", code, exitFailed)
	}
}

func TestCLIServiceInstall(t *testing.T) {
	env, out, _, service := testCLIEnv(t)
	if _, code := runCLI([]string{"service", "install"}, env); code != exitOK {
		t.Fatalf("install code = %d, out=%q", code, out.String())
	}
	if service.installed == nil {
		t.Fatal("service was not installed")
	}
	spec := *service.installed
	if spec.Account != serviceAccount || !spec.DelayedAutoStart {
		t.Errorf("spec account/delayed = %q/%v", spec.Account, spec.DelayedAutoStart)
	}
	if len(spec.Dependencies) != 1 || spec.Dependencies[0] != "Spooler" {
		t.Errorf("spec dependencies = %v", spec.Dependencies)
	}
	if !strings.Contains(spec.BinaryPath, "service run") {
		t.Errorf("binary path %q must carry the service run subcommand", spec.BinaryPath)
	}
	if strings.Join(service.actions, ",") != "prepare,install,start" {
		t.Errorf("actions = %v, want prepare,install,start", service.actions)
	}
	// No trusted service config existed, so the legacy import is
	// marked pending for the tray instead of importing this
	// (possibly differently-elevated) profile.
	if _, err := os.Stat(importPendingPath(env.paths(true))); err != nil {
		t.Errorf("import-pending marker missing: %v", err)
	}
	if !strings.Contains(out.String(), "imported when you open the app") {
		t.Errorf("install output should explain the pending import: %q", out.String())
	}
}

func TestCLILogsTail(t *testing.T) {
	env, out, _, _ := testCLIEnv(t)
	dir := env.paths(false).LogDir
	if err := os.WriteFile(filepath.Join(dir, "openprintcast-20261212.log"),
		[]byte("one\ntwo\nthree\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, code := runCLI([]string{"logs", "--tail", "2"}, env); code != exitOK {
		t.Fatalf("logs code = %d", code)
	}
	if out.String() != "two\nthree\n" {
		t.Errorf("logs tail = %q, want last two lines", out.String())
	}
}

func TestCLIDoctor(t *testing.T) {
	env, out, _, _ := testCLIEnv(t)
	if _, code := runCLI([]string{"doctor", "--json"}, env); code != exitOK {
		t.Fatalf("doctor code = %d, out=%s", code, out.String())
	}
	var checks []doctorCheck
	if err := json.Unmarshal(out.Bytes(), &checks); err != nil {
		t.Fatalf("doctor JSON: %v", err)
	}
	if len(checks) == 0 {
		t.Fatal("doctor reported no checks")
	}
	for _, c := range checks {
		if !c.OK {
			t.Errorf("check %s not ok: %s", c.Name, c.Detail)
		}
	}
}

func TestCLIPrintersIncludesPrintToFolderOffline(t *testing.T) {
	env, out, _, _ := testCLIEnv(t)
	dir := env.paths(true).LogDir
	cfg := `{"folder_enabled":true,"folder_path":` + strconv.Quote(filepath.Join(dir, "prints")) + `}`
	if err := os.WriteFile(env.paths(true).Config, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, code := runCLI([]string{"printers", "--json"}, env); code != exitOK {
		t.Fatalf("printers code = %d", code)
	}
	var reports []printerReport
	if err := json.Unmarshal(out.Bytes(), &reports); err != nil {
		t.Fatalf("printers JSON: %v", err)
	}
	found := false
	for _, r := range reports {
		if r.WindowsName == core.FolderPrinterName && r.Enabled {
			found = true
		}
	}
	if !found {
		t.Errorf("Print to Folder missing from printers output: %+v", reports)
	}
}

func TestCLIServeHeadlessUsesUserPathsWithoutServiceFlag(t *testing.T) {
	for _, tc := range []struct {
		args        []string
		serviceMode bool
	}{
		{[]string{"serve", "--headless"}, false},
		{[]string{"serve", "--headless", "--service"}, true},
	} {
		env, _, _, _ := testCLIEnv(t)
		var gotMode *bool
		env.paths = func(serviceMode bool) dataPaths {
			gotMode = &serviceMode
			return dataPaths{Config: "config.json", LogDir: ".", History: "jobs.jsonl"}
		}
		env.serve = func(ctx context.Context, p dataPaths, localOnly bool) error { return nil }
		if _, code := runCLI(tc.args, env); code != exitOK {
			t.Fatalf("%v: code = %d", tc.args, code)
		}
		if gotMode == nil || *gotMode != tc.serviceMode {
			t.Errorf("%v: paths serviceMode = %v, want %v", tc.args, gotMode, tc.serviceMode)
		}
	}
}
