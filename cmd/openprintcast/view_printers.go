package main

import (
	"math"
	"path/filepath"

	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	bridgenet "github.com/ilyasaftr/OpenPrintCast/internal/net"
)

// widePrintersWidth is the window width from which the toolbar shows the
// Scan Again caption next to its icon.
const widePrintersWidth = 740

const scanIconSize = 16

// minControlHeight is the HIG default control size on the desktop (28 pt):
// the checkbox's clickable box, 17 pt tall by itself, is raised to it.
const minControlHeight = 28

// Search field wording.
const (
	searchPlaceholder = "Search printers"
	searchTip         = "Search by name or location (Ctrl+F)"
)

// folderBehaviorCaption says what Print to Folder saves; it needs no
// Windows printer, so it is shown whether or not a folder is chosen.
const folderBehaviorCaption = "Saved as PDF files in the folder you choose. Only page ranges are applied; color, copies and orientation are not."

// folderHintCaption is the footer hint shown until a folder is chosen.
const folderHintCaption = "Choose a folder to enable sharing."

// Printer status cell metrics: the cell has a fixed width per layout, so
// the info button and the switch keep one trailing edge in every row.
const (
	printerStatusIconSize     = 16
	printerStatusWideWidth    = 148
	printerStatusCompactWidth = printerStatusIconSize
)

// printerTile is the leading icon of a printer: a gray document for
// software printers, the accent-colored printer otherwise.
func printerTile(c *ui.Context, p *core.PrinterInfo) {
	if p.IsVirtual {
		iconTile(c, documentIcon, tileGray)
	} else {
		iconTile(c, printerIcon, c.Theme().Accent)
	}
}

// viewPrinters follows the System Settings pattern: a toolbar for finding
// and scanning, then inset grouped lists whose rows carry the switch at
// the trailing edge. The switch needs no On/Off caption: the row names what
// it controls and its position shows the state.
func (a *bridgeApp) viewPrinters(c *ui.Context) {
	t := c.Theme()
	a.scanTick(c)
	ui.Row(c).Gap(sectionGap).Children(func() { a.printersToolbar(c) })
	a.viewNetworkBanner(c)
	ui.Scroll(c).Grow(1).Gap(controlGap).Padding(0, scrollbarGutter, 0, 0).Children(func() {
		a.printerGroup(c)
		groupFooter(c, localizedConnectionLine(c.Locale(), a.host, a.lanIP(), bridgenet.DefaultPort), t.TextMuted)
		groupSpacer(c)
		groupHeader(c, "Destinations", nil)
		a.folderGroup(c)
	})
}

// printersToolbar holds the search field, the virtual-printer filter and
// the rescan button. Ctrl+F moves the keyboard to the search field.
func (a *bridgeApp) printersToolbar(c *ui.Context) {
	width, _ := c.Size()
	wide := width >= widePrintersWidth
	if c.Shortcut(ui.Cmd, ui.KeyF) {
		a.printerSearch.SelectAll()
	}
	ui.SearchField(c.Key("printer-search"), &a.printerQuery).Placeholder(localize(c.Locale(), searchPlaceholder)).Label(localize(c.Locale(), "Find a printer")).
		Tooltip(localize(c.Locale(), searchTip)).KeyShortcuts(ui.Cmd, ui.KeyF).Bind(&a.printerSearch).Grow(1)
	if ui.Checkbox(c.Key("show-virtual-printers"), &a.cfg.ShowVirtualPrinters, localize(c.Locale(), "Show virtual printers")).MinHeight(minControlHeight).
		Tooltip(localize(c.Locale(), "Include software printers such as Microsoft Print to PDF")).Changed() {
		a.showVirtualPrintersChanged()
	}
	a.scanButton(c, wide)
}

// printerGroup is the "Printers" list: one row per printer matching the
// search, or a message explaining why there are none.
func (a *bridgeApp) printerGroup(c *ui.Context) {
	t := c.Theme()
	shown, visible := a.filterPrinters()
	groupHeader(c, "Printers", func() {
		// The heading row reserves the scan caption's line height
		// even while no caption shows, and the shared count sits in
		// a slot sized for two-digit counts, right-aligned: neither
		// the count nor the list below moves when a scan caption
		// appears or the count gains a digit.
		ui.Row(c).Gap(sectionGap).MinHeight(scanCaptionHeight(c)).AlignItems(ui.Center).Children(func() {
			a.scanStatusCaption(c)
			shared, total := a.sharedListedCount(), visible
			captionText(c, localizedSharedSummary(c.Locale(), shared, total), t.TextMuted).
				SingleLine().Width(sharedCountSlotWidth(c, shared, total)).TextAlign(ui.End).Shrink(0)
		})
	})
	var rows []func()
	for _, p := range shown {
		rows = append(rows, func() { a.printerRow(c, p) })
	}
	if len(rows) == 0 {
		msg := emptyPrintersMessage(visible)
		rows = append(rows, func() { translatedText(c, msg).TextColor(t.TextMuted).Padding(rowPaddingH) })
	}
	listGroup(c, rows...)
}

// MeasureText always measures at the theme's font size, so caption
// measurements (captionFontSize) are scaled down from it. The scale
// is near-exact for widths and line heights; widths keep 2px of
// slack so a scaled slot never clips the text it reserves for.
func captionScale(c *ui.Context) float32 {
	if size := c.Theme().FontSize; size > 0 {
		return captionFontSize / size
	}
	return 1
}

// sharedCountSlotWidth is the fixed width of the "N of M shared"
// count in the Printers heading: wide enough for two-digit counts in
// the current locale (88 is the widest two-digit pair in most fonts),
// or the current count itself when it is wider, so the scan caption
// beside it does not shift as printers are shared or found.
func sharedCountSlotWidth(c *ui.Context, shared, total int) float32 {
	slot := float32(0)
	for _, pair := range [][2]int{{88, 88}, {shared, total}} {
		w, _ := c.MeasureText(0, ui.Span{Text: localizedSharedSummary(c.Locale(), pair[0], pair[1])})
		if w > slot {
			slot = w
		}
	}
	// Whole pixels: a fractional slot width rounds differently in
	// layout depending on what sits beside it, which is itself a
	// sub-pixel shift.
	return float32(math.Ceil(float64(slot*captionScale(c)))) + 2
}

// captionLineHeight is the height of one caption line holding text in
// the current locale, for reserving a caption's slot while it is not
// showing.
func captionLineHeight(c *ui.Context, text string) float32 {
	_, h := c.MeasureText(0, ui.Span{Text: localize(c.Locale(), text)})
	if h <= 0 {
		return 17
	}
	return float32(math.Round(float64(h * captionScale(c))))
}

// printerRowNote combines the row's optional extra lines — the ink strip
// and the compatibility warning — into the one note slot the row has.
// Each line's space is reserved whenever it can still appear for this
// printer (a physical printer's readings, a shared printer's warning),
// because both arrive asynchronously after the row is already on
// screen: without the reserve, every row below jumps when they land.
func (a *bridgeApp) printerRowNote(c *ui.Context, p *core.PrinterInfo) func() {
	strip := a.supplyStripNote(c, p)
	compat := a.compatibilityNote(c, p)
	var slots []func()
	switch {
	case strip != nil:
		slots = append(slots, strip)
	case supplyStripReserved(p):
		slots = append(slots, func() { ui.Box(c).Height(supplyStripSlotHeight) })
	}
	switch {
	case compat != nil:
		slots = append(slots, compat)
	case compatibilityReserved(p):
		slots = append(slots, func() { ui.Box(c).Height(compatibilitySlotHeight(c)) })
	}
	if len(slots) == 0 {
		return nil
	}
	return func() {
		for _, slot := range slots {
			slot()
		}
	}
}

// filterPrinters returns the printers matching the search query and how
// many printers are visible at all, ignoring the query.
func (a *bridgeApp) filterPrinters() (shown []*core.PrinterInfo, visible int) {
	for i := range a.printers {
		p := &a.printers[i]
		if !a.visiblePrinter(*p) {
			continue
		}
		visible++
		if matchesPrinter(*p, a.printerQuery) {
			shown = append(shown, p)
		}
	}
	return shown, visible
}

// emptyPrintersMessage explains an empty printer list: either nothing
// matched the search, or there is nothing to search.
func emptyPrintersMessage(visible int) string {
	if visible == 0 {
		return "No printers found. Add a printer in Windows Settings, or show virtual printers."
	}
	return "No printers match your search. Try another name or location."
}

// printerRow is one printer: tile, name and where it appears, an info
// button for name and location, and the share switch at the trailing edge.
func (a *bridgeApp) printerRow(c *ui.Context, p *core.PrinterInfo) {
	detail, detailColor := a.printerDetail(c.Locale(), c.Theme(), p)
	ui.Column(c.Key(p.WindowsName)).Children(func() {
		listRowWithNote(c, func() { printerTile(c, p) }, func() { printerTitle(c, p) }, detail, detailColor, a.printerRowNote(c, p), func() {
			a.printerStatusCell(c, p)
			if infoButton(c, "Name and location for "+p.WindowsName, "Name and location") {
				a.openPrinterSheet(p)
			}
			if ui.Switch(c, &p.Enabled).Label(localize(c.Locale(), "Share ") + p.WindowsName).Changed() {
				a.printersChanged(p.WindowsName)
			}
		})
	})
}

// printerStatusCell shows the printer's cached condition as symbol and
// label, or the symbol alone in a compact window. It never queries the
// backend: the status monitor refreshes the cache off the UI thread.
func (a *bridgeApp) printerStatusCell(c *ui.Context, p *core.PrinterInfo) {
	cond, _ := a.printerStatus.Condition(p.WindowsName)
	view := describeCondition(cond)
	width, _ := c.Size()
	wide := width >= widePrintersWidth
	cellWidth := float32(printerStatusCompactWidth)
	if wide {
		cellWidth = printerStatusWideWidth
	}
	ui.Row(c).Gap(statusCellGap).Width(cellWidth).Shrink(0).Children(func() {
		ui.Icon(c, conditionSymbol(view.icon)).FontSize(printerStatusIconSize).TextColor(levelColor(c.Theme(), view.level))
		if wide {
			translatedText(c, view.label).SingleLine().MinWidth(0)
		}
	}).Label(localize(c.Locale(), "Status") + " of " + p.WindowsName + ": " + localize(c.Locale(), view.label)).
		Tooltip(localize(c.Locale(), view.tip))
}

// printerTitle is the printer's Windows name, badged when it is virtual.
func printerTitle(c *ui.Context, p *core.PrinterInfo) {
	ui.Row(c).Gap(controlGap).Children(func() {
		ui.Text(c, p.WindowsName).Bold().SingleLine().MinWidth(0)
		if p.IsVirtual {
			ui.Badge(c, localize(c.Locale(), "Virtual")).Tooltip(localize(c.Locale(), "A software printer (for example PDF), not a physical one"))
		}
	})
}

// printerDetail is the secondary line of a printer row and its color: how
// the printer appears on devices, or a warning for a hidden shared one.
func (a *bridgeApp) printerDetail(locale string, t *ui.Theme, p *core.PrinterInfo) (string, ui.Color) {
	if p.IsVirtual && p.Enabled && !a.cfg.ShowVirtualPrinters {
		return localize(locale, "Previously shared virtual printer; turn off sharing to hide it."), t.Warning
	}
	detail := localizeFormat(locale, "Appears as “%s”", p.DisplayName())
	if p.Location != "" {
		detail += "  ·  " + p.Location
	}
	return detail, t.TextMuted
}

// folderGroup is the "Print to Folder" destination: a switch row and a
// folder chooser row, plus a footer that says what is saved and, while no
// folder is chosen, what to do first.
func (a *bridgeApp) folderGroup(c *ui.Context) {
	listGroup(c, func() { a.folderSwitchRow(c) }, func() { a.folderChooserRow(c) })
	t := c.Theme()
	// The choose-a-folder hint's line is reserved once a folder is
	// chosen, so the behavior caption below does not jump up when
	// the hint goes away.
	if !filepath.IsAbs(a.cfg.FolderPath) {
		groupFooter(c, folderHintCaption, t.TextMuted)
	} else {
		ui.Box(c).Height(captionLineHeight(c, folderHintCaption))
	}
	groupFooter(c, folderBehaviorCaption, t.TextMuted)
}

// folderSwitchRow is the Print to Folder row with its share switch.
func (a *bridgeApp) folderSwitchRow(c *ui.Context) {
	t := c.Theme()
	_, available := a.folderPrinter()
	detail, detailColor := localize(c.Locale(), "Save print jobs as PDF files on this PC."), t.TextMuted
	if a.cfg.FolderEnabled && !available {
		detail, detailColor = localize(c.Locale(), "Needs setup"), t.Warning
	}
	listRow(c, func() { iconTile(c, folderIcon, tileOrange) },
		func() { translatedText(c, "Print to Folder").Bold().SingleLine() }, detail, detailColor, func() {
			disabled := !a.cfg.FolderEnabled && !filepath.IsAbs(a.cfg.FolderPath)
			if ui.Switch(c.Key("share-print-to-folder"), &a.cfg.FolderEnabled).Label(localize(c.Locale(), "Share Print to Folder")).Disabled(disabled).Changed() {
				a.folderEnabledChanged()
			}
		})
}

// folderChooserRow shows the chosen folder, aligned under the row titles,
// with the button that picks another one.
func (a *bridgeApp) folderChooserRow(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Gap(rowGap).Padding(rowPaddingV, rowPaddingH, rowPaddingV, rowPaddingH+tileSize+rowGap).MinHeight(settingRowMinHeight).Children(func() {
		translatedText(c, "Folder").SingleLine()
		path := a.cfg.FolderPath
		if path == "" {
			path = localize(c.Locale(), "None selected")
		}
		ui.Text(c, path).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine().TextAlign(ui.End)
		if ui.Button(c, localize(c.Locale(), "Choose Folder…")).Clicked() {
			a.chooseFolder()
		}
	})
}
