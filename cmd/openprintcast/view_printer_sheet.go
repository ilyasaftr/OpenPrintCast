package main

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

const printerSheetWidth = 460

func (a *bridgeApp) openPrinterSheet(p *core.PrinterInfo) {
	a.editingPrinter = p.WindowsName
	a.draftName, a.draftLocation = p.AirPrintName, p.Location
	a.draftVirtual = p.IsVirtual
	a.sheetTab = 0
	a.draftNameSignal().Set(a.draftName)
	a.draftLocationSignal().Set(a.draftLocation)
	a.draftVirtualSignal().Set(a.draftVirtual)
	a.sheetTabSignal().Set(0)
	a.printerDialogOpen = true
	a.dialogSignal().Set(true)
}

// editedPrinter resolves the printer being edited by its Windows name; it
// returns nil when a rescan has removed it.
func (a *bridgeApp) editedPrinter() *core.PrinterInfo {
	for i := range a.printers {
		if a.printers[i].WindowsName == a.editingPrinter {
			return &a.printers[i]
		}
	}
	return nil
}

// commitPrinterSheet applies the trimmed draft to the edited printer and
// closes the sheet. The printer is resolved at commit time, not captured
// when the dialog opened: a scan finishing while the sheet is open
// replaces a.printers, and writing to the captured pointer would edit a
// detached copy that printersChanged then persists without the edit. A
// printer the rescan removed closes the sheet without committing. A
// printer the draft turns virtual disappears from the list unless
// virtual printers are shown, which a toast explains.
func (a *bridgeApp) commitPrinterSheet() {
	c := ui.Current()
	p := a.editedPrinter()
	if p == nil {
		a.printerDialogOpen = false
		a.dialogSignal().Set(false)
		return
	}
	wasVisible := a.visiblePrinter(*p)
	a.draftName = a.draftNameSignal().Peek()
	a.draftLocation = a.draftLocationSignal().Peek()
	a.draftVirtual = a.draftVirtualSignal().Peek()
	p.AirPrintName = strings.TrimSpace(a.draftName)
	p.Location = strings.TrimSpace(a.draftLocation)
	p.SetVirtualOverride(virtualOverrideFor(a.draftVirtual, p.DetectedVirtual))
	name, nowHidden := p.WindowsName, wasVisible && !a.visiblePrinter(*p)
	a.printerDialogOpen = false
	a.dialogSignal().Set(false)
	orderPrinters(a.printers)
	a.printersChanged()
	a.refresh()
	if nowHidden {
		c.Toast(localizeFormat(c.Locale(), "%s is now hidden. Turn on Show virtual printers to see it.", name))
	}
}

// viewPrinterDialog is the Name and Location sheet. Edits go to a draft:
// Done commits them, while Cancel, Escape and a click outside discard them.
// The dialog content is built when it opens, so handlers resolve the
// printer again at commit time and a revision watch closes the sheet if
// a rescan removes the printer while it is open.
func (a *bridgeApp) viewPrinterDialog() {
	c := ui.Current()
	// Escape and outside clicks close the dialog by writing the signal;
	// keep the readable bool in step.
	ui.Watch(a.dialogSignal().Get, func(open, _ bool) { a.printerDialogOpen = open })
	// A scan finishing replaces a.printers and bumps the revision. If
	// the edited printer is gone, close rather than let Done commit
	// to a detached copy.
	ui.Watch(a.revision().Get, func(int, int) {
		if a.dialogSignal().Peek() && a.editedPrinter() == nil {
			a.printerDialogOpen = false
			a.dialogSignal().Set(false)
		}
	})
	ui.Dialog(a.dialogSignal(), func(panel ui.Element) {
		p := a.editedPrinter()
		if p == nil {
			// A rescan removed the printer; close after this frame,
			// not by writing the signal in the body.
			c.After(0, func() {
				a.printerDialogOpen = false
				a.dialogSignal().Set(false)
			})
			return
		}
		panel.Style(s.Width(printerSheetWidth), s.MaxHeight(s.Percent(92))).Label(localize(c.Locale(), "Name and Location") + " for " + p.WindowsName)
		a.sheetHeader(p)
		ui.Segmented(a.sheetTabSignal(), localize(c.Locale(), "General"), localize(c.Locale(), "Supply Levels")).Key("sheet-tab").Style(s.Margin(sectionGap, 0, controlGap, 0)).OnChange(func() {
			a.sheetTab = a.sheetTabSignal().Peek()
		})
		// The tab content scrolls when the window is too small for it, so
		// the buttons underneath stay reachable on the smallest windows.
		ui.ScrollView().Style(s.Grow(1), s.Shrink(1), s.MinHeight(0)).Children(func() {
			ui.DynamicOn(a.sheetTabSignal().Get, func(tab int) {
				if tab == 0 {
					ui.Column().Key("sheet-general").Style(s.Gap(sectionGap)).Children(func() {
						a.sheetFields(p)
						// The readout remakes on revision bumps
						// (background cache updates refresh), so
						// "Checking…" gives way to the verdict
						// without a tab switch. The draft inputs
						// above stay mounted, so typing is not
						// interrupted. The printer is resolved
						// afresh, as a scan may have replaced it.
						ui.DynamicOn(a.revision().Get, func(int) {
							if current := a.editedPrinter(); current != nil {
								a.sheetCompatibility(current)
							}
						})
					})
				} else {
					ui.Column().Key("sheet-supplies").Style(s.Gap(sectionGap)).Children(func() {
						ui.DynamicOn(a.revision().Get, func(int) {
							if current := a.editedPrinter(); current != nil {
								a.sheetSupplies(current)
							}
						})
					})
				}
			})
		})
		a.sheetButtons(p)
	})
}

// sheetNameError is the current draft name's validation error, read from
// the draft signal so bindings follow typing.
func (a *bridgeApp) sheetNameError() string {
	return validateAirPrintName(strings.TrimSpace(a.draftNameSignal().Get()))
}

// sheetHeader names the printer being edited, next to its tile.
func (a *bridgeApp) sheetHeader(p *core.PrinterInfo) {
	ui.Row().Style(s.Gap(rowGap)).Children(func() {
		printerTile(p)
		ui.Column().Style(s.Gap(captionTextGap), s.Grow(1)).Children(func() {
			translatedText("Name and Location").Style(s.FontSize(titleFontSize), s.FontWeight(s.Bold), s.SingleLine(true))
			ui.Text(p.WindowsName).Style(s.TextColor(s.Palette.TextMuted), s.SingleLine(true))
		})
	})
}

// sheetFields draws the draft inputs and the virtual-printer switch.
// Enter in an input commits, as Done does, while the name is valid.
func (a *bridgeApp) sheetFields(p *core.PrinterInfo) {
	c := ui.Current()
	commit := func() {
		if a.sheetNameError() == "" {
			a.commitPrinterSheet()
		}
	}
	ui.Column().Style(s.Gap(sectionGap)).Children(func() {
		ui.Field(localize(c.Locale(), "Name on devices"), func() {
			ui.TextInput(a.draftNameSignal()).Placeholder(p.WindowsName).OnSubmit(commit).OnChange(func() {
				a.draftName = a.draftNameSignal().Peek()
			}).AutoFocus()
		}).Description(localize(c.Locale(), "Shown on iPhone, iPad, Mac and Android. Leave empty to use the Windows name.")).Error(func() string {
			return localize(c.Locale(), a.sheetNameError())
		})
		ui.Field(localize(c.Locale(), "Location"), func() {
			ui.TextInput(a.draftLocationSignal()).Placeholder(localize(c.Locale(), "For example: Office, 2nd floor")).OnSubmit(commit).OnChange(func() {
				a.draftLocation = a.draftLocationSignal().Peek()
			})
		})
		a.sheetVirtual(p)
	})
}

// sheetButtons draws Cancel and Done. While the name is invalid Done is
// unavailable but stays reachable by keyboard and screen reader, which
// hear the reason as its description.
func (a *bridgeApp) sheetButtons(p *core.PrinterInfo) {
	c := ui.Current()
	ui.Row().Style(s.Gap(controlGap), s.Justify(s.End), s.Margin(sheetButtonsTop, 0, 0, 0)).Children(func() {
		ui.Button(localize(c.Locale(), "Cancel")).OnClick(func() {
			a.printerDialogOpen = false
			a.dialogSignal().Set(false)
		})
		ui.PrimaryButton(localize(c.Locale(), "Done")).
			AccessDisabled(func() bool { return a.sheetNameError() != "" }).
			Description(func() string { return a.sheetNameError() }).
			OnClick(func() {
				if a.sheetNameError() == "" {
					a.commitPrinterSheet()
				}
			})
	})
}
