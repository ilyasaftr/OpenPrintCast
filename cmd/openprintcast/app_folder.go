package main

import (
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
)

// folderEnabledChanged applies the Print to Folder switch: it saves
// that field, re-publishes the destination and refreshes the tray tip.
func (a *bridgeApp) folderEnabledChanged() {
	a.persistConfigPatch(configPatch{FolderEnabled: &a.cfg.FolderEnabled})
	a.publishPrinters()
	a.syncTray()
}

// folderPathChanged applies a newly chosen folder the same way,
// sending only the path.
func (a *bridgeApp) folderPathChanged() {
	a.persistConfigPatch(configPatch{FolderPath: &a.cfg.FolderPath})
	a.publishPrinters()
	a.syncTray()
}

// chooseFolder lets the user pick the folder for PDFs. The native dialog
// blocks, so it runs off the UI thread and the result is applied back on it.
func (a *bridgeApp) chooseFolder() {
	parent := a.win
	current := a.cfg.FolderPath
	locale := a.currentLocale()
	go func() {
		path, err := pickFolder(parent, current, locale)
		if err != nil {
			mygo.RunOnMain(a.folderDialogFailed)
			return
		}
		if path == "" {
			return
		}
		mygo.RunOnMain(func() {
			a.cfg.FolderPath = path
			a.folderPathChanged()
			a.invalidateWindow()
		})
	}()
}

// folderDialogFailed tells the user the folder picker could not open.
func (a *bridgeApp) folderDialogFailed() {
	a.notices.PostError(folderDialogNotice)
	a.invalidateWindow()
}

// pickFolder shows the folder dialog and returns the chosen folder. The
// path is empty when the user cancelled or the choice is not an existing
// absolute directory (which is reported to the user); err is set when the
// dialog itself failed.
func pickFolder(parent *mygo.Window, current, locale string) (path string, err error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{
		Parent: parent, Title: localize(locale, "Choose a folder for PDFs"), DefaultPath: current, Directory: true,
	})
	if err != nil {
		componentLogger(componentApp).Error("choose folder dialog failed", "err", err)
		return "", err
	}
	if len(paths) == 0 {
		return "", nil
	}
	path = paths[0]
	info, statErr := os.Stat(path)
	if statErr != nil || !info.IsDir() || !filepath.IsAbs(path) {
		mygo.Dialog.Error(localize(locale, "Invalid folder"), localize(locale, "Choose an existing folder with an absolute path."))
		return "", nil
	}
	return path, nil
}
