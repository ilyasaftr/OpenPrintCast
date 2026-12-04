package core

import "testing"

func TestPrintResolutionAndOptionsValidation(t *testing.T) {
	for _, resolution := range []PrintResolution{
		{},
		{X: 180, Y: 180},
		{X: 720, Y: 1440},
		{X: maxPrintDPI, Y: maxPrintDPI},
	} {
		if !resolution.Valid() {
			t.Errorf("%+v should be a valid resolution", resolution)
		}
	}
	for _, resolution := range []PrintResolution{
		{X: 180},
		{Y: 180},
		{X: -1, Y: 180},
		{X: 180, Y: maxPrintDPI + 1},
	} {
		if resolution.Valid() {
			t.Errorf("%+v should be invalid", resolution)
		}
	}
	if !(PrintOptions{}).IsDefault() || (PrintOptions{Resolution: PrintResolution{X: 720, Y: 720}}).IsDefault() {
		t.Fatal("a selected resolution must make print options non-default")
	}
	if !(PrintOptions{Resolution: PrintResolution{X: 720, Y: 720}}).Valid() ||
		(PrintOptions{Resolution: PrintResolution{X: 0, Y: 720}}).Valid() {
		t.Fatal("print options must validate their resolution")
	}
}
