package main

import ()

// history is the job history, never nil.
func (a *bridgeApp) history() jobHistory {
	if a.jobHistory == nil {
		return nopJobHistory{}
	}
	return a.jobHistory
}

// keepJobHistoryChanged applies the Keep job history switch: turning it
// off stops recording and erases the stored file at once, turning it on
// starts recording (what was erased is not recovered). Then it saves.
// When the stored history could not be erased the user is told, since
// turning the switch off promised that nothing stays on disk.
func (a *bridgeApp) keepJobHistoryChanged() {
	keep := a.cfg.KeepJobHistory
	a.history().SetEnabled(keep)
	if !keep && a.clearStoredHistory("history turned off") != nil {
		a.notices.PostError(historyEraseFailedText)
	}
	a.persistSettings()
}

// clearStoredHistory erases the stored history. A failure is logged under
// reason and returned, so the caller can tell the user.
func (a *bridgeApp) clearStoredHistory(reason string) error {
	err := a.history().Clear()
	if err != nil {
		componentLogger(componentHistory).Warn("could not clear job history", "reason", reason, "err", err)
	}
	return err
}
