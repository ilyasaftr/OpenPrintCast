package main

import (
	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// folderPrinter is the Print to Folder destination, present once it is
// shared and a folder is chosen. No Windows printer stands behind it: it
// takes the fixed name core.FolderPrinterName and states its own capabilities.
func (a *bridgeApp) folderPrinter() (core.PrinterInfo, bool) {
	return folderPrinterFor(a.cfg, a.host)
}

func (a *bridgeApp) visiblePrinter(p core.PrinterInfo) bool {
	return !p.IsVirtual || a.cfg.ShowVirtualPrinters || p.Enabled
}
