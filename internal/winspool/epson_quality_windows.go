//go:build windows

package winspool

import (
	"encoding/binary"
	"runtime"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

const (
	epsonL3210DriverName  = "EPSON L3210 Series"
	epsonL3210ModeSize    = 220
	epsonL3210DriverExtra = 7972
	epsonL3210ModeVersion = 768
	epsonL3210ModeFields  = 0x07809b0f

	epsonL3210QualityOffset     = 0x0158
	epsonL3210QualityStepOffset = 0x0172
	epsonL3210DitherOffset      = 0x0176
	epsonL3210ResolutionOffset  = 0x0178
	epsonL3210ModeFlagOffset    = 0x0974
	epsonL3210ModeStateOffset   = 0x0d69
	epsonL3210ModeDataOffset    = 0x1f31
	epsonL3210ModeTailOffset    = 0x1f48
)

type epsonL3210Quality struct {
	ippQuality int
	dpi        int16
	selector   byte
	step       byte
	dither     byte
	flag       byte
	state      byte
	modeData   uint16
	tail       byte
}

var epsonL3210Qualities = [...]epsonL3210Quality{
	{ippQuality: 3, dpi: 180, selector: 1, step: 1, dither: 30},
	{ippQuality: 4, dpi: 720, selector: 2, step: 3, dither: 2, flag: 1, state: 1, modeData: 0x01d8, tail: 1},
	{ippQuality: 5, dpi: 720, selector: 3, step: 4, dither: 12, tail: 4},
}

// isEpsonL3210Driver checks the spooler driver name, not the queue name.
func isEpsonL3210Driver(handle uintptr) bool {
	info, ok := fetchPrinterInfo2(handle)
	if !ok || info.driver() == nil {
		return false
	}
	name := utf16PtrToString(unsafe.Pointer(info.driver()))
	runtime.KeepAlive(info)
	return strings.EqualFold(name, epsonL3210DriverName)
}

// epsonL3210QualityFromMode recognizes only the DEVMODE layout and quality
// signatures captured from the L3210's Epson driver settings dialog.
func epsonL3210QualityFromMode(buf []byte) (int, bool) {
	if len(buf) != epsonL3210ModeSize+epsonL3210DriverExtra {
		return 0, false
	}
	mode := devModeOf(buf)
	if mode.size != epsonL3210ModeSize || mode.driverExtra != epsonL3210DriverExtra ||
		mode.driverVersion != epsonL3210ModeVersion || mode.fields != epsonL3210ModeFields {
		return 0, false
	}
	for _, quality := range epsonL3210Qualities {
		if mode.printQuality == quality.dpi && mode.yResolution == quality.dpi &&
			buf[epsonL3210QualityOffset] == quality.selector &&
			buf[epsonL3210QualityStepOffset] == quality.step &&
			buf[epsonL3210DitherOffset] == quality.dither &&
			binary.LittleEndian.Uint16(buf[epsonL3210ResolutionOffset:]) == uint16(quality.dpi) &&
			binary.LittleEndian.Uint16(buf[epsonL3210ResolutionOffset+2:]) == uint16(quality.dpi) &&
			buf[epsonL3210ModeFlagOffset] == quality.flag &&
			buf[epsonL3210ModeStateOffset] == quality.state &&
			binary.LittleEndian.Uint16(buf[epsonL3210ModeDataOffset:]) == quality.modeData &&
			buf[epsonL3210ModeTailOffset] == quality.tail {
			return quality.ippQuality, true
		}
	}
	return 0, false
}

// applyEpsonL3210Quality changes only the quality fields confirmed by
// DocumentPropertiesW and a printer DC; the rest of the private DEVMODE is
// left intact. Unknown layouts fail closed.
func applyEpsonL3210Quality(buf []byte, requested int) bool {
	if _, ok := epsonL3210QualityFromMode(buf); !ok {
		return false
	}
	var selected *epsonL3210Quality
	for i := range epsonL3210Qualities {
		if epsonL3210Qualities[i].ippQuality == requested {
			selected = &epsonL3210Qualities[i]
			break
		}
	}
	if selected == nil {
		return false
	}
	mode := devModeOf(buf)
	mode.printQuality = selected.dpi
	mode.yResolution = selected.dpi
	buf[epsonL3210QualityOffset] = selected.selector
	buf[epsonL3210QualityStepOffset] = selected.step
	buf[epsonL3210DitherOffset] = selected.dither
	binary.LittleEndian.PutUint16(buf[epsonL3210ResolutionOffset:], uint16(selected.dpi))
	binary.LittleEndian.PutUint16(buf[epsonL3210ResolutionOffset+2:], uint16(selected.dpi))
	buf[epsonL3210ModeFlagOffset] = selected.flag
	buf[epsonL3210ModeStateOffset] = selected.state
	binary.LittleEndian.PutUint16(buf[epsonL3210ModeDataOffset:], selected.modeData)
	buf[epsonL3210ModeTailOffset] = selected.tail
	return true
}

func epsonL3210ResolutionForQuality(quality int) (core.PrintResolution, bool) {
	for _, mode := range epsonL3210Qualities {
		if mode.ippQuality == quality {
			return core.PrintResolution{X: int(mode.dpi), Y: int(mode.dpi)}, true
		}
	}
	return core.PrintResolution{}, false
}

func epsonL3210QualityForResolution(resolution core.PrintResolution) (int, bool) {
	switch resolution {
	case core.PrintResolution{X: 180, Y: 180}:
		return 3, true
	case core.PrintResolution{X: 720, Y: 720}:
		return 4, true
	default:
		return 0, false
	}
}

func epsonL3210QualityForRequest(buf []byte, options core.PrintOptions) (int, bool) {
	current, recognized := epsonL3210QualityFromMode(buf)
	if !recognized {
		if options.Quality == 0 && options.Resolution != (core.PrintResolution{}) {
			// A Vivid or newer driver mode may be unknown while its current
			// default resolution remains verifiable through a printer DC.
			return 0, true
		}
		return 0, false
	}
	if options.Resolution == (core.PrintResolution{}) {
		return options.Quality, true
	}
	if options.Quality != 0 {
		resolution, ok := epsonL3210ResolutionForQuality(options.Quality)
		if !ok || resolution != options.Resolution {
			return 0, false
		}
		return options.Quality, true
	}
	if currentResolution, ok := epsonL3210ResolutionForQuality(current); ok &&
		currentResolution == options.Resolution {
		return current, true
	}
	return epsonL3210QualityForResolution(options.Resolution)
}

func epsonL3210SupportedResolutions() []core.PrintResolution {
	return []core.PrintResolution{{X: 180, Y: 180}, {X: 720, Y: 720}}
}

func platformSupportedResolutions(printer string) []core.PrintResolution {
	handle, err := openPrinter(printer)
	if err != nil {
		return nil
	}
	defer closePrinter(handle)
	if !isEpsonL3210Driver(handle) {
		return nil
	}
	name, err := windows.UTF16PtrFromString(printer)
	if err != nil {
		return nil
	}
	buf, err := currentDevMode(printer, handle, name)
	if err != nil {
		return nil
	}
	if _, ok := epsonL3210QualityFromMode(buf); !ok {
		return nil
	}
	return epsonL3210SupportedResolutions()
}

func platformResolutionForQuality(printer string, quality int) (core.PrintResolution, bool) {
	handle, err := openPrinter(printer)
	if err != nil {
		return core.PrintResolution{}, false
	}
	defer closePrinter(handle)
	if !isEpsonL3210Driver(handle) {
		return core.PrintResolution{}, false
	}
	name, err := windows.UTF16PtrFromString(printer)
	if err != nil {
		return core.PrintResolution{}, false
	}
	buf, err := currentDevMode(printer, handle, name)
	if err != nil {
		return core.PrintResolution{}, false
	}
	if _, ok := epsonL3210QualityFromMode(buf); !ok {
		return core.PrintResolution{}, false
	}
	return epsonL3210ResolutionForQuality(quality)
}
