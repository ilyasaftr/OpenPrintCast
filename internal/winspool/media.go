package winspool

import (
	"math"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// pixelsToHundredthsMM converts a device pixel count at dpi into hundredths
// of a millimetre.
func pixelsToHundredthsMM(pixels, dpi int) int {
	return int(math.Round(float64(pixels) * 2540 / float64(dpi)))
}

// matchPaperForSize returns the PaperID of the supported form nearest
// to a width x height sheet (hundredths of a mm), when one agrees
// within tolerance per side, ignoring orientation. Thermal label
// sizes differ by naming convention (100x150mm vs 4x6in), so the
// caller picks the tolerance.
func matchPaperForSize(sizes []core.MediaSize, width, height, tolerance int) (int, bool) {
	if width > height {
		width, height = height, width
	}
	best, bestDiff := 0, tolerance+1
	for _, size := range sizes {
		if size.PaperID <= 0 || size.Width <= 0 || size.Height <= 0 {
			continue
		}
		w, h := size.Width, size.Height
		if w > h {
			w, h = h, w
		}
		diff := max(absDiff(w, width), absDiff(h, height))
		if diff <= tolerance && diff < bestDiff {
			best, bestDiff = size.PaperID, diff
		}
	}
	return best, best != 0
}

func absDiff(a, b int) int {
	if a < b {
		return b - a
	}
	return a - b
}

// sameSheetSize reports whether two paper sizes agree within one
// millimetre per side, ignoring orientation.
func sameSheetSize(w, h, width, height int) bool {
	if w > h {
		w, h = h, w
	}
	if width > height {
		width, height = height, width
	}
	return math.Abs(float64(w-width)) <= 100 && math.Abs(float64(h-height)) <= 100
}
