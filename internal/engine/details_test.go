package engine

import (
	"testing"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/ipc"
	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

// detailBackend answers the optional detail queries with fixed readings.
type detailBackend struct {
	descriptorBackend
}

func (detailBackend) QueryStatus(string) winspool.PrinterStatus {
	return winspool.PrinterStatusReady
}

func (detailBackend) IPPStatus(string) (int, []string, bool) {
	return 3, []string{"none"}, true
}

func (detailBackend) SupplyLevels(string) ([]core.Supply, string) {
	return []core.Supply{{Name: "Black ink", Color: "black", Kind: core.SupplyInk, Level: 72}}, ""
}

func (detailBackend) DeviceFacts(string) (string, string, []string, int, bool) {
	return "X2NZ461391", "RF11I5", nil, 13956, true
}

func TestStatusSnapshotCarriesDetailsListenAndPaths(t *testing.T) {
	paths := testDataPaths(t)
	eng := New(Options{
		Paths: paths, Host: "TESTPC", Mode: "service",
		Backend: detailBackend{descriptorBackend{descriptors: []winspool.PrinterDescriptor{
			{Name: "Office Laser", DriverName: "LaserDrv", PortName: "USB001", IsDefault: true},
		}}},
	})
	status := eng.StatusSnapshot()
	if status.ConfigPath != paths.Config || status.LogDir != paths.LogDir {
		t.Errorf("paths = %q, %q", status.ConfigPath, status.LogDir)
	}
	if status.Listen.Attempted {
		t.Errorf("listen attempted before Run: %+v", status.Listen)
	}
	if len(status.Details) != 1 {
		t.Fatalf("details = %+v", status.Details)
	}
	d := status.Details[0]
	if d.WindowsName != "Office Laser" || d.Status != "ready" || len(d.Reasons) != 1 {
		t.Errorf("condition = %+v", d)
	}
	if len(d.Supplies) != 1 || d.Supplies[0].Level != 72 {
		t.Errorf("supplies = %+v", d.Supplies)
	}
	if d.Facts.Serial != "X2NZ461391" || d.Facts.Firmware != "RF11I5" || !d.Facts.PagesKnown {
		t.Errorf("facts = %+v", d.Facts)
	}
}

func TestVerboseLoggingReachesHostLogger(t *testing.T) {
	var got []bool
	eng := New(Options{
		Paths: testDataPaths(t), Host: "TESTPC",
		Backend:          descriptorBackend{},
		OnVerboseLogging: func(on bool) { got = append(got, on) },
	})
	if len(got) != 1 || got[0] {
		t.Fatalf("startup verbosity calls = %v, want [false]", got)
	}
	on := true
	if err := eng.ApplyConfigPatch(ipc.ConfigPatch{VerboseLogging: &on}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || !got[1] {
		t.Fatalf("verbosity calls = %v, want [false true]", got)
	}
	if !eng.Config().VerboseLogging {
		t.Fatal("verbose setting not persisted in config")
	}
}
