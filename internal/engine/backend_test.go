package engine

import (
	"context"
	"errors"
	"testing"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/ipc"
	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

// capabilityBackend implements every optional backend interface with
// distinctive answers, like the production SystemBackend.
type capabilityBackend struct {
	descriptorBackend
	renderSettings *winspool.RenderSettings
	supplyReading  *bool
	spooled        *[]string
}

func newCapabilityBackend(descriptors []winspool.PrinterDescriptor) capabilityBackend {
	return capabilityBackend{
		descriptorBackend: descriptorBackend{descriptors: descriptors},
		renderSettings:    &winspool.RenderSettings{},
		supplyReading:     new(bool),
		spooled:           &[]string{},
	}
}

func (b capabilityBackend) SpoolJobContext(_ context.Context, printer string, _ []byte, _ string, _ core.PrintOptions) error {
	*b.spooled = append(*b.spooled, printer)
	return nil
}
func (b capabilityBackend) SpoolFolderJobContext(context.Context, []byte, string, core.PrintOptions, string, string) error {
	*b.spooled = append(*b.spooled, "folder")
	return nil
}
func (capabilityBackend) DefaultMedia(string) (int, int, bool) { return 21000, 29700, true }
func (capabilityBackend) DefaultMediaDetails(string) (core.MediaDetails, bool) {
	return core.MediaDetails{Width: 21000, Height: 29700}, true
}
func (capabilityBackend) SupportedMedia(string) []core.MediaSize {
	return []core.MediaSize{{Width: 21000, Height: 29700}}
}
func (capabilityBackend) MediaReady(string) bool             { return true }
func (capabilityBackend) OrientationSupported(string) bool   { return true }
func (capabilityBackend) DuplexSupported(string) bool        { return true }
func (capabilityBackend) ColorSupported(string) (bool, bool) { return true, true }
func (capabilityBackend) PrintQualities(string) ([]int, int, bool) {
	return []int{3, 4, 5}, 4, true
}
func (capabilityBackend) SupportedResolutions(string) []core.PrintResolution {
	return []core.PrintResolution{{X: 600, Y: 600}}
}
func (capabilityBackend) ResolutionForQuality(string, int) (core.PrintResolution, bool) {
	return core.PrintResolution{X: 600, Y: 600}, true
}
func (capabilityBackend) SupplyLevels(string) ([]core.Supply, string) {
	return []core.Supply{{Name: "Black ink", Color: "black", Kind: core.SupplyInk, Level: 72}}, "printer.local"
}
func (capabilityBackend) DeviceFacts(string) (string, string, []string, int, bool) {
	return "X2NZ461391", "RF11I5", []string{"none"}, 13956, true
}
func (capabilityBackend) IPPStatus(string) (int, []string, bool) {
	return 3, []string{"none"}, true
}
func (capabilityBackend) PagesPerMinute(string) (int, bool)      { return 20, true }
func (capabilityBackend) ColorPagesPerMinute(string) (int, bool) { return 12, true }
func (capabilityBackend) IdentifyPrinter(string) error           { return nil }
func (b capabilityBackend) SetRenderSettings(s winspool.RenderSettings) {
	*b.renderSettings = s
}
func (b capabilityBackend) SetReadSupplyLevels(on bool) { *b.supplyReading = on }

// assertOptionalInterfaces checks every optional query the IPP layer
// and details snapshot probe for, through one wrapper value.
func assertOptionalInterfaces(t *testing.T, wrapped any) {
	t.Helper()
	const printer = "Office Laser"
	if p, ok := wrapped.(interface{ OrientationSupported(string) bool }); !ok || !p.OrientationSupported(printer) {
		t.Errorf("orientation provider lost through wrapper: ok=%v", ok)
	}
	if p, ok := wrapped.(interface{ DuplexSupported(string) bool }); !ok || !p.DuplexSupported(printer) {
		t.Errorf("duplex provider lost through wrapper: ok=%v", ok)
	}
	if p, ok := wrapped.(interface{ ColorSupported(string) (bool, bool) }); !ok {
		t.Error("color provider lost through wrapper")
	} else if color, known := p.ColorSupported(printer); !color || !known {
		t.Errorf("color = %v known=%v, want true/true", color, known)
	}
	if p, ok := wrapped.(interface{ DefaultMedia(string) (int, int, bool) }); !ok {
		t.Error("media provider lost through wrapper")
	} else if w, h, known := p.DefaultMedia(printer); w != 21000 || h != 29700 || !known {
		t.Errorf("default media = %dx%d known=%v", w, h, known)
	}
	if p, ok := wrapped.(interface {
		DefaultMediaDetails(string) (core.MediaDetails, bool)
	}); !ok {
		t.Error("detailed media provider lost through wrapper")
	} else if details, known := p.DefaultMediaDetails(printer); !known || details.Width != 21000 {
		t.Errorf("media details = %+v known=%v", details, known)
	}
	if p, ok := wrapped.(interface{ SupportedMedia(string) []core.MediaSize }); !ok || len(p.SupportedMedia(printer)) != 1 {
		t.Errorf("supported media lost through wrapper: ok=%v", ok)
	}
	if p, ok := wrapped.(interface{ MediaReady(string) bool }); !ok || !p.MediaReady(printer) {
		t.Errorf("media-ready provider lost through wrapper: ok=%v", ok)
	}
	if p, ok := wrapped.(interface {
		PrintQualities(string) ([]int, int, bool)
	}); !ok {
		t.Error("quality provider lost through wrapper")
	} else if supported, def, known := p.PrintQualities(printer); !known || def != 4 || len(supported) != 3 {
		t.Errorf("qualities = %v def=%d known=%v", supported, def, known)
	}
	if p, ok := wrapped.(interface {
		SupportedResolutions(string) []core.PrintResolution
	}); !ok || len(p.SupportedResolutions(printer)) != 1 {
		t.Errorf("resolution provider lost through wrapper: ok=%v", ok)
	}
	if p, ok := wrapped.(interface {
		ResolutionForQuality(string, int) (core.PrintResolution, bool)
	}); !ok {
		t.Error("quality-resolution provider lost through wrapper")
	} else if res, known := p.ResolutionForQuality(printer, 4); !known || res.X != 600 {
		t.Errorf("resolution for quality = %+v known=%v", res, known)
	}
	if p, ok := wrapped.(interface {
		SupplyLevels(string) ([]core.Supply, string)
	}); !ok {
		t.Error("supply provider lost through wrapper")
	} else if supplies, host := p.SupplyLevels(printer); len(supplies) != 1 || supplies[0].Level != 72 || host != "printer.local" {
		t.Errorf("supplies = %+v host=%q", supplies, host)
	}
	if p, ok := wrapped.(interface {
		DeviceFacts(string) (string, string, []string, int, bool)
	}); !ok {
		t.Error("device-facts provider lost through wrapper")
	} else if serial, _, _, pages, known := p.DeviceFacts(printer); serial != "X2NZ461391" || pages != 13956 || !known {
		t.Errorf("facts serial=%q pages=%d known=%v", serial, pages, known)
	}
	if p, ok := wrapped.(interface {
		IPPStatus(string) (int, []string, bool)
	}); !ok {
		t.Error("status provider lost through wrapper")
	} else if state, reasons, known := p.IPPStatus(printer); state != 3 || len(reasons) != 1 || !known {
		t.Errorf("ipp status = %d %v known=%v", state, reasons, known)
	}
	if p, ok := wrapped.(interface{ PagesPerMinute(string) (int, bool) }); !ok {
		t.Error("speed provider lost through wrapper")
	} else if ppm, known := p.PagesPerMinute(printer); ppm != 20 || !known {
		t.Errorf("ppm = %d known=%v", ppm, known)
	}
	if p, ok := wrapped.(interface{ ColorPagesPerMinute(string) (int, bool) }); !ok {
		t.Error("color speed provider lost through wrapper")
	} else if ppm, known := p.ColorPagesPerMinute(printer); ppm != 12 || !known {
		t.Errorf("color ppm = %d known=%v", ppm, known)
	}
	if p, ok := wrapped.(interface{ IdentifyPrinter(string) error }); !ok || p.IdentifyPrinter(printer) != nil {
		t.Errorf("identify provider lost through wrapper: ok=%v", ok)
	}
}

func TestLocalOnlyBackendPreservesOptionalInterfaces(t *testing.T) {
	backend := newCapabilityBackend([]winspool.PrinterDescriptor{
		{Name: "Office Laser", DriverName: "LaserDrv", PortName: "USB001", IsDefault: true},
		{Name: `\\server\Shared`, DriverName: "LaserDrv", PortName: "TS001", IsRemote: true},
	})
	wrapped := NewLocalOnlyBackend(backend)
	assertOptionalInterfaces(t, wrapped)
	// Discovery still filters the per-user connection.
	if got := wrapped.ListPrinters(); len(got) != 1 || got[0].Name != "Office Laser" {
		t.Errorf("local-only list = %+v", got)
	}
	// Settings setters reach the wrapped backend.
	wrapped.SetRenderSettings(winspool.RenderSettings{MaxDPI: 300})
	if backend.renderSettings.MaxDPI != 300 {
		t.Errorf("render settings not forwarded: %+v", backend.renderSettings)
	}
	wrapped.SetReadSupplyLevels(true)
	if !*backend.supplyReading {
		t.Error("supply-reading setting not forwarded")
	}
	// Spooling forwards in-process when no worker isolation wraps it.
	if err := wrapped.SpoolJobContext(context.Background(), "Office Laser", []byte("x"), "application/pdf", core.PrintOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := wrapped.SpoolFolderJobContext(context.Background(), []byte("x"), "application/pdf", core.PrintOptions{}, "/tmp", "job"); err != nil {
		t.Fatal(err)
	}
	if len(*backend.spooled) != 2 {
		t.Errorf("spooled = %v", *backend.spooled)
	}
}

func TestWorkerSpoolerPreservesOptionalInterfaces(t *testing.T) {
	backend := newCapabilityBackend(nil)
	spooler := workerSpooler{backendForwarder: backendForwarder{backend: backend}}
	assertOptionalInterfaces(t, spooler)
	// The production stack wraps both: worker over local-only.
	stacked := workerSpooler{backendForwarder: backendForwarder{backend: NewLocalOnlyBackend(backend)}}
	assertOptionalInterfaces(t, stacked)
}

func TestForwardingBackendWithoutOptionalInterfacesAnswersUnknown(t *testing.T) {
	wrapped := NewLocalOnlyBackend(descriptorBackend{})
	if _, known := wrapped.ColorSupported("Office Laser"); known {
		t.Error("color must stay unknown without a provider")
	}
	if wrapped.OrientationSupported("Office Laser") || wrapped.DuplexSupported("Office Laser") {
		t.Error("orientation/duplex must answer false without a provider")
	}
	if err := wrapped.SpoolJob("Office Laser", []byte("x"), "application/pdf", core.PrintOptions{}); err != nil {
		t.Errorf("default-options spool fallback: %v", err)
	}
	if err := wrapped.SpoolJob("Office Laser", []byte("x"), "application/pdf", core.PrintOptions{Monochrome: true}); err == nil {
		t.Error("non-default options without an option backend must fail, not drop the options")
	}
	if err := wrapped.SpoolFolderJobContext(context.Background(), []byte("x"), "application/pdf", core.PrintOptions{}, "/tmp", "job"); err == nil {
		t.Error("folder job without a folder backend must fail")
	}
	if err := wrapped.IdentifyPrinter("Office Laser"); err == nil {
		t.Error("identify without a provider must fail")
	}
}

// TestLocalOnlyEngineKeepsCapabilities is the service-mode stack:
// LocalOnly discovery filtering plus worker spooling must not lose
// color/duplex seeding, supplies, facts, reasons, the IPP/2.0
// orientation verdict, or the settings setters.
func TestLocalOnlyEngineKeepsCapabilities(t *testing.T) {
	backend := newCapabilityBackend([]winspool.PrinterDescriptor{
		{Name: "Office Laser", DriverName: "LaserDrv", PortName: "USB001", IsDefault: true},
		{Name: `\\server\Shared`, DriverName: "LaserDrv", PortName: "TS001", IsRemote: true},
	})
	eng := New(Options{
		Paths: testDataPaths(t), Backend: backend, Host: "TESTPC",
		LocalOnly: true, Mode: "service", WorkerExe: "unused-in-this-test",
	})
	if len(eng.printers) != 1 {
		t.Fatalf("printers = %+v", eng.printers)
	}
	p := eng.printers[0]
	if p.ColorCapable == nil || !*p.ColorCapable {
		t.Errorf("color capability lost in service mode: %+v", p.ColorCapable)
	}
	if p.DuplexCapable == nil || !*p.DuplexCapable {
		t.Errorf("duplex capability lost in service mode: %+v", p.DuplexCapable)
	}
	status := eng.StatusSnapshot()
	if len(status.Details) != 1 {
		t.Fatalf("details = %+v", status.Details)
	}
	d := status.Details[0]
	if len(d.Supplies) != 1 || d.Supplies[0].Level != 72 {
		t.Errorf("supplies lost in service mode: %+v", d.Supplies)
	}
	if d.Facts.Serial != "X2NZ461391" || !d.Facts.PagesKnown {
		t.Errorf("device facts lost in service mode: %+v", d.Facts)
	}
	if len(d.Reasons) != 1 {
		t.Errorf("ipp reasons lost in service mode: %+v", d.Reasons)
	}
	if !d.CompatKnown {
		t.Error("IPP/2.0 verdict unknown in service mode; orientation provider lost")
	}
	// Startup settings reached the wrapped backend through LocalOnly.
	if backend.renderSettings.MaxDPI == 0 {
		t.Error("render settings never reached the backend at startup")
	}
	on := true
	if err := eng.ApplyConfigPatch(ipc.ConfigPatch{ReadSupplyLevels: &on}); err != nil {
		t.Fatal(err)
	}
	if !*backend.supplyReading {
		t.Error("supply-reading setting did not reach the backend")
	}
	dpi := 300
	if err := eng.ApplyConfigPatch(ipc.ConfigPatch{MaxRenderDPI: &dpi}); err != nil {
		t.Fatal(err)
	}
	if backend.renderSettings.MaxDPI != 300 {
		t.Errorf("render settings update lost: %+v", backend.renderSettings)
	}
}

var errFakeClear = errors.New("history file locked")

type fakeHistoryStore struct {
	clearErr error
	clears   int
}

func (s *fakeHistoryStore) Observe(core.JobEntry) {}
func (s *fakeHistoryStore) Clear() error {
	s.clears++
	return s.clearErr
}
func (s *fakeHistoryStore) Restore([]core.JobEntry) error { return nil }
