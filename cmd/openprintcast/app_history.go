package main

import "errors"

// keepJobHistoryChanged saves the Keep job history switch through the
// engine, which stops recording and erases the stored file at once
// when it turns off (turning it on resumes recording; what was erased
// is not recovered). Only that field is sent. When the stored history
// could not be erased the user is told, since turning the switch off
// promised that nothing stays on disk.
func (a *bridgeApp) keepJobHistoryChanged() {
	err := a.clientCallErr("config.set", configPatch{KeepJobHistory: &a.cfg.KeepJobHistory})
	var ipcErr *ipcError
	if errors.As(err, &ipcErr) && ipcErr.Code == "history_clear_failed" {
		a.notices.PostError(historyEraseFailedText)
	}
	if !a.saveUIPrefs("save config") {
		a.notices.PostError(saveFailedNotice)
	}
}
