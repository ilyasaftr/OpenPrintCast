package net

import (
	"strconv"

	"github.com/OpenPrinting/goipp"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

func mediaChoiceForName(attr goipp.Attribute, shared *SharedState, printer core.PrinterInfo) (mediaChoice, bool) {
	if len(attr.Values) != 1 || !isNameOrKeyword(attr.Values[0].T) {
		return mediaChoice{}, false
	}
	_, choices := mediaChoices(shared, printer)
	for _, choice := range choices {
		if attr.Values[0].V.String() == choice.name {
			return choice, true
		}
	}
	// A standard name the driver does not use verbatim can still select
	// the nearest form: a client asking for 4x6in labels gets the
	// printer's 100x150mm form, and vice versa.
	for _, size := range standardMediaSizes {
		if attr.Values[0].V.String() == size.name {
			return nearestMediaChoice(choices, size.width, size.height)
		}
	}
	return mediaChoice{}, false
}

// nearestMediaChoice returns the choice nearest to a width x height
// request (hundredths of a mm) within mediaMatchTolerance per side,
// ignoring orientation.
func nearestMediaChoice(choices []mediaChoice, width, height int) (mediaChoice, bool) {
	if width > height {
		width, height = height, width
	}
	var best mediaChoice
	bestDiff := mediaMatchTolerance + 1
	for _, choice := range choices {
		w, h := choice.width, choice.height
		if w > h {
			w, h = h, w
		}
		diff := max(absInt(w-width), absInt(h-height))
		if diff <= mediaMatchTolerance && diff < bestDiff {
			best, bestDiff = choice, diff
		}
	}
	return best, bestDiff <= mediaMatchTolerance
}

func mediaChoiceForCollection(attr goipp.Attribute, shared *SharedState, printer core.PrinterInfo) (mediaChoice, bool) {
	if len(attr.Values) != 1 || attr.Values[0].T != goipp.TagBeginCollection {
		return mediaChoice{}, false
	}
	requested, ok := attr.Values[0].V.(goipp.Collection)
	if !ok {
		return mediaChoice{}, false
	}
	_, choices := mediaChoices(shared, printer)
	for _, choice := range choices {
		if matchesMediaCollection(requested, choice) {
			return choice, true
		}
	}
	// Nearest-form fallback for a requested size no form matches
	// exactly (100x150mm requested, 4x6in loaded, or the reverse).
	// Other members must still be ones this printer understands.
	width, height, ok := requestedMediaSize(requested)
	if !ok {
		return mediaChoice{}, false
	}
	choice, ok := nearestMediaChoice(choices, width, height)
	if !ok {
		return mediaChoice{}, false
	}
	// An exact-size form exists but the collection disagreed with it
	// (a borderless margin request, say): that rejection stands, the
	// fallback is only for sizes no form matches exactly.
	cw, ch := choice.width, choice.height
	if cw > ch {
		cw, ch = ch, cw
	}
	rw, rh := width, height
	if rw > rh {
		rw, rh = rh, rw
	}
	if cw == rw && ch == rh {
		return mediaChoice{}, false
	}
	for _, member := range requested {
		if member.Name == "media-size" {
			continue
		}
		if matches, _ := matchesMediaMember(member, choice); !matches &&
			!isMediaMarginName(member.Name) {
			return mediaChoice{}, false
		}
	}
	return choice, true
}

func isMediaMarginName(name string) bool {
	switch name {
	case "media-left-margin", "media-right-margin", "media-top-margin", "media-bottom-margin":
		return true
	}
	return false
}

// requestedMediaSize extracts a media-col's media-size dimensions.
func requestedMediaSize(requested goipp.Collection) (width, height int, ok bool) {
	for _, member := range requested {
		if member.Name != "media-size" || len(member.Values) != 1 ||
			member.Values[0].T != goipp.TagBeginCollection {
			continue
		}
		size, isCollection := member.Values[0].V.(goipp.Collection)
		if !isCollection {
			return 0, 0, false
		}
		x, errX := strconv.Atoi(opAttrString(goipp.Attributes(size), "x-dimension"))
		y, errY := strconv.Atoi(opAttrString(goipp.Attributes(size), "y-dimension"))
		if errX != nil || errY != nil || x <= 0 || y <= 0 {
			return 0, 0, false
		}
		return x, y, true
	}
	return 0, 0, false
}

// matchesMediaCollection accepts a requested media-col only when every
// member agrees with choice and the size is pinned down.
func matchesMediaCollection(requested goipp.Collection, choice mediaChoice) bool {
	matchedSize := false
	seen := make(map[string]bool)
	for _, member := range requested {
		if seen[member.Name] || len(member.Values) != 1 {
			return false
		}
		seen[member.Name] = true
		matches, definesSize := matchesMediaMember(member, choice)
		if !matches {
			return false
		}
		matchedSize = matchedSize || definesSize
	}
	return matchedSize
}

// matchesMediaMember reports whether one single-valued media-col member
// agrees with choice, and whether that member identifies the paper size.
func matchesMediaMember(member goipp.Attribute, choice mediaChoice) (matches, definesSize bool) {
	tag, value := member.Values[0].T, member.Values[0].V
	switch member.Name {
	case "media-size-name", "media-key":
		matches = isNameOrKeyword(tag) && value.String() == choice.name
		return matches, matches
	case "media-size":
		matches = matchesMediaSize(member, choice)
		return matches, matches
	case "media-source", "media-type":
		return tag == goipp.TagKeyword && value.String() == valueAuto, false
	case "media-left-margin", "media-right-margin", "media-top-margin", "media-bottom-margin":
		return matchesMediaMargin(member, choice), false
	default:
		return false, false
	}
}

func matchesMediaSize(member goipp.Attribute, choice mediaChoice) bool {
	if member.Values[0].T != goipp.TagBeginCollection {
		return false
	}
	size, ok := member.Values[0].V.(goipp.Collection)
	if !ok || len(size) != 2 ||
		opAttrString(goipp.Attributes(size), "x-dimension") != strconv.Itoa(choice.width) ||
		opAttrString(goipp.Attributes(size), "y-dimension") != strconv.Itoa(choice.height) {
		return false
	}
	for _, dimension := range size {
		if (dimension.Name != "x-dimension" && dimension.Name != "y-dimension") ||
			len(dimension.Values) != 1 || dimension.Values[0].T != goipp.TagInteger {
			return false
		}
	}
	return true
}

func matchesMediaMargin(member goipp.Attribute, choice mediaChoice) bool {
	if member.Values[0].T != goipp.TagInteger {
		return false
	}
	for _, margin := range mediaMargins(choice.margins) {
		if margin.name == member.Name {
			return member.Values[0].V.String() == strconv.Itoa(margin.value)
		}
	}
	return false
}
