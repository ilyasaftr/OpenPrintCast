package main

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

const printerSheetWidth = 460

// sheetScrollHeight is the tab content's fixed height (shrinking on
// a short window): switching to Supply Levels, or compatibility and
// supply readings arriving, scrolls inside it instead of moving the
// Cancel/Done row or resizing the sheet.
const sheetScrollHeight = 360

func (a *bridgeApp) openPrinterSheet(p *core.PrinterInfo) {
	a.editingPrinter = p.WindowsName
	a.draftName, a.draftLocation = p.AirPrintName, p.Location
	a.draftVirtual = p.IsVirtual
	a.sheetTab = 0
	a.sheetFocusFrames = 2
	a.printerDialogOpen = true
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
// closes the sheet. A printer the draft turns virtual disappears from the
// list unless virtual printers are shown, which a toast explains.
func (a *bridgeApp) commitPrinterSheet(c *ui.Context, p *core.PrinterInfo) {
	wasVisible := a.visiblePrinter(*p)
	p.AirPrintName = strings.TrimSpace(a.draftName)
	p.Location = strings.TrimSpace(a.draftLocation)
	p.SetVirtualOverride(virtualOverrideFor(a.draftVirtual, p.DetectedVirtual))
	name, nowHidden := p.WindowsName, wasVisible && !a.visiblePrinter(*p)
	a.printerDialogOpen = false
	orderPrinters(a.printers)
	a.printersChanged(name)
	if nowHidden {
		c.Toast(localizeFormat(c.Locale(), "%s is now hidden. Turn on Show virtual printers to see it.", name))
	}
}

// viewPrinterDialog is the Name and Location sheet. Edits go to a draft:
// Done commits them, while Cancel, Escape and a click outside discard them.
// The queue is resolved each frame so a rescan cannot leave a stale pointer.
func (a *bridgeApp) viewPrinterDialog(c *ui.Context) {
	if !a.printerDialogOpen {
		return
	}
	p := a.editedPrinter()
	if p == nil {
		a.printerDialogOpen = false
		return
	}
	nameErr := validateAirPrintName(strings.TrimSpace(a.draftName))
	commit := false
	ui.Modal(c, &a.printerDialogOpen, func() {
		a.sheetHeader(c, p)
		ui.Segmented(c.Key("sheet-tab"), &a.sheetTab, localize(c.Locale(), "General"), localize(c.Locale(), "Supply Levels")).Margin(sectionGap, 0, controlGap, 0)
		// The tab content scrolls when the window is too small for it, so
		// the buttons underneath stay reachable on the smallest windows.
		ui.Scroll(c).Height(sheetScrollHeight).Shrink(1).MinHeight(0).Padding(0, scrollbarGutter, 0, 0).Children(func() {
			if a.sheetTab == 0 {
				ui.Column(c.Key("sheet-general")).Gap(sectionGap).Children(func() {
					if a.sheetFields(c, p, nameErr) {
						commit = true
					}
					a.sheetCompatibility(c, p)
				})
			} else {
				ui.Column(c.Key("sheet-supplies")).Gap(sectionGap).Children(func() {
					a.sheetSupplies(c, p)
				})
			}
		})
		if a.sheetButtons(c, nameErr) {
			commit = true
		}
	}).Width(printerSheetWidth).Label(localize(c.Locale(), "Name and Location") + " for " + p.WindowsName)
	if commit {
		a.commitPrinterSheet(c, p)
	}
}

// sheetHeader names the printer being edited, next to its tile.
func (a *bridgeApp) sheetHeader(c *ui.Context, p *core.PrinterInfo) {
	t := c.Theme()
	ui.Row(c).Gap(rowGap).Children(func() {
		printerTile(c, p)
		ui.Column(c).Gap(captionTextGap).Grow(1).Children(func() {
			translatedText(c, "Name and Location").FontSize(titleFontSize).Bold().SingleLine()
			ui.Text(c, p.WindowsName).TextColor(t.TextMuted).SingleLine()
		})
	})
}

// sheetFields draws the draft inputs and the virtual-printer switch, and
// reports whether Enter was pressed in an input with a valid name.
func (a *bridgeApp) sheetFields(c *ui.Context, p *core.PrinterInfo, nameErr string) (submitted bool) {
	ui.Column(c).Gap(sectionGap).Children(func() {
		nameField := ui.Field(c, localize(c.Locale(), "Name on devices"), func() {
			in := ui.TextInput(c, &a.draftName).Placeholder(p.WindowsName)
			// Focus is given one frame after opening, not on the frame the
			// sheet is born: focus that moves on the born frame is what the
			// overlay records as the opener, and closing would try to give
			// it back to the field itself.
			if a.sheetFocusFrames > 0 {
				a.sheetFocusFrames--
				if a.sheetFocusFrames == 0 {
					in.Focus()
				}
			}
			if in.Submitted() && nameErr == "" {
				submitted = true
			}
		})
		// The error takes the description's place, both two caption
		// lines, so a too-long name does not push Location and
		// everything below it down.
		if nameErr != "" {
			nameField.Error(localize(c.Locale(), nameErr))
		} else {
			nameField.Description(localize(c.Locale(), "Shown on iPhone, iPad, Mac and Android. Leave empty to use the Windows name."))
		}
		ui.Field(c, localize(c.Locale(), "Location"), func() {
			in := ui.TextInput(c, &a.draftLocation).Placeholder(localize(c.Locale(), "For example: Office, 2nd floor"))
			if in.Submitted() && nameErr == "" {
				submitted = true
			}
		})
		a.sheetVirtual(c, p)
	})
	return submitted
}

// sheetButtons draws Cancel and Done and reports whether Done was clicked.
// While the name is invalid Done is unavailable but stays reachable by
// keyboard and screen reader, which hear the reason as its description.
func (a *bridgeApp) sheetButtons(c *ui.Context, nameErr string) (done bool) {
	ui.Row(c).Gap(controlGap).Justify(ui.End).Margin(sheetButtonsTop, 0, 0, 0).Children(func() {
		// One width and height for both, primary border or not, so
		// Done becoming unavailable (invalid name) moves nothing.
		width := stableButtonWidth(c, localize(c.Locale(), "Cancel"), localize(c.Locale(), "Done"))
		height := stableButtonHeight(c)
		if ui.Button(c, localize(c.Locale(), "Cancel")).Width(width).Height(height).Clicked() {
			a.printerDialogOpen = false
		}
		button := ui.PrimaryButton(c, localize(c.Locale(), "Done")).Width(width).Height(height).AccessDisabled(nameErr != "")
		if nameErr != "" {
			button.Description(nameErr)
		}
		if button.Clicked() && nameErr == "" {
			done = true
		}
	})
	return done
}
