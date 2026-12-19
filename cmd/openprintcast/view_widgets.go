package main

import (
	"github.com/egoist/mygo/ui"
)

// Layout metrics follow the Windows spacing rhythm (4 px grid): 16 from
// the window edge, 12 between content areas, 8 between related controls.
const (
	pagePadding   = 16
	sectionGap    = 12
	controlGap    = 8
	settingsWidth = 640
	rowInset      = 56
	settingInset  = 14
	// scrollbarGutter is reserved at the right edge of scrolling
	// content: the overlay scrollbar's track (12) plus breathing
	// room, so the bar never paints over header text or card edges.
	scrollbarGutter = 16
)

// The app mark in the header shows from headerMarkMinWidth, where the
// tagline still fits beside it and the status controls.
const (
	headerMarkSize     = 40
	headerMarkMinWidth = 800
)

// Typography and row metrics shared by the grouped lists.
const (
	headlineFontSize = 20
	titleFontSize    = 16
	captionFontSize  = 12

	groupRadius         = 10
	rowGap              = 12
	rowPaddingV         = 10
	rowPaddingH         = 14
	listRowMinHeight    = 52
	settingRowMinHeight = 44
	captionTextGap      = 2
	groupCaptionPadding = 4
	groupSpacing        = 4

	statusDotSize       = 8
	hairline            = 1
	fullyRounded        = 999
	pillGap             = 6
	pillPaddingV        = 4
	pillPaddingH        = 10
	bannerGap           = 10
	bannerPaddingV      = 10
	bannerPaddingH      = 12
	statusCellGap       = 6
	sheetButtonsTop     = 4
	emptyStatePadding   = 24
	iconButtonIconSize  = 18
	emptyStateIconSize  = 56
	emptyStateBodyWidth = 420
)

// Button chrome: the toolkit pads a button by 14 on each side and 6
// above and below, and a secondary button's hairline border adds 2 to
// each dimension that a primary button (no border) does not have. A
// button whose label or primary/secondary role changes with state
// (Pause/Resume, the setup and remedy buttons) therefore changes size
// by itself unless its geometry is pinned: stableButtonWidth and
// stableButtonHeight give every state the widest label's size, in the
// current locale and font, so neighbors never move.
const (
	buttonChromeWidth  = 30 // 2*14 padding + 2 border
	buttonChromeHeight = 14 // 2*6 padding + 2 border
	iconButtonWidth    = 38
)

// measuredTextWidth is the widest of texts as the theme draws them, at
// the given weight (0: regular). It reserves label slots whose text
// changes width with state: the status pill, a tab going semibold.
func measuredTextWidth(c *ui.Context, weight int, texts ...string) float32 {
	var widest float32
	for _, text := range texts {
		if w, _ := c.MeasureText(0, ui.Span{Text: text, Weight: weight}); w > widest {
			widest = w
		}
	}
	return widest
}

// stableButtonWidth fits the widest of the already-localized labels a
// button can show, chrome included.
func stableButtonWidth(c *ui.Context, labels ...string) float32 {
	return measuredTextWidth(c, 0, labels...) + buttonChromeWidth
}

// stableButtonHeight is one line of button text plus its chrome: the
// secondary button's natural height, which a primary button is pinned
// to so swapping roles does not resize it by the border's 2.
func stableButtonHeight(c *ui.Context) float32 {
	_, h := c.MeasureText(0, ui.Span{Text: "Ag"})
	return h + buttonChromeHeight
}

// levelColor maps a severity to a theme color; it is always shown next to
// a text label, never alone.
func levelColor(t *ui.Theme, l level) ui.Color {
	switch l {
	case levelOK:
		return t.Success
	case levelWarn:
		return t.Warning
	case levelError:
		return t.Danger
	default:
		return t.TextMuted
	}
}

// statusDot is the small colored marker before a status label.
func statusDot(c *ui.Context, l level) {
	ui.Box(c).Size(statusDotSize, statusDotSize).Radius(statusDotSize / 2).Background(levelColor(c.Theme(), l))
}

// captionText is the small secondary text used for details and captions.
func captionText(c *ui.Context, text string, color ui.Color) ui.Element {
	return translatedText(c, text).FontSize(captionFontSize).TextColor(color)
}

func translatedText(c *ui.Context, text string) ui.Element {
	return ui.Text(c, localize(c.Locale(), text))
}

// groupHeader and groupFooter are the small secondary captions above and
// below a grouped list, as in System Settings.
func groupHeader(c *ui.Context, title string, trailing func()) ui.Element {
	t := c.Theme()
	return ui.Row(c).Padding(0, groupCaptionPadding).Children(func() {
		captionText(c, title, t.TextMuted).Bold().SingleLine().Grow(1)
		if trailing != nil {
			trailing()
		}
	})
}

func groupFooter(c *ui.Context, text string, color ui.Color) {
	captionText(c, text, color).Padding(0, groupCaptionPadding)
}

// groupSpacer separates one group (footer) from the next group's header.
func groupSpacer(c *ui.Context) { ui.Box(c).Height(groupSpacing) }

// listGroup is an inset grouped list: one rounded container whose rows are
// separated by hairlines inset to the text edge.
func listGroup(c *ui.Context, rows ...func()) { listGroupInset(c, rowInset, rows...) }

func listGroupInset(c *ui.Context, inset float32, rows ...func()) {
	t := c.Theme()
	ui.Column(c).Radius(groupRadius).Background(t.Surface).Border(hairline, t.Border).Clip().Children(func() {
		for i, row := range rows {
			if i > 0 {
				ui.Box(c).Height(1).Background(t.Border).MarginStart(inset)
			}
			row()
		}
	})
}

// listRow lays out one row: a leading tile, a title with an optional
// secondary line, and trailing controls that stay at the same edge for
// every row so the eye can scan down them.
func listRow(c *ui.Context, tile func(), title func(), detail string, detailColor ui.Color, trailing func()) {
	listRowWithNote(c, tile, title, detail, detailColor, nil, trailing)
}

// listRowWithNote is a listRow with an optional note (nil: none) drawn
// under the secondary line, for rows that need a warning of their own.
func listRowWithNote(c *ui.Context, tile func(), title func(), detail string, detailColor ui.Color, note, trailing func()) {
	ui.Row(c).Gap(rowGap).Padding(rowPaddingV, rowPaddingH).MinHeight(listRowMinHeight).Children(func() {
		tile()
		ui.Column(c).Gap(captionTextGap).Grow(1).MinWidth(0).Children(func() {
			title()
			captionText(c, detail, detailColor).SingleLine()
			if note != nil {
				note()
			}
		})
		trailing()
	})
}

// settingRow is one row of a grouped form: the title and its explanation
// at the leading edge, the control at the trailing edge.
func settingRow(c *ui.Context, title, detail string, control func()) {
	settingRowDetails(c, title, func() {
		if detail != "" {
			captionText(c, detail, c.Theme().TextMuted)
		}
	}, control)
}

// settingRowDetails is a settingRow whose explanation is drawn by details,
// which may stack several lines. The row is keyed by its title: element
// identity is positional otherwise, and a switch or input here would
// inherit the animation and interaction state of whatever sat in its place
// before — another section's switch visibly flipping to its own value.
func settingRowDetails(c *ui.Context, title string, details, control func()) {
	ui.Row(c.Key(title)).Gap(rowGap).Padding(rowPaddingV, rowPaddingH).MinHeight(settingRowMinHeight).Children(func() {
		ui.Column(c).Gap(captionTextGap).Grow(1).MinWidth(0).Children(func() {
			translatedText(c, title)
			details()
		})
		ui.Row(c).Gap(controlGap).Shrink(0).Children(control)
	})
}

// valueRow is a read-only fact: label at the leading edge, selectable
// value at the trailing edge in secondary text.
func valueRow(c *ui.Context, label, value string) {
	ui.Row(c).Gap(rowGap).Padding(rowPaddingV, rowPaddingH).MinHeight(settingRowMinHeight).Children(func() {
		translatedText(c, label).SingleLine().Shrink(0)
		ui.Text(c, value).TextColor(c.Theme().TextMuted).Grow(1).MinWidth(0).SingleLine().TextAlign(ui.End).
			Selectable().Tooltip(value)
	})
}

// infoButton is a borderless icon button at the end of a row; HIG reserves
// the info button for revealing more about the row's content.
func infoButton(c *ui.Context, label, tip string) bool {
	return iconButton(c, infoIcon, label, tip)
}

// iconButton is a borderless, toolbar-style button showing only its icon; label
// is its accessible name and tip the tooltip. It reports a click.
func iconButton(c *ui.Context, icon *ui.SVG, label, tip string) bool {
	clicked := false
	ui.Toolbar(c, func() {
		// Pinned size: the toolbar button's natural box depends on
		// its padding and the icon, and a row of controls must not
		// resize around it when a neighbor appears or changes.
		clicked = ui.Button(c, "").Label(localize(c.Locale(), label)).Tooltip(localize(c.Locale(), tip)).
			Size(iconButtonWidth, stableButtonHeight(c)).Children(func() {
			ui.Icon(c, icon).FontSize(iconButtonIconSize)
		}).Clicked()
	}).Shrink(0)
	return clicked
}

// emptyState fills a page with a centered icon, explanation and, when
// there is one, the next step: an empty page is never left blank.
func emptyState(c *ui.Context, icon *ui.SVG, title, body string, action func()) {
	ui.Column(c).Grow(1).Center().Gap(controlGap).Padding(emptyStatePadding).Children(func() {
		iconTileSized(c, icon, tileGray, emptyStateIconSize)
		translatedText(c, title).FontSize(titleFontSize).Bold().Margin(controlGap, 0, 0, 0)
		translatedText(c, body).TextColor(c.Theme().TextMuted).MaxWidth(emptyStateBodyWidth).TextAlign(ui.Center)
		// The action's slot is always reserved, spacer included:
		// the column is centered, so an action appearing (or
		// going) would otherwise move the icon, title and body.
		groupSpacer(c)
		ui.Box(c).MinHeight(stableButtonHeight(c)).Center().Children(func() {
			if action != nil {
				action()
			}
		})
	})
}
