package engine

import (
	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/ipc"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

func testDataPaths(t *testing.T) Paths {
	t.Helper()
	dir := t.TempDir()
	return Paths{
		Config:  filepath.Join(dir, ConfigFileName),
		LogDir:  dir,
		History: filepath.Join(dir, "jobs.jsonl"),
	}
}

func TestNewEngineLocalOnlyExcludesRemote(t *testing.T) {
	backend := descriptorBackend{descriptors: []winspool.PrinterDescriptor{
		{Name: "Office Laser", DriverName: "LaserDrv", PortName: "USB001", IsDefault: true},
		{Name: `\\server\Shared`, DriverName: "LaserDrv", PortName: "TS001", IsRemote: true},
	}}
	eng := New(Options{
		Paths: testDataPaths(t), Backend: backend, Host: "TESTPC", LocalOnly: true,
	})
	if len(eng.printers) != 1 || eng.printers[0].WindowsName != "Office Laser" {
		t.Fatalf("local-only engine printers = %+v", eng.printers)
	}
	if got := eng.shared.EnabledPrinters(); len(got) != 1 {
		t.Errorf("shared printers = %d, want 1", len(got))
	}
	// The discovered entries are persisted to the engine's config path.
	if _, err := os.Stat(eng.paths.Config); err != nil {
		t.Errorf("engine config not persisted: %v", err)
	}
}

func TestNewEngineStandaloneKeepsRemote(t *testing.T) {
	backend := descriptorBackend{descriptors: []winspool.PrinterDescriptor{
		{Name: `\\server\Shared`, DriverName: "LaserDrv", PortName: "TS001", IsRemote: true},
	}}
	eng := New(Options{Paths: testDataPaths(t), Backend: backend, Host: "TESTPC"})
	if len(eng.printers) != 1 {
		t.Fatalf("standalone engine printers = %+v", eng.printers)
	}
}

func TestServiceDataPathsUseProgramData(t *testing.T) {
	t.Setenv("ProgramData", `C:\ProgramData`)
	paths := ServiceDataPaths()
	if !strings.HasPrefix(paths.Config, `C:\ProgramData`) ||
		!strings.HasSuffix(paths.Config, filepath.Join("OpenPrintCast", ConfigFileName)) {
		t.Errorf("service config path = %q", paths.Config)
	}
	if filepath.Dir(paths.History) != paths.LogDir {
		t.Errorf("history %q should sit in log dir %q", paths.History, paths.LogDir)
	}
}

type descriptorBackend struct {
	descriptors []winspool.PrinterDescriptor
}

func (b descriptorBackend) ListPrinters() []winspool.PrinterDescriptor { return b.descriptors }
func (b descriptorBackend) SpoolBuffer(string, []byte, string) error   { return nil }
func (b descriptorBackend) QueryStatus(string) winspool.PrinterStatus {
	return winspool.PrinterStatusUnknown
}

func TestImportLegacyOneShot(t *testing.T) {
	paths := testDataPaths(t)
	backend := descriptorBackend{descriptors: []winspool.PrinterDescriptor{
		{Name: "Office Laser", DriverName: "LaserDrv", PortName: "USB001", IsDefault: true},
	}}
	// No marker: import is refused.
	eng := New(Options{Paths: paths, Backend: backend, Host: "TESTPC", Mode: "service"})
	if eng.StatusSnapshot().ImportPending {
		t.Fatal("import pending without marker")
	}
	if err := eng.ImportLegacy(ipc.LegacyImport{Config: core.DefaultConfig()}); err == nil {
		t.Fatal("import accepted although not pending")
	}

	// Marker present at startup: pending, import applies once.
	if err := os.WriteFile(ImportPendingPath(paths), []byte("pending\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	eng = New(Options{Paths: paths, Backend: backend, Host: "TESTPC", Mode: "service"})
	if !eng.StatusSnapshot().ImportPending {
		t.Fatal("import not pending with marker")
	}
	legacy := core.DefaultConfig()
	legacy.FolderEnabled = true
	legacy.FolderPath = t.TempDir()
	legacy.Printers = []core.PrinterEntry{{WindowsName: "Office Laser", Enabled: false}}
	history := []core.JobEntry{{ID: "job-1", Status: core.JobCompleted, PrinterID: "office"}}
	if err := eng.ImportLegacy(ipc.LegacyImport{Config: legacy, History: history}); err != nil {
		t.Fatalf("ImportLegacy: %v", err)
	}
	snap := eng.StatusSnapshot()
	if snap.ImportPending {
		t.Error("import still pending after applying")
	}
	if _, err := os.Stat(ImportPendingPath(paths)); !os.IsNotExist(err) {
		t.Error("marker not removed after import")
	}
	if !snap.Config.FolderEnabled || snap.Config.FolderPath != legacy.FolderPath {
		t.Errorf("imported config not applied: %+v", snap.Config)
	}
	if len(snap.Jobs) != 1 || snap.Jobs[0].ID != "job-1" {
		t.Errorf("imported history = %+v", snap.Jobs)
	}
	foundFolder := false
	for _, p := range snap.Printers {
		if p.WindowsName == core.FolderPrinterName {
			foundFolder = true
		}
		if p.WindowsName == "Office Laser" && p.Enabled {
			t.Error("legacy printer toggle (unshared) not applied")
		}
	}
	if !foundFolder {
		t.Error("Print to Folder missing after import")
	}
	// Replay is refused.
	if err := eng.ImportLegacy(ipc.LegacyImport{Config: core.DefaultConfig()}); err == nil {
		t.Fatal("import replay accepted")
	}
}

func TestAdminChangeClearsImportPending(t *testing.T) {
	paths := testDataPaths(t)
	if err := os.WriteFile(ImportPendingPath(paths), []byte("pending\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	eng := New(Options{Paths: paths, Backend: descriptorBackend{}, Host: "TESTPC", Mode: "service"})
	dpi := 600
	if err := eng.ApplyConfigPatch(ipc.ConfigPatch{MaxRenderDPI: &dpi}); err != nil {
		t.Fatal(err)
	}
	if eng.StatusSnapshot().ImportPending {
		t.Error("admin config change must close the import window")
	}
	if err := eng.ImportLegacy(ipc.LegacyImport{Config: core.DefaultConfig()}); err == nil {
		t.Fatal("import accepted after admin change")
	}
}
