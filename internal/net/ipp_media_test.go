package net

import (
	"slices"
	"testing"

	"github.com/OpenPrinting/goipp"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

func TestMediaCollectionUsesWindowsDefault(t *testing.T) {
	for _, tc := range []struct {
		width int
		want  goipp.Status
	}{{21000, goipp.StatusOk}, {21590, goipp.StatusErrorAttributesOrValues}} {
		req := goipp.NewRequest(ipp11, goipp.OpValidateJob, 1)
		req.Operation.Add(goipp.MakeAttr("ipp-attribute-fidelity", goipp.TagBoolean, goipp.Boolean(true)))
		req.Job.Add(goipp.MakeAttrCollection("media-col",
			goipp.MakeAttrCollection("media-size",
				goipp.MakeAttr("x-dimension", goipp.TagInteger, goipp.Integer(tc.width)),
				goipp.MakeAttr("y-dimension", goipp.TagInteger, goipp.Integer(29700)))))
		rsp := serveIPP(req, nil, testPrinter(), testShared(), "pc", 631)
		if goipp.Status(rsp.Code) != tc.want {
			t.Fatalf("width %d: got %s, want %s", tc.width, goipp.Status(rsp.Code), tc.want)
		}
	}
}

func TestPrinterReportsDriverMedia(t *testing.T) {
	shared := testShared()
	attrs := mediaAttrs(shared, testPrinter())
	for name, want := range map[string]string{
		"media-left-margin-supported": "300", "media-bottom-margin-supported": "400",
		"media-ready": "iso_a4_210x297mm", "printer-resolution-default": "600x600dpi",
	} {
		got := attrValues(t, attrs, name)
		if len(got) != 1 || got[0] != want {
			t.Fatalf("%s = %v, want %s", name, got, want)
		}
	}
	for _, name := range []string{"media-col-default", "media-col-database", "media-col-ready", "media-size-supported"} {
		if got := attrValues(t, attrs, name); len(got) != 1 {
			t.Fatalf("%s = %v", name, got)
		}
	}
	req := goipp.NewRequest(ipp11, goipp.OpValidateJob, 1)
	req.Operation.Add(goipp.MakeAttr("ipp-attribute-fidelity", goipp.TagBoolean, goipp.Boolean(true)))
	req.Job.Add(goipp.MakeAttrCollection("media-col",
		goipp.MakeAttrCollection("media-size",
			goipp.MakeAttr("x-dimension", goipp.TagInteger, goipp.Integer(21000)),
			goipp.MakeAttr("y-dimension", goipp.TagInteger, goipp.Integer(29700))),
		goipp.MakeAttr("media-left-margin", goipp.TagInteger, goipp.Integer(0))))
	rsp := serveIPP(req, nil, testPrinter(), shared, "pc", 631)
	if goipp.Status(rsp.Code) != goipp.StatusErrorAttributesOrValues {
		t.Fatalf("unsupported borderless request status = %s", goipp.Status(rsp.Code))
	}
}

func TestDriverQualityAndResolutionModesAreAdvertisedAndValidated(t *testing.T) {
	shared := testShared()
	spooler := &resolutionModeSpooler{mediaSpooler: &mediaSpooler{fakeSpooler: &fakeSpooler{}}}
	shared.SetSpooler(spooler)
	printer := testPrinter()
	attrs := printerAttrsResponse(goipp.NewRequest(ipp11, goipp.OpGetPrinterAttributes, 1),
		printer, shared, "pc", 631).Printer
	if got := attrValues(t, attrs, "printer-resolution-default"); len(got) != 1 || got[0] != "720x720dpi" {
		t.Fatalf("resolution default = %v", got)
	}
	if got := attrValues(t, attrs, "printer-resolution-supported"); !slices.Equal(got, []string{"720x720dpi", "180x180dpi"}) {
		t.Fatalf("resolution support = %v", got)
	}
	if got := attrValues(t, attrs, "print-quality-supported"); !slices.Equal(got, []string{"3", "4", "5"}) {
		t.Fatalf("quality support = %v", got)
	}

	for _, tc := range []struct {
		name    string
		quality int
		res     goipp.Resolution
		want    goipp.Status
	}{
		{"draft at 180 dpi", 3, goipp.Resolution{Xres: 180, Yres: 180, Units: goipp.UnitsDpi}, goipp.StatusOk},
		{"high at 720 dpi", 5, goipp.Resolution{Xres: 720, Yres: 720, Units: goipp.UnitsDpi}, goipp.StatusOk},
		{"draft at 720 dpi", 3, goipp.Resolution{Xres: 720, Yres: 720, Units: goipp.UnitsDpi}, goipp.StatusErrorAttributesOrValues},
		{"high at 180 dpi", 5, goipp.Resolution{Xres: 180, Yres: 180, Units: goipp.UnitsDpi}, goipp.StatusErrorAttributesOrValues},
		{"unsupported resolution", 0, goipp.Resolution{Xres: 360, Yres: 360, Units: goipp.UnitsDpi}, goipp.StatusErrorAttributesOrValues},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := goipp.NewRequest(ipp11, goipp.OpValidateJob, 1)
			req.Operation.Add(goipp.MakeAttr("ipp-attribute-fidelity", goipp.TagBoolean, goipp.Boolean(true)))
			if tc.quality != 0 {
				req.Job.Add(goipp.MakeAttr("print-quality", goipp.TagEnum, goipp.Integer(tc.quality)))
			}
			req.Job.Add(goipp.MakeAttr("printer-resolution", goipp.TagResolution, tc.res))
			rsp := serveIPP(req, nil, printer, shared, "pc", 631)
			if got := goipp.Status(rsp.Code); got != tc.want {
				t.Fatalf("validation status = %s, want %s", got, tc.want)
			}
		})
	}
}

func TestPrinterResolutionFlowsIntoSpoolOptions(t *testing.T) {
	for _, tc := range []struct {
		name    string
		quality int
		want    int
	}{
		{"resolution selects its mapped quality", 0, 0},
		{"matching explicit quality is retained", 3, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			shared := testShared()
			spooler := &resolutionModeSpooler{mediaSpooler: &mediaSpooler{fakeSpooler: &fakeSpooler{}}}
			shared.SetSpooler(spooler)
			req := goipp.NewRequest(ipp11, goipp.OpPrintJob, 1)
			req.Operation.Add(goipp.MakeAttr("ipp-attribute-fidelity", goipp.TagBoolean, goipp.Boolean(true)))
			if tc.quality != 0 {
				req.Job.Add(goipp.MakeAttr("print-quality", goipp.TagEnum, goipp.Integer(tc.quality)))
			}
			req.Job.Add(goipp.MakeAttr("printer-resolution", goipp.TagResolution,
				goipp.Resolution{Xres: 180, Yres: 180, Units: goipp.UnitsDpi}))
			rsp := serveIPP(req, []byte("%PDF-1.4"), testPrinter(), shared, "pc", 631)
			if goipp.Status(rsp.Code) != goipp.StatusOk {
				t.Fatalf("print status = %s", goipp.Status(rsp.Code))
			}
			waitIPPJob(t, shared, responseJobID(t, rsp))
			if got := spooler.lastOptions; got.Quality != tc.want || got.Resolution != (core.PrintResolution{X: 180, Y: 180}) {
				t.Fatalf("spooled options = %+v", got)
			}
		})
	}
}

func TestDriverSupportedMediaIsSelectedForJobs(t *testing.T) {
	shared := testShared()
	spool := &mediaSpooler{&fakeSpooler{}}
	shared.SetSpooler(spool)
	printer := testPrinter()
	attrs := mediaAttrs(shared, printer)
	if got := attrValues(t, attrs, "media-supported"); !slices.Contains(got, "na_letter_8.5x11in") {
		t.Fatalf("Letter not advertised: %v", got)
	}
	rsp := printerAttrsResponse(goipp.NewRequest(ipp11, goipp.OpGetPrinterAttributes, 1), printer, shared, "pc", 631)
	wire, err := rsp.EncodeBytes()
	if err != nil {
		t.Fatal(err)
	}
	var decoded goipp.Message
	if err := decoded.DecodeBytes(wire); err != nil {
		t.Fatal(err)
	}
	if got := attrValues(t, decoded.Printer, "media-col-database"); len(got) != 2 {
		t.Fatalf("media collections after IPP round-trip: %v", got)
	}
	for _, media := range []goipp.Attribute{
		goipp.MakeAttr("media", goipp.TagKeyword, goipp.String("na_letter_8.5x11in")),
		goipp.MakeAttrCollection("media-col",
			goipp.MakeAttrCollection("media-size",
				goipp.MakeAttr("x-dimension", goipp.TagInteger, goipp.Integer(21590)),
				goipp.MakeAttr("y-dimension", goipp.TagInteger, goipp.Integer(27940))),
			goipp.MakeAttr("media-left-margin", goipp.TagInteger, goipp.Integer(200))),
	} {
		req := goipp.NewRequest(ipp11, goipp.OpPrintJob, 1)
		req.Operation.Add(goipp.MakeAttr("ipp-attribute-fidelity", goipp.TagBoolean, goipp.Boolean(true)))
		req.Job.Add(media)
		response := serveIPP(req, []byte("%PDF-1.4"), printer, shared, "pc", 631)
		if status := goipp.Status(response.Code); status != goipp.StatusOk {
			t.Fatalf("%s rejected: %s", media.Name, status)
		}
		waitIPPJob(t, shared, responseJobID(t, response))
		spool.mu.Lock()
		paper := spool.lastOptions.PaperID
		spool.mu.Unlock()
		if paper != 1 {
			t.Fatalf("%s selected Windows paper ID %d, want 1", media.Name, paper)
		}
	}
	req := goipp.NewRequest(ipp11, goipp.OpValidateJob, 1)
	req.Operation.Add(goipp.MakeAttr("ipp-attribute-fidelity", goipp.TagBoolean, goipp.Boolean(true)))
	req.Job.Add(goipp.MakeAttr("media", goipp.TagKeyword, goipp.String("na_legal_8.5x14in")))
	if got := goipp.Status(serveIPP(req, nil, printer, shared, "pc", 631).Code); got != goipp.StatusErrorAttributesOrValues {
		t.Fatalf("unsupported paper accepted: %s", got)
	}
}

func TestSupportedMediaWithUnknownDefault(t *testing.T) {
	shared := testShared()
	spool := &unknownDefaultMediaSpooler{&mediaSpooler{&fakeSpooler{}}}
	shared.SetSpooler(spool)
	printer := testPrinter()
	attrs := mediaAttrs(shared, printer)
	if got := attrValues(t, attrs, "media-supported"); !slices.Equal(got, []string{"iso_a4_210x297mm", "na_letter_8.5x11in"}) {
		t.Fatalf("supported media = %v", got)
	}
	for _, name := range []string{"media-default", "media-ready", "media-col-ready", "printer-resolution-default"} {
		if got := attrValues(t, attrs, name); len(got) != 0 {
			t.Fatalf("%s must not be invented: %v", name, got)
		}
	}
	if got := attrValues(t, attrs, "media-col-database"); len(got) != 2 {
		t.Fatalf("media collections = %v", got)
	}
	foundUnknown := false
	for _, attr := range attrs {
		if attr.Name == "media-col-default" {
			if len(attr.Values) != 1 || attr.Values[0].T != goipp.TagUnknown {
				t.Fatalf("unknown default = %v", attr)
			}
			foundUnknown = true
		}
	}
	if !foundUnknown {
		t.Fatal("unknown media-col-default was not advertised")
	}
	req := goipp.NewRequest(ipp11, goipp.OpPrintJob, 1)
	req.Operation.Add(goipp.MakeAttr("ipp-attribute-fidelity", goipp.TagBoolean, goipp.Boolean(true)))
	req.Job.Add(goipp.MakeAttr("media", goipp.TagKeyword, goipp.String("iso_a4_210x297mm")))
	rsp := serveIPP(req, []byte("%PDF-1.4"), printer, shared, "pc", 631)
	if status := goipp.Status(rsp.Code); status != goipp.StatusOk {
		t.Fatalf("validated media rejected: %s", status)
	}
	waitIPPJob(t, shared, responseJobID(t, rsp))
	spool.mu.Lock()
	paper := spool.lastOptions.PaperID
	spool.mu.Unlock()
	if paper != 9 {
		t.Fatalf("selected Windows paper ID %d, want 9", paper)
	}
}

func TestMacOSLetterFallbackAgainstA4Driver(t *testing.T) {
	shared := testShared()
	get := goipp.NewRequest(ipp11, goipp.OpGetPrinterAttributes, 1)
	get.Operation.Add(goipp.MakeAttr("requested-attributes", goipp.TagKeyword,
		goipp.String("all"), goipp.String("media-col-database")))
	rsp := serveIPP(get, nil, testPrinter(), shared, "pc", 631)
	if len(attrValues(t, rsp.Printer, "media-col-database")) != 1 ||
		opAttrString(rsp.Printer, "media-default") != "iso_a4_210x297mm" {
		t.Fatalf("missing A4 media database: %v", rsp.Printer)
	}
	for _, tc := range []struct {
		media    string
		fidelity bool
		want     goipp.Status
	}{
		{"iso_a4_210x297mm", true, goipp.StatusOk},
		{"na_letter_8.5x11in", false, goipp.StatusOkIgnoredOrSubstituted},
		{"na_letter_8.5x11in", true, goipp.StatusErrorAttributesOrValues},
	} {
		req := goipp.NewRequest(ipp11, goipp.OpValidateJob, 2)
		req.Operation.Add(goipp.MakeAttr("ipp-attribute-fidelity", goipp.TagBoolean, goipp.Boolean(tc.fidelity)))
		req.Job.Add(goipp.MakeAttr("media", goipp.TagKeyword, goipp.String(tc.media)))
		rsp = serveIPP(req, nil, testPrinter(), shared, "pc", 631)
		if goipp.Status(rsp.Code) != tc.want {
			t.Errorf("media %s fidelity %t: got %s, want %s", tc.media, tc.fidelity, goipp.Status(rsp.Code), tc.want)
		}
	}
}

func TestDefaultMediaMatchesPrinter(t *testing.T) {
	attrs := mediaAttrs(testShared(), testPrinter())
	if got := attrValues(t, attrs, "media-default"); len(got) != 1 || got[0] != "iso_a4_210x297mm" {
		t.Fatalf("media-default = %v", got)
	}
	if len(attrValues(t, attrs, "media-supported")) != 1 {
		t.Fatal("only the Windows driver default should be advertised")
	}
}

// labelSpooler is a thermal printer whose loaded form is 100x150mm.
type labelSpooler struct{ *fakeSpooler }

func (*labelSpooler) DefaultMedia(string) (int, int, bool) { return 10000, 15000, true }

func (*labelSpooler) DefaultMediaDetails(string) (core.MediaDetails, bool) {
	return core.MediaDetails{Width: 10000, Height: 15000, DPIX: 203, DPIY: 203}, true
}

func (*labelSpooler) SupportedMedia(string) []core.MediaSize {
	return []core.MediaSize{
		{Width: 10000, Height: 15000, PaperID: 300},
		{Width: 21000, Height: 29700, PaperID: 9},
	}
}

func TestLabelMediaSelection(t *testing.T) {
	shared := testShared()
	shared.SetSpooler(&labelSpooler{&fakeSpooler{}})
	printer := testPrinter()

	// The default choice merges the same-size form's PaperID, so
	// selecting the default media pins the label form.
	_, choices := mediaChoices(shared, printer)
	if len(choices) == 0 || choices[0].paper != 300 {
		t.Fatalf("default label choice = %+v, want PaperID 300 merged", choices)
	}
	if got := attrValues(t, mediaAttrs(shared, printer), "media-default"); !slices.Contains(got, "om_label-100x150_100x150mm") {
		t.Fatalf("media-default = %v", got)
	}

	// 4x6in by name and by size both select the 100x150mm form.
	for _, media := range []goipp.Attribute{
		goipp.MakeAttr("media", goipp.TagKeyword, goipp.String("na_index-4x6_4x6in")),
		goipp.MakeAttr("media", goipp.TagKeyword, goipp.String("om_label-100x150_100x150mm")),
		goipp.MakeAttrCollection("media-col",
			goipp.MakeAttrCollection("media-size",
				goipp.MakeAttr("x-dimension", goipp.TagInteger, goipp.Integer(10160)),
				goipp.MakeAttr("y-dimension", goipp.TagInteger, goipp.Integer(15240)))),
	} {
		req := goipp.NewRequest(ipp11, goipp.OpPrintJob, 1)
		req.Job.Add(media)
		if paper := selectedPaper(req, shared, printer); paper != 300 {
			t.Fatalf("%s selected paper %d, want 300 (the 100x150 form)", media.Name, paper)
		}
	}

	// A6 is a different sheet, not a label alias: it must not select
	// the label form by tolerance.
	req := goipp.NewRequest(ipp11, goipp.OpPrintJob, 1)
	req.Job.Add(goipp.MakeAttr("media", goipp.TagKeyword, goipp.String("iso_a6_105x148mm")))
	if paper := selectedPaper(req, shared, printer); paper != 0 {
		t.Fatalf("A6 selected paper %d, want none", paper)
	}
	if _, ok := mediaChoiceForName(req.Job[0], shared, printer); ok {
		t.Fatal("A6 matched a form by tolerance")
	}
}
