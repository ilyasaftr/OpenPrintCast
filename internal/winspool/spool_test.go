package winspool

import (
	"errors"
	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"strings"
	"testing"
)

func TestPageDestinationUsesPhysicalSheet(t *testing.T) {
	x, y, width, height := pageDestination(2480, 3508, 2480, 3508, 300, 300, 24, 36)
	if x != -24 || y != -36 || width != 2480 || height != 3508 {
		t.Fatalf("destination = %d,%d %dx%d", x, y, width, height)
	}
	x, y, width, height = pageDestination(100, 100, 2400, 3600, 600, 600, 20, 30)
	if x != -20 || y != 570 || width != 2400 || height != 2400 {
		t.Fatalf("square destination = %d,%d %dx%d", x, y, width, height)
	}
}

func TestRasterMIMEDispatch(t *testing.T) {
	for _, mime := range []string{
		"application/pdf", "image/urf; charset=binary", "IMAGE/PNG",
		"image/pwg-raster", "image/jpeg",
	} {
		if !needsRasterPath(mime) {
			t.Fatalf("needsRasterPath(%q) = false, want true", mime)
		}
	}
	for _, mime := range []string{
		"application/octet-stream", "application/postscript", "", "text/plain",
	} {
		if needsRasterPath(mime) {
			t.Fatalf("needsRasterPath(%q) = true, want false", mime)
		}
	}
	if !NeedsRasterPath("application/pdf") || NeedsRasterPath("application/octet-stream") {
		t.Fatal("exported NeedsRasterPath disagrees")
	}
}

func TestSpoolDPIUsesCoreClamp(t *testing.T) {
	for in, want := range map[int]int{0: 72, 72: 72, 300: 300, 1200: 1200, 9999: 1200} {
		if got := ClampSpoolDPI(in); got != want {
			t.Fatalf("ClampSpoolDPI(%d) = %d, want %d", in, got, want)
		}
	}
}

func TestUnsupportedRasterReportsUnsupported(t *testing.T) {
	err := unsupportedRaster("image/foobar")
	var target *BackendError
	if !errors.As(err, &target) || target.Kind != KindUnsupported {
		t.Fatalf("unsupportedRaster err = %v", err)
	}
	if !strings.Contains(err.Error(), "image/foobar") {
		t.Fatalf("error should name the unsupported format: %v", err)
	}
}

// A full-bleed 100x150mm label at 203dpi drawn against the physical
// sheet prints 1:1; fitting it in the printable area (the old caller)
// shrank it by the margins.
func TestPageDestinationLabelScaleIsOne(t *testing.T) {
	// 100x150mm at 203dpi = 799x1197 device pixels; 2mm margins.
	x, y, width, height := pageDestination(799, 1197, 799, 1197, 203, 203, 16, 16)
	if x != -16 || y != -16 || width != 799 || height != 1197 {
		t.Fatalf("label destination = %d,%d %dx%d, want 1:1 at -16,-16", x, y, width, height)
	}
	// 4x6in at 300dpi likewise.
	x, y, width, height = pageDestination(1200, 1800, 1200, 1800, 300, 300, 24, 24)
	if x != -24 || y != -24 || width != 1200 || height != 1800 {
		t.Fatalf("4x6 destination = %d,%d %dx%d, want 1:1", x, y, width, height)
	}
}

func TestMatchPaperForSize(t *testing.T) {
	sizes := []core.MediaSize{
		{Width: 10000, Height: 15000, PaperID: 300},
		{Width: 21000, Height: 29700, PaperID: 9},
	}
	// PDF page box exactly 100x150mm, and landscape order.
	if id, ok := matchPaperForSize(sizes, 10000, 15000, 100); !ok || id != 300 {
		t.Fatalf("100x150 matched %d, %t", id, ok)
	}
	if id, ok := matchPaperForSize(sizes, 15000, 10000, 100); !ok || id != 300 {
		t.Fatalf("150x100 matched %d, %t", id, ok)
	}
	// A4 PDF still matches A4; A6 matches nothing here.
	if id, ok := matchPaperForSize(sizes, 21000, 29700, 100); !ok || id != 9 {
		t.Fatalf("A4 matched %d, %t", id, ok)
	}
	if _, ok := matchPaperForSize(sizes, 10500, 14800, 100); ok {
		t.Fatal("A6 matched a form within 1mm")
	}
}

// A label PDF (100x150mm page box) reports its size for form matching
// when the job named no media.
func TestPDFFirstPageSizeLabel(t *testing.T) {
	// 100x150mm in points: 283.46 x 425.20.
	data := pdfWithPages([]pageBox{{width: 283.46, height: 425.2}}, "")
	width, height, ok := pdfFirstPageSize(data)
	if !ok || width < 9900 || width > 10100 || height < 14900 || height > 15100 {
		t.Fatalf("pdfFirstPageSize = %dx%d ok=%t, want about 10000x15000", width, height, ok)
	}
}
