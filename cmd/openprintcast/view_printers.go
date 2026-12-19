package main

import (
	"path/filepath"

	s "github.com/egoist/mygo/style"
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

// Printer status cell metrics: the cell has a fixed width per layout, so
// the info button and the switch keep one trailing edge in every row.
const (
	printerStatusIconSize     = 16
	printerStatusWideWidth    = 148
	printerStatusCompactWidth = printerStatusIconSize
)

// printerTile is the leading icon of a printer: a gray document for
// software printers, the accent-colored printer otherwise.
func printerTile(p *core.PrinterInfo) {
	if p.IsVirtual {
		iconTile(documentIcon, tileGray)
	} else {
		iconTile(printerIcon, s.Palette.Accent)
	}
}

// viewPrinters follows the System Settings pattern: a toolbar for finding
// and scanning, then inset grouped lists whose rows carry the switch at
// the trailing edge. The switch needs no On/Off caption: the row names what
// it controls and its position shows the state.
func (a *bridgeApp) viewPrinters() {
	c := ui.Current()
	a.scanTick()
	ui.Row().Style(s.Gap(sectionGap)).Children(func() { a.printersToolbar() })
	a.viewNetworkBanner()
	ui.ScrollView().Style(s.Grow(1), s.Gap(controlGap)).Children(func() {
		// The lists remake when the search or the virtual filter
		// changes; the toolbar above them does not, so the search
		// field keeps focus and caret while typing.
		type listKey struct {
			query       string
			showVirtual bool
		}
		ui.DynamicOn(func() listKey {
			return listKey{a.querySignal().Get(), a.showVirtualSignal().Get()}
		}, func(listKey) {
			a.printerGroup()
			groupFooter(localizedConnectionLine(c.Locale(), a.host, a.lanIP(), bridgenet.DefaultPort), s.Palette.TextMuted)
			groupSpacer()
			groupHeader("Destinations", nil)
			a.folderGroup()
		})
	})
}

// printersToolbar holds the search field, the virtual-printer filter and
// the rescan button. Ctrl+F moves the keyboard to the search field.
func (a *bridgeApp) printersToolbar() {
	c := ui.Current()
	ui.Shortcut(ui.Cmd, ui.KeyF, func() {
		if a.printerSearch != nil {
			a.printerSearch.Focus()
			a.printerSearch.SetTextSelection(0, len([]rune(a.querySignal().Peek())))
		}
	})
	query := a.querySignal()
	a.printerSearch = ui.SearchField(query).Placeholder(localize(c.Locale(), searchPlaceholder)).OnChange(func() {
		a.printerQuery = query.Peek()
	})
	a.printerSearch.Key("printer-search").Label(localize(c.Locale(), "Find a printer")).
		Tooltip(localize(c.Locale(), searchTip)).KeyShortcuts(ui.Cmd, ui.KeyF).Style(s.Grow(1))
	showVirtual := a.showVirtualSignal()
	ui.Checkbox(showVirtual, localize(c.Locale(), "Show virtual printers")).Key("show-virtual-printers").Style(s.MinHeight(minControlHeight)).
		Tooltip(localize(c.Locale(), "Include software printers such as Microsoft Print to PDF")).OnChange(func() {
		a.cfg.ShowVirtualPrinters = showVirtual.Peek()
		a.syncTray()
	})
	// Only the scan button remakes when a resize crosses the wide
	// threshold, so the search field keeps focus and caret.
	ui.DynamicOn(func() bool {
		return c.Size().Get().Width >= widePrintersWidth
	}, func(wide bool) {
		a.scanButton(wide)
	})
}

// printerGroup is the "Printers" list: one row per printer matching the
// search, or a message explaining why there are none.
func (a *bridgeApp) printerGroup() {
	c := ui.Current()
	shown, visible := a.filterPrinters()
	groupHeader("Printers", func() {
		ui.Row().Style(s.Gap(sectionGap)).Children(func() {
			a.scanStatusCaption()
			captionText(localizedSharedSummary(c.Locale(), a.sharedListedCount(), visible), s.Palette.TextMuted).Style(s.SingleLine(true), s.NoShrink(true))
		})
	})
	var rows []func()
	for _, p := range shown {
		rows = append(rows, func() { a.printerRow(p) })
	}
	if len(rows) == 0 {
		msg := emptyPrintersMessage(visible)
		rows = append(rows, func() {
			translatedText(msg).Style(s.TextColor(s.Palette.TextMuted), s.Padding(rowPaddingH))
		})
	}
	listGroup(rows...)
}

// printerRowNote combines the row's optional extra lines — the ink strip
// and the compatibility warning — into the one note slot the row has.
func (a *bridgeApp) printerRowNote(p *core.PrinterInfo) func() {
	strip := a.supplyStripNote(p)
	compat := a.compatibilityNote(p)
	switch {
	case strip == nil:
		return compat
	case compat == nil:
		return strip
	default:
		return func() {
			strip()
			compat()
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
func (a *bridgeApp) printerRow(p *core.PrinterInfo) {
	c := ui.Current()
	detail, detailColor := a.printerDetail(c.Locale(), currentTheme(), p)
	ui.Column().Key(p.WindowsName).Children(func() {
		listRowWithNote(func() { printerTile(p) }, func() { printerTitle(p) }, detail, detailColor, a.printerRowNote(p), func() {
			a.printerStatusCell(p)
			infoButton("Name and location for "+p.WindowsName, "Name and location", func() {
				a.openPrinterSheet(p)
			})
			boolSwitch(&p.Enabled, localize(c.Locale(), "Share ")+p.WindowsName, func() {
				a.printersChanged()
				a.refresh()
			})
		})
	})
}

// printerStatusCell shows the printer's cached condition as symbol and
// label, or the symbol alone in a compact window. It never queries the
// backend: the status monitor refreshes the cache off the UI thread.
func (a *bridgeApp) printerStatusCell(p *core.PrinterInfo) {
	c := ui.Current()
	cond, _ := a.printerStatus.Condition(p.WindowsName)
	view := describeCondition(cond)
	// The cell remakes alone when a resize crosses the wide
	// threshold, gaining or dropping its label.
	ui.DynamicOn(func() bool {
		return c.Size().Get().Width >= widePrintersWidth
	}, func(wide bool) {
		cellWidth := float32(printerStatusCompactWidth)
		if wide {
			cellWidth = printerStatusWideWidth
		}
		ui.Row().Style(s.Gap(statusCellGap), s.Width(cellWidth), s.NoShrink(true)).Children(func() {
			ui.Icon(conditionSymbol(view.icon)).Style(s.FontSize(printerStatusIconSize), s.TextColor(levelColor(currentTheme(), view.level)))
			if wide {
				translatedText(view.label).Style(s.SingleLine(true), s.MinWidth(0))
			}
		}).Label(localize(c.Locale(), "Status") + " of " + p.WindowsName + ": " + localize(c.Locale(), view.label)).
			Tooltip(localize(c.Locale(), view.tip))
	})
}

// printerTitle is the printer's Windows name, badged when it is virtual.
func printerTitle(p *core.PrinterInfo) {
	c := ui.Current()
	ui.Row().Style(s.Gap(controlGap)).Children(func() {
		ui.Text(p.WindowsName).Style(s.FontWeight(s.Bold), s.SingleLine(true), s.MinWidth(0))
		if p.IsVirtual {
			ui.Badge(localize(c.Locale(), "Virtual")).Tooltip(localize(c.Locale(), "A software printer (for example PDF), not a physical one"))
		}
	})
}

// printerDetail is the secondary line of a printer row and its color: how
// the printer appears on devices, or a warning for a hidden shared one.
func (a *bridgeApp) printerDetail(locale string, t *ui.Theme, p *core.PrinterInfo) (string, s.Color) {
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
func (a *bridgeApp) folderGroup() {
	listGroup(func() { a.folderSwitchRow() }, func() { a.folderChooserRow() })

	if !filepath.IsAbs(a.cfg.FolderPath) {
		groupFooter("Choose a folder to enable sharing.", s.Palette.TextMuted)
	}
	groupFooter(folderBehaviorCaption, s.Palette.TextMuted)
}

// folderSwitchRow is the Print to Folder row with its share switch.
func (a *bridgeApp) folderSwitchRow() {
	c := ui.Current()
	_, available := a.folderPrinter()
	detail, detailColor := localize(c.Locale(), "Save print jobs as PDF files on this PC."), s.Palette.TextMuted
	if a.cfg.FolderEnabled && !available {
		detail, detailColor = localize(c.Locale(), "Needs setup"), s.Palette.Warning
	}
	listRow(func() { iconTile(folderIcon, tileOrange) },
		func() { translatedText("Print to Folder").Style(s.FontWeight(s.Bold), s.SingleLine(true)) }, detail, detailColor, func() {
			disabled := !a.cfg.FolderEnabled && !filepath.IsAbs(a.cfg.FolderPath)
			boolSwitch(&a.cfg.FolderEnabled, localize(c.Locale(), "Share Print to Folder"), func() {
				a.folderSettingsChanged()
				a.refresh()
			}).Key("share-print-to-folder").Disabled(disabled)
		})
}

// folderChooserRow shows the chosen folder, aligned under the row titles,
// with the button that picks another one.
func (a *bridgeApp) folderChooserRow() {
	c := ui.Current()
	ui.Row().Style(s.Gap(rowGap), s.Padding(rowPaddingV, rowPaddingH, rowPaddingV, rowPaddingH+tileSize+rowGap), s.MinHeight(settingRowMinHeight)).Children(func() {
		translatedText("Folder").Style(s.SingleLine(true))
		path := a.cfg.FolderPath
		if path == "" {
			path = localize(c.Locale(), "None selected")
		}
		ui.Text(path).Style(s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0), s.SingleLine(true), s.TextAlign(s.End))
		ui.Button(localize(c.Locale(), "Choose Folder…")).OnClick(func() {
			a.chooseFolder()
		})
	})
}
