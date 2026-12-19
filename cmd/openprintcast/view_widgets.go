package main

import (
	s "github.com/egoist/mygo/style"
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

// levelColor maps a severity to a theme color; it is always shown next to
// a text label, never alone.
func levelColor(t *ui.Theme, l level) s.Color {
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
func statusDot(l level) {
	ui.Box().Style(s.Width(statusDotSize), s.Height(statusDotSize), s.Radius(statusDotSize/2), s.Background(levelColor(currentTheme(), l)))
}

// captionText is the small secondary text used for details and captions.
func captionText(text string, color s.Color) ui.Element {
	return translatedText(text).Style(s.FontSize(captionFontSize), s.TextColor(color))
}

func translatedText(text string) ui.Element {
	c := ui.Current()
	return ui.Text(localize(c.Locale(), text))
}

// groupHeader and groupFooter are the small secondary captions above and
// below a grouped list, as in System Settings.
func groupHeader(title string, trailing func()) ui.Element {
	return ui.Row().Style(s.Padding(0, groupCaptionPadding)).Children(func() {
		captionText(title, s.Palette.TextMuted).Style(s.FontWeight(s.Bold), s.SingleLine(true), s.Grow(1))
		if trailing != nil {
			trailing()
		}
	})
}

func groupFooter(text string, color s.Color) {
	captionText(text, color).Style(s.Padding(0, groupCaptionPadding))
}

// groupSpacer separates one group (footer) from the next group's header.
func groupSpacer() { ui.Box().Style(s.Height(groupSpacing)) }

// listGroup is an inset grouped list: one rounded container whose rows are
// separated by hairlines inset to the text edge.
func listGroup(rows ...func()) { listGroupInset(rowInset, rows...) }

func listGroupInset(inset float32, rows ...func()) {
	ui.Column().Style(s.Radius(groupRadius), s.Background(s.Palette.Surface), s.BorderWidth(hairline), s.BorderColor(s.Palette.Border), s.Overflow(s.Clip)).Children(func() {
		for i, row := range rows {
			if i > 0 {
				ui.Box().Style(s.Height(1), s.Background(s.Palette.Border), s.MarginStart(inset))
			}
			row()
		}
	})
}

// listRow lays out one row: a leading tile, a title with an optional
// secondary line, and trailing controls that stay at the same edge for
// every row so the eye can scan down them.
func listRow(tile func(), title func(), detail string, detailColor s.Color, trailing func()) {
	listRowWithNote(tile, title, detail, detailColor, nil, trailing)
}

// listRowWithNote is a listRow with an optional note (nil: none) drawn
// under the secondary line, for rows that need a warning of their own.
func listRowWithNote(tile func(), title func(), detail string, detailColor s.Color, note, trailing func()) {
	ui.Row().Style(s.Gap(rowGap), s.Padding(rowPaddingV, rowPaddingH), s.MinHeight(listRowMinHeight)).Children(func() {
		tile()
		ui.Column().Style(s.Gap(captionTextGap), s.Grow(1), s.MinWidth(0)).Children(func() {
			title()
			captionText(detail, detailColor).Style(s.SingleLine(true))
			if note != nil {
				note()
			}
		})
		trailing()
	})
}

// settingRow is one row of a grouped form: the title and its explanation
// at the leading edge, the control at the trailing edge.
func settingRow(title, detail string, control func()) {
	settingRowDetails(title, func() {
		if detail != "" {
			captionText(detail, s.Palette.TextMuted)
		}
	}, control)
}

// settingRowDetails is a settingRow whose explanation is drawn by details,
// which may stack several lines. The row is keyed by its title: element
// identity is positional otherwise, and a switch or input here would
// inherit the animation and interaction state of whatever sat in its place
// before — another section's switch visibly flipping to its own value.
func settingRowDetails(title string, details, control func()) {
	ui.Row().Key(title).Style(s.Gap(rowGap), s.Padding(rowPaddingV, rowPaddingH), s.MinHeight(settingRowMinHeight)).Children(func() {
		ui.Column().Style(s.Gap(captionTextGap), s.Grow(1), s.MinWidth(0)).Children(func() {
			translatedText(title)
			details()
		})
		ui.Row().Style(s.Gap(controlGap), s.NoShrink(true)).Children(control)
	})
}

// valueRow is a read-only fact: label at the leading edge, selectable
// value at the trailing edge in secondary text.
func valueRow(label, value string) {
	ui.Row().Style(s.Gap(rowGap), s.Padding(rowPaddingV, rowPaddingH), s.MinHeight(settingRowMinHeight)).Children(func() {
		translatedText(label).Style(s.SingleLine(true), s.NoShrink(true))
		ui.Text(value).Style(s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.TextAlign(s.End)).
			Selectable().Tooltip(value)
	})
}

// infoButton is a borderless icon button at the end of a row; HIG reserves
// the info button for revealing more about the row's content.
func infoButton(label, tip string, onClick func()) {
	iconButton(infoIcon, label, tip, onClick)
}

// iconButton is a borderless, toolbar-style button showing only its icon; label
// is its accessible name and tip the tooltip.
func iconButton(icon *ui.SVG, label, tip string, onClick func()) {
	c := ui.Current()
	ui.Toolbar(func() {
		ui.Button("").Label(localize(c.Locale(), label)).Tooltip(localize(c.Locale(), tip)).Children(func() {
			ui.Icon(icon).Style(s.FontSize(iconButtonIconSize))
		}).OnClick(onClick)
	}).Style(s.NoShrink(true))
}

// emptyState fills a page with a centered icon, explanation and, when
// there is one, the next step: an empty page is never left blank.
func emptyState(icon *ui.SVG, title, body string, action func()) {
	ui.Column().Style(s.Grow(1), s.Align(s.Center), s.Justify(s.Center), s.Gap(controlGap), s.Padding(emptyStatePadding)).Children(func() {
		iconTileSized(icon, tileGray, emptyStateIconSize)
		translatedText(title).Style(s.FontSize(titleFontSize), s.FontWeight(s.Bold), s.Margin(controlGap, 0, 0, 0))
		translatedText(body).Style(s.TextColor(s.Palette.TextMuted), s.MaxWidth(emptyStateBodyWidth), s.TextAlign(s.Center))
		if action != nil {
			groupSpacer()
			action()
		}
	})
}
