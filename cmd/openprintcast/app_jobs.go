package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// Undo of Clear Finished: the Undo button lives as long as the toast.
const (
	clearUndoWindow = 8 * time.Second
	clearUndoLabel  = "Undo"
)

// jobCanceler stops an in-flight job by its job-log id; it reports whether
// a running job was actually cancelled. The IPC canceler implements it.
type jobCanceler interface {
	CancelJob(id string) bool
}

// cancelJob asks the canceler to stop the job and returns the message to
// tell the user what happened.
func (a *bridgeApp) cancelJob(entry core.JobEntry) string {
	if a.canceler != nil && a.canceler.CancelJob(entry.ID) {
		a.markMutationAcked()
		return fmt.Sprintf("Cancelling “%s”…", jobDocument(entry.Filename))
	}
	return "This job can no longer be cancelled"
}

// clearFinishedJobs asks the engine to drop the finished jobs and,
// only once it confirms, removes exactly the jobs in its receipt from
// the local mirror. The receipt is authoritative: it includes jobs
// that finished after the tray's last snapshot, and it carries each
// job's original predecessor so Undo restores the original order. An
// RPC rejection (unauthorized, transport) changes nothing locally and
// is returned as the failure it is; a history_error in a successful
// reply is the partial failure — the jobs cleared, the saved history
// could not be erased.
func (a *bridgeApp) clearFinishedJobs() (core.ClearedJobs, error) {
	var result struct {
		Jobs         []core.ClearedJob `json:"jobs"`
		HistoryError string            `json:"history_error"`
	}
	if err := a.client.Call("jobs.clear_finished", nil, &result); err != nil {
		return core.ClearedJobs{}, err
	}
	a.markMutationAcked()
	cleared := core.ClearedJobsFromItems(result.Jobs)
	ids := make(map[string]bool, cleared.Len())
	for _, item := range result.Jobs {
		ids[item.Entry.ID] = true
	}
	a.shared.Jobs.RemoveIDs(ids)
	if result.HistoryError != "" {
		return cleared, partialHistoryError{msg: result.HistoryError}
	}
	return cleared, nil
}

// partialHistoryError is a history-file failure inside an otherwise
// successful clear: the jobs are gone, the saved history is not. It is
// told apart from an RPC rejection, where nothing cleared at all.
type partialHistoryError struct{ msg string }

func (e partialHistoryError) Error() string { return e.msg }

// clearedMessage tells the user what Clear Finished did: the page
// clears once the engine confirms, and a history file that could not
// be erased is named.
func clearedMessage(removed int, err error) string {
	msg := "Cleared " + plural(removed, "finished job")
	if err != nil {
		msg += ", but couldn't erase the saved history"
	}
	return msg
}

// clearFailedMessage tells the user Clear Finished did not happen, and
// why: an authorization rejection is not a history-file failure.
func clearFailedMessage(err error) string {
	var ipcErr *ipcError
	if errors.As(err, &ipcErr) && ipcErr.Code == "unauthorized" {
		return "Clearing finished jobs needs administrator rights. Run OpenPrintCast as administrator."
	}
	return "Couldn't clear the finished jobs. They are still listed."
}

// clearFinishedWithUndo is the Clear Finished command: it clears, then
// tells the user what happened in a toast that offers Undo for a short
// while. Nothing to undo (no job was cleared) gets a plain toast, and
// a rejected clear says so instead of claiming success.
func (a *bridgeApp) clearFinishedWithUndo(c *ui.Context) {
	cleared, err := a.clearFinishedJobs()
	var partial partialHistoryError
	if err != nil && !errors.As(err, &partial) {
		// The engine did not clear anything.
		componentLogger(componentHistory).Warn("clear finished jobs failed", "err", err)
		msg := localizedJobToast(c.Locale(), clearFailedMessage(err))
		c.AddToast(ui.Toast{ID: msg, Title: msg, Type: "error", Timeout: errorNoticeTimeout})
		a.requestServiceRefresh()
		return
	}
	msg := localizedJobToast(c.Locale(), clearedMessage(cleared.Len(), err))
	if cleared.Len() == 0 {
		c.Toast(msg)
		return
	}
	undo := &clearUndo{app: a, cleared: cleared}
	c.AddToast(ui.Toast{
		ID: msg, Title: msg, Timeout: clearUndoWindow,
		Action: clearUndoLabel, OnAction: undo.Undo, OnClose: undo.Expire,
	})
}

// clearUndo is one Clear Finished that can still be undone. Only the UI
// thread touches it: the toast runs both of its callbacks there.
type clearUndo struct {
	app     *bridgeApp
	cleared core.ClearedJobs
	closed  bool
	// retryArmed is set when a rejected Undo offers itself again: the
	// original toast's OnClose (Expire) fires after the action, and
	// must not disarm the retry it just offered.
	retryArmed bool
}

// Expire ends the undo window; it is the toast's OnClose, which also runs
// after Undo itself.
func (u *clearUndo) Expire() { u.closed = true }

// Undo asks the engine to put the cleared jobs back at their original
// positions, and only once it confirms restores them in the local
// mirror. A rejected reinstatement leaves the mirror as the engine has
// it and offers the Undo again, so the user can retry once the cause
// (administrator rights, a stopped service) is fixed. A history file
// that cannot be rewritten still leaves the jobs back, and the user is
// told.
func (u *clearUndo) Undo() {
	if u.closed && !u.retryArmed {
		return
	}
	u.retryArmed = false
	a := u.app
	var result struct {
		Restored     int    `json:"restored"`
		HistoryError string `json:"history_error"`
	}
	err := a.client.Call("jobs.reinstate", map[string]any{"jobs": u.cleared.Items()}, &result)
	if err != nil {
		componentLogger(componentHistory).Warn("could not restore cleared jobs", "err", err)
		u.retryArmed = true
		msg := localizedJobToast(a.currentLocale(), restoreFailedMessage(err))
		a.notices.Post(ui.Toast{
			ID: msg, Title: msg, Type: "error", Timeout: clearUndoWindow,
			Action: clearUndoLabel, OnAction: u.Undo, OnClose: u.expireRetry,
		})
		a.requestServiceRefresh()
		return
	}
	u.closed = true
	a.markMutationAcked()
	restored := a.shared.Jobs.Reinstate(u.cleared)
	if restored == 0 {
		// The mirror already held them (a snapshot landed first);
		// the engine's count is what came back.
		restored = result.Restored
	}
	if result.HistoryError != "" {
		historyErr := errors.New(result.HistoryError)
		componentLogger(componentHistory).Warn("could not restore job history", "err", historyErr)
		a.notices.PostError(localizedJobToast(a.currentLocale(), restoredMessage(restored, historyErr)))
		return
	}
	msg := localizedJobToast(a.currentLocale(), restoredMessage(restored, nil))
	a.notices.Post(ui.Toast{ID: msg, Title: msg})
}

// expireRetry ends the retry offer when its toast closes unused.
func (u *clearUndo) expireRetry() {
	if u.retryArmed {
		u.retryArmed = false
		u.closed = true
	}
}

// restoreFailedMessage tells the user Undo did not happen, and why.
func restoreFailedMessage(err error) string {
	var ipcErr *ipcError
	if errors.As(err, &ipcErr) && ipcErr.Code == "unauthorized" {
		return "Restoring finished jobs needs administrator rights. Run OpenPrintCast as administrator."
	}
	return "Couldn't restore the finished jobs."
}

// restoredMessage tells the user what Undo did: the jobs are back once
// the engine confirms, and a history file that could not be rewritten
// is named.
func restoredMessage(restored int, err error) string {
	msg := "Restored " + plural(restored, "finished job")
	if err != nil {
		msg += ", but couldn't save them to the history file"
	}
	return msg
}
