package engine

import (
	"context"
	"errors"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

// backendForwarder is the embed both backend wrappers share —
// LocalOnlyBackend (service discovery filtering) and workerSpooler
// (render isolation) — so wrapping a backend never erases the
// optional interfaces the IPP layer and the details snapshot probe
// for: capability (color, duplex, orientation, media, resolution,
// quality, speed), supplies, device facts, IPP status reasons,
// identify, and the render/supply settings setters.
//
// Embedding only winspool.Backend would expose just its three
// methods and every optional assertion would fail, silently turning
// a duplex color printer one-sided and unknown. Each method here
// forwards to the wrapped backend when it implements the matching
// optional interface and otherwise answers the same "unknown" the
// callers already handle for a backend without that provider. The
// production SystemBackend implements all of them.
type backendForwarder struct {
	backend winspool.Backend
}

func (f backendForwarder) ListPrinters() []winspool.PrinterDescriptor {
	return f.backend.ListPrinters()
}

func (f backendForwarder) SpoolBuffer(printer string, data []byte, mime string) error {
	return f.backend.SpoolBuffer(printer, data, mime)
}

func (f backendForwarder) QueryStatus(printer string) winspool.PrinterStatus {
	return f.backend.QueryStatus(printer)
}

// SpoolJob forwards job options, falling back to SpoolBuffer for a
// default-options job on a backend without the option interface,
// mirroring the IPP layer's own fallback.
func (f backendForwarder) SpoolJob(printer string, data []byte, mime string, options core.PrintOptions) error {
	if spooler, ok := f.backend.(interface {
		SpoolJob(string, []byte, string, core.PrintOptions) error
	}); ok {
		return spooler.SpoolJob(printer, data, mime, options)
	}
	if options.IsDefault() {
		return f.backend.SpoolBuffer(printer, data, mime)
	}
	return errors.New("print backend does not support job options")
}

// SpoolJobContext forwards cancellation, falling back to SpoolJob on
// a backend without the cancellable interface.
func (f backendForwarder) SpoolJobContext(ctx context.Context, printer string, data []byte, mime string, options core.PrintOptions) error {
	if spooler, ok := f.backend.(interface {
		SpoolJobContext(context.Context, string, []byte, string, core.PrintOptions) error
	}); ok {
		return spooler.SpoolJobContext(ctx, printer, data, mime, options)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return f.SpoolJob(printer, data, mime, options)
}

// SpoolFolderJobContext forwards Print to Folder jobs.
func (f backendForwarder) SpoolFolderJobContext(ctx context.Context, data []byte, mime string, options core.PrintOptions, folder, jobName string) error {
	if spooler, ok := f.backend.(interface {
		SpoolFolderJobContext(context.Context, []byte, string, core.PrintOptions, string, string) error
	}); ok {
		return spooler.SpoolFolderJobContext(ctx, data, mime, options, folder, jobName)
	}
	return errors.New("print backend does not support Print to Folder")
}

func (f backendForwarder) DefaultMedia(printer string) (int, int, bool) {
	if provider, ok := f.backend.(interface {
		DefaultMedia(string) (int, int, bool)
	}); ok {
		return provider.DefaultMedia(printer)
	}
	return 0, 0, false
}

func (f backendForwarder) DefaultMediaDetails(printer string) (core.MediaDetails, bool) {
	if provider, ok := f.backend.(interface {
		DefaultMediaDetails(string) (core.MediaDetails, bool)
	}); ok {
		return provider.DefaultMediaDetails(printer)
	}
	return core.MediaDetails{}, false
}

func (f backendForwarder) SupportedMedia(printer string) []core.MediaSize {
	if provider, ok := f.backend.(interface {
		SupportedMedia(string) []core.MediaSize
	}); ok {
		return provider.SupportedMedia(printer)
	}
	return nil
}

func (f backendForwarder) MediaReady(printer string) bool {
	if provider, ok := f.backend.(interface{ MediaReady(string) bool }); ok {
		return provider.MediaReady(printer)
	}
	return f.backend.QueryStatus(printer).AcceptsJobs()
}

func (f backendForwarder) OrientationSupported(printer string) bool {
	if provider, ok := f.backend.(interface{ OrientationSupported(string) bool }); ok {
		return provider.OrientationSupported(printer)
	}
	return false
}

func (f backendForwarder) DuplexSupported(printer string) bool {
	if provider, ok := f.backend.(interface{ DuplexSupported(string) bool }); ok {
		return provider.DuplexSupported(printer)
	}
	return false
}

// ColorSupported reports (color, known); a backend that cannot say
// stays unknown, never guessed.
func (f backendForwarder) ColorSupported(printer string) (bool, bool) {
	if provider, ok := f.backend.(interface{ ColorSupported(string) (bool, bool) }); ok {
		return provider.ColorSupported(printer)
	}
	return false, false
}

func (f backendForwarder) PrintQualities(printer string) ([]int, int, bool) {
	if provider, ok := f.backend.(interface {
		PrintQualities(string) ([]int, int, bool)
	}); ok {
		return provider.PrintQualities(printer)
	}
	return nil, 0, false
}

func (f backendForwarder) SupportedResolutions(printer string) []core.PrintResolution {
	if provider, ok := f.backend.(interface {
		SupportedResolutions(string) []core.PrintResolution
	}); ok {
		return provider.SupportedResolutions(printer)
	}
	return nil
}

func (f backendForwarder) ResolutionForQuality(printer string, quality int) (core.PrintResolution, bool) {
	if provider, ok := f.backend.(interface {
		ResolutionForQuality(string, int) (core.PrintResolution, bool)
	}); ok {
		return provider.ResolutionForQuality(printer, quality)
	}
	return core.PrintResolution{}, false
}

func (f backendForwarder) SupplyLevels(printer string) ([]core.Supply, string) {
	if provider, ok := f.backend.(interface {
		SupplyLevels(string) ([]core.Supply, string)
	}); ok {
		return provider.SupplyLevels(printer)
	}
	return nil, ""
}

func (f backendForwarder) DeviceFacts(printer string) (serial, firmware string, stateReasons []string, totalPages int, pagesKnown bool) {
	if provider, ok := f.backend.(interface {
		DeviceFacts(string) (string, string, []string, int, bool)
	}); ok {
		return provider.DeviceFacts(printer)
	}
	return "", "", nil, 0, false
}

func (f backendForwarder) IPPStatus(printer string) (int, []string, bool) {
	if provider, ok := f.backend.(interface {
		IPPStatus(string) (int, []string, bool)
	}); ok {
		return provider.IPPStatus(printer)
	}
	return 0, nil, false
}

func (f backendForwarder) PagesPerMinute(printer string) (int, bool) {
	if provider, ok := f.backend.(interface{ PagesPerMinute(string) (int, bool) }); ok {
		return provider.PagesPerMinute(printer)
	}
	return 0, false
}

func (f backendForwarder) ColorPagesPerMinute(printer string) (int, bool) {
	if provider, ok := f.backend.(interface{ ColorPagesPerMinute(string) (int, bool) }); ok {
		return provider.ColorPagesPerMinute(printer)
	}
	return 0, false
}

func (f backendForwarder) IdentifyPrinter(printer string) error {
	if provider, ok := f.backend.(interface{ IdentifyPrinter(string) error }); ok {
		return provider.IdentifyPrinter(printer)
	}
	return errors.New("print backend does not support identifying the printer")
}

func (f backendForwarder) SetRenderSettings(settings winspool.RenderSettings) {
	if setter, ok := f.backend.(RenderSettingsSetter); ok {
		setter.SetRenderSettings(settings)
	}
}

func (f backendForwarder) SetReadSupplyLevels(on bool) {
	if setter, ok := f.backend.(SupplyReadingSetter); ok {
		setter.SetReadSupplyLevels(on)
	}
}
