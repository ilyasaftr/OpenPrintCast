package main

import "errors"

// keepJobHistoryChanged saves the Keep job history switch through the
// service, which stops recording and erases the stored file at once
// when it turns off (turning it on resumes recording; what was erased
// is not recovered). When the stored history could not be erased the
// user is told, since turning the switch off promised that nothing
// stays on disk.
func (a *bridgeApp) keepJobHistoryChanged() {
	a.cfg.ReversePageOrder = a.reversePageOrder
	a.cfg.AutoRotateToFit = a.autoRotateToFit
	a.cfg.MaxRenderDPI = a.maxRenderDPI
	err := a.clientCallErr("config.set", patchFromConfig(a.cfg))
	var ipcErr *ipcError
	if errors.As(err, &ipcErr) && ipcErr.Code == "history_clear_failed" {
		a.notices.PostError(historyEraseFailedText)
	}
	if err := a.store.SaveUIPrefs(a.cfg); err != nil {
		componentLogger(componentConfig).Error("save failed", "action", "save config", "err", err)
		a.notices.PostError(saveFailedNotice)
	}
}
