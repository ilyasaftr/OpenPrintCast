package engine

import (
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
