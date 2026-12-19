//go:build windows

package winspool

import (
	"encoding/binary"
	"testing"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// These tests exercise the DEVMODE option logic on an in-memory struct; they
// make no spooler calls.

func duplexDevMode() *printerDevMode {
	return &printerDevMode{fields: dmDuplex | dmCopies, duplex: dmdupHorizontal, copies: 3}
}

func TestApplyDevModeOptionsSetsRequestedSides(t *testing.T) {
	for _, tc := range []struct {
		sides core.Sides
		want  int16
	}{
		{core.OneSided, dmdupSimplex},
		{core.TwoSidedLongEdge, dmdupVertical},
		{core.TwoSidedShortEdge, dmdupHorizontal},
	} {
		mode := duplexDevMode()
		request, err := applyDevModeOptions("P", mode, core.PrintOptions{Sides: tc.sides})
		if err != nil || mode.duplex != tc.want || mode.copies != 1 {
			t.Fatalf("%s: duplex = %d, copies = %d, err = %v", tc.sides.Keyword(), mode.duplex, mode.copies, err)
		}
		if !request.honoredBy(mode) {
			t.Errorf("%s: a driver that kept the value must be honored", tc.sides.Keyword())
		}
	}
}

func TestHonoredByDetectsDriverChangingSides(t *testing.T) {
	mode := duplexDevMode()
	request, err := applyDevModeOptions("P", mode, core.PrintOptions{Sides: core.TwoSidedLongEdge})
	if err != nil {
		t.Fatal(err)
	}
	mode.duplex = dmdupSimplex // the driver fell back to one-sided
	if request.honoredBy(mode) {
		t.Fatal("a driver that reset duplex to simplex was reported as honoring two-sided")
	}
	mode.duplex, mode.fields = dmdupVertical, mode.fields&^dmDuplex
	if request.honoredBy(mode) {
		t.Fatal("a driver that dropped the duplex field was reported as honoring two-sided")
	}
}

func TestApplyDevModeOptionsRejectsTwoSidedWithoutDuplexField(t *testing.T) {
	mode := &printerDevMode{fields: dmCopies}
	if _, err := applyDevModeOptions("P", mode, core.PrintOptions{Sides: core.TwoSidedShortEdge}); err == nil {
		t.Fatal("two-sided was accepted for a driver without a duplex field")
	}
	request, err := applyDevModeOptions("P", &printerDevMode{fields: dmCopies}, core.PrintOptions{})
	if err != nil || request.duplex != 0 {
		t.Fatalf("one-sided on a driver without a duplex field: duplex = %d, err = %v", request.duplex, err)
	}
}

func TestEpsonL3210QualityPrivateDEVMODE(t *testing.T) {
	buf := makeEpsonL3210StandardMode()
	if got, ok := epsonL3210QualityFromMode(buf); !ok || got != 4 {
		t.Fatalf("standard mode = %d, %v", got, ok)
	}
	for _, tc := range []struct {
		quality int
		dpi     int16
	}{
		{quality: 3, dpi: 180},
		{quality: 4, dpi: 720},
		{quality: 5, dpi: 720},
	} {
		if !applyEpsonL3210Quality(buf, tc.quality) {
			t.Fatalf("quality %d was not applied", tc.quality)
		}
		mode := devModeOf(buf)
		if got, ok := epsonL3210QualityFromMode(buf); !ok || got != tc.quality {
			t.Errorf("quality %d read back as %d, %v", tc.quality, got, ok)
		}
		if mode.printQuality != tc.dpi || mode.yResolution != tc.dpi {
			t.Errorf("quality %d DEVMODE DPI = %d/%d, want %d", tc.quality, mode.printQuality, mode.yResolution, tc.dpi)
		}
	}
	if applyEpsonL3210Quality(buf, 6) {
		t.Fatal("unknown quality was applied")
	}
}

func TestEpsonL3210QualityRejectsUnknownPrivateLayout(t *testing.T) {
	buf := makeEpsonL3210StandardMode()
	buf[epsonL3210ModeTailOffset]++
	if _, ok := epsonL3210QualityFromMode(buf); ok || applyEpsonL3210Quality(buf, 3) {
		t.Fatal("an unknown private DEVMODE layout must fail closed")
	}
}

func TestEpsonL3210ResolutionMapsToQualityWithoutChangingDefault(t *testing.T) {
	buf := makeEpsonL3210StandardMode()
	resolution := core.PrintResolution{X: 720, Y: 720}
	if quality, ok := epsonL3210QualityForRequest(buf, core.PrintOptions{Resolution: resolution}); !ok || quality != 4 {
		t.Fatalf("standard default resolution maps to quality %d, %v", quality, ok)
	}
	if !applyEpsonL3210Quality(buf, 5) {
		t.Fatal("high quality was not applied")
	}
	if quality, ok := epsonL3210QualityForRequest(buf, core.PrintOptions{Resolution: resolution}); !ok || quality != 5 {
		t.Fatalf("high default resolution maps to quality %d, %v", quality, ok)
	}
	if quality, ok := epsonL3210QualityForRequest(buf, core.PrintOptions{
		Quality: 5, Resolution: core.PrintResolution{X: 180, Y: 180},
	}); ok || quality != 0 {
		t.Fatalf("conflicting high/180 request maps to quality %d, %v", quality, ok)
	}
	if quality, ok := epsonL3210QualityForRequest(buf, core.PrintOptions{
		Resolution: core.PrintResolution{X: 180, Y: 180},
	}); !ok || quality != 3 {
		t.Fatalf("180 DPI maps to quality %d, %v", quality, ok)
	}
}

func TestEpsonL3210UnknownVividModeAllowsOnlyResolutionFallback(t *testing.T) {
	buf := makeEpsonL3210StandardMode()
	mode := devModeOf(buf)
	mode.printQuality = 720
	mode.yResolution = 720
	buf[epsonL3210QualityOffset] = 12
	buf[epsonL3210QualityStepOffset] = 9
	buf[epsonL3210DitherOffset] = 4
	buf[epsonL3210ModeStateOffset] = 0
	binary.LittleEndian.PutUint16(buf[epsonL3210ModeDataOffset:], 0x0180)
	buf[epsonL3210ModeTailOffset] = 2
	if _, ok := epsonL3210QualityFromMode(buf); ok {
		t.Fatal("Standard-Vivid must not be mistaken for Standard")
	}
	if quality, ok := epsonL3210QualityForRequest(buf, core.PrintOptions{
		Resolution: core.PrintResolution{X: 720, Y: 720},
	}); !ok || quality != 0 {
		t.Fatalf("unknown-mode default resolution fallback = %d, %v", quality, ok)
	}
	if _, ok := epsonL3210QualityForRequest(buf, core.PrintOptions{Quality: 5}); ok {
		t.Fatal("unknown Vivid mode must not accept a guessed quality mapping")
	}
}

func makeEpsonL3210StandardMode() []byte {
	buf := make([]byte, epsonL3210ModeSize+epsonL3210DriverExtra)
	mode := devModeOf(buf)
	mode.size = epsonL3210ModeSize
	mode.driverExtra = epsonL3210DriverExtra
	mode.driverVersion = epsonL3210ModeVersion
	mode.fields = epsonL3210ModeFields
	mode.printQuality = 720
	mode.yResolution = 720
	buf[epsonL3210QualityOffset] = 2
	buf[epsonL3210QualityStepOffset] = 3
	buf[epsonL3210DitherOffset] = 2
	binary.LittleEndian.PutUint16(buf[epsonL3210ResolutionOffset:], 720)
	binary.LittleEndian.PutUint16(buf[epsonL3210ResolutionOffset+2:], 720)
	buf[epsonL3210ModeFlagOffset] = 1
	buf[epsonL3210ModeStateOffset] = 1
	binary.LittleEndian.PutUint16(buf[epsonL3210ModeDataOffset:], 0x01d8)
	buf[epsonL3210ModeTailOffset] = 1
	return buf
}

// A leftover driver scaling percentage must not shrink label jobs:
// applyDevModeOptions forces dmScale to 100 and the honored check
// verifies the driver kept it.
func TestApplyDevModeOptionsResetsScale(t *testing.T) {
	mode := &printerDevMode{fields: dmScale | dmCopies, scale: 94, copies: 1}
	request, err := applyDevModeOptions("Label", mode, core.PrintOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if mode.scale != 100 || !request.honoredBy(mode) {
		t.Fatalf("scale = %d, honored = %t, want 100 and honored", mode.scale, request.honoredBy(mode))
	}
	mode.scale = 94 // driver silently kept its scaling
	if request.honoredBy(mode) {
		t.Fatal("honoredBy accepted a driver that kept 94% scaling")
	}
}
