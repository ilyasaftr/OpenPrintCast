package main

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/jobhistory"
	bridgenet "github.com/ilyasaftr/OpenPrintCast/internal/net"
)

// jobIDs lists the ids of the entries.
func jobIDs(entries []core.JobEntry) []string {
	var out []string
	for _, e := range entries {
		out = append(out, e.ID)
	}
	return out
}

// appWithRealHistory is a test app on the Jobs tab whose log is recorded
// in a real history file holding finished jobs f1 and f2 around a live
// one, p1. It returns the app and the history file's path.
func appWithRealHistory(t *testing.T) (*bridgeApp, string) {
	t.Helper()
	path := writeHistory(t)
	jobs := &core.JobLog{}
	app := newTestApp(t)
	app.shared = bridgenet.NewSharedState(app.printers, jobs)
	fakeEngineOf(app).history = attachJobHistory(jobs, path, true)
	fakeEngineOf(app).jobs = jobs
	app.tab = tabJobs
	jobs.Push(storedJob("f1", "one.pdf", core.JobCompleted))
	jobs.Push(core.JobEntry{ID: "p1", PrinterID: "printer-epson", Filename: "live.pdf", Status: core.JobPrinting})
	jobs.Push(storedJob("f2", "two.pdf", core.JobFailed))
	return app, path
}

// storedIDs reads the ids in the history file.
func storedIDs(t *testing.T, path string) []string {
	t.Helper()
	entries, _, err := jobhistory.Open(path, 0).Load()
	if err != nil {
		t.Fatal(err)
	}
	return jobIDs(entries)
}

func TestUndoClearFinishedRestoresTheListAndTheFile(t *testing.T) {
	app, path := appWithRealHistory(t)
	tt := ui.NewTester(app.view, 860, 620)
	if err := tt.Click("Clear Finished"); err != nil {
		t.Fatal(err)
	}
	if !tt.HasText("Cleared 2 finished jobs") || !tt.HasText(clearUndoLabel) {
		t.Fatalf("no undo offer; texts: %q", tt.Texts())
	}
	if got := jobIDs(app.shared.Jobs.List()); !reflect.DeepEqual(got, []string{"p1"}) || storedIDs(t, path) != nil {
		t.Fatalf("after clearing: list %v, file %v", got, storedIDs(t, path))
	}

	if err := tt.Click(clearUndoLabel); err != nil {
		t.Fatal(err)
	}
	if got := jobIDs(app.shared.Jobs.List()); !reflect.DeepEqual(got, []string{"f1", "p1", "f2"}) {
		t.Fatalf("restored list = %v, want the original order f1 p1 f2", got)
	}
	if got := storedIDs(t, path); !reflect.DeepEqual(got, []string{"f1", "f2"}) {
		t.Fatalf("restored file = %v, want [f1 f2]", got)
	}
	if !tt.HasText("Restored 2 finished jobs") || !tt.HasText("one.pdf") || tt.HasText(clearUndoLabel) {
		t.Fatalf("after Undo: %q", tt.Texts())
	}
	snapshot(t, tt, "jobs-undo-restored")
}

func TestUndoIsNotPossibleAfterTheToastExpires(t *testing.T) {
	app, path := appWithRealHistory(t)
	tt := ui.NewTester(app.view, 860, 620)
	if err := tt.Click("Clear Finished"); err != nil {
		t.Fatal(err)
	}
	tt.Advance(clearUndoWindow + time.Second)
	if tt.HasText(clearUndoLabel) || tt.HasText("Cleared 2 finished jobs") {
		t.Fatalf("the toast outlived its window: %q", tt.Texts())
	}
	if len(app.shared.Jobs.List()) != 1 || storedIDs(t, path) != nil {
		t.Fatal("clearing was undone without anyone asking")
	}
}

func TestClearUndoIsIdempotentAndEndsWithItsWindow(t *testing.T) {
	app, path := appWithRealHistory(t)
	cleared, err := app.clearFinishedJobs()
	if err != nil || cleared.Len() != 2 {
		t.Fatalf("cleared %d, err %v", cleared.Len(), err)
	}
	undo := &clearUndo{app: app, cleared: cleared}
	undo.Undo()
	undo.Undo()
	if got := jobIDs(app.shared.Jobs.List()); !reflect.DeepEqual(got, []string{"f1", "p1", "f2"}) {
		t.Fatalf("list after two Undos = %v", got)
	}
	if got := storedIDs(t, path); !reflect.DeepEqual(got, []string{"f1", "f2"}) {
		t.Fatalf("file after two Undos = %v", got)
	}
	if got := app.notices.Drain(); len(got) != 1 {
		t.Fatalf("%d notices after two Undos, want one", len(got))
	}

	again, _ := app.clearFinishedJobs()
	expired := &clearUndo{app: app, cleared: again}
	expired.Expire()
	expired.Undo()
	if got := jobIDs(app.shared.Jobs.List()); !reflect.DeepEqual(got, []string{"p1"}) {
		t.Fatalf("an expired Undo restored %v", got)
	}
}

func TestUndoKeepsJobsFinishedMeanwhileInOrderInTheFile(t *testing.T) {
	app, path := appWithRealHistory(t)
	cleared, _ := app.clearFinishedJobs()
	app.shared.Jobs.Push(storedJob("f3", "three.pdf", core.JobCompleted)) // recorded after the clear
	(&clearUndo{app: app, cleared: cleared}).Undo()
	if got := storedIDs(t, path); !reflect.DeepEqual(got, []string{"f1", "f2", "f3"}) {
		t.Fatalf("file = %v, want the restored jobs before the newer one", got)
	}
}

func TestUndoSaysWhenTheHistoryFileCannotBeRewritten(t *testing.T) {
	store := &fakeHistoryStore{restoreErr: errors.New("access denied")}
	app := appWithHistory(t, newHistoryRecorder(store, true))
	finishJob(app.shared.Jobs, "a")
	app.tab = tabJobs
	logged := captureLogs(t)
	tt := ui.NewTester(app.view, 860, 620)
	if err := tt.Click("Clear Finished"); err != nil {
		t.Fatal(err)
	}
	if err := tt.Click(clearUndoLabel); err != nil {
		t.Fatal(err)
	}
	if got := jobIDs(app.shared.Jobs.List()); !reflect.DeepEqual(got, []string{"a"}) {
		t.Fatalf("the job is not back on the page: %v", got)
	}
	if !tt.HasText("Restored 1 finished job, but couldn't save them to the history file") {
		t.Fatalf("the failure was not reported; texts: %q", tt.Texts())
	}
	if want := `msg="could not restore job history"`; !strings.Contains(logged.String(), want) {
		t.Fatalf("log missing %q; got %q", want, logged.String())
	}
}

func TestUndoLeavesTheFileAloneWhenHistoryIsOff(t *testing.T) {
	store := &fakeHistoryStore{}
	app := appWithHistory(t, newHistoryRecorder(store, false))
	finishJob(app.shared.Jobs, "a")
	cleared, _ := app.clearFinishedJobs()
	(&clearUndo{app: app, cleared: cleared}).Undo()
	if len(app.shared.Jobs.List()) != 1 || len(store.restores()) != 0 {
		t.Fatalf("list %v, restores %v; want the job back on the page and no file write", app.shared.Jobs.List(), store.restores())
	}
	if got := app.notices.Drain(); len(got) != 1 || got[0].Type == "error" {
		t.Fatalf("notices = %+v, want one plain confirmation", got)
	}
}

func TestRestoredMessage(t *testing.T) {
	if got := restoredMessage(5, nil); got != "Restored 5 finished jobs" {
		t.Fatalf("got %q", got)
	}
	if got := restoredMessage(1, errors.New("x")); got != "Restored 1 finished job, but couldn't save them to the history file" {
		t.Fatalf("got %q", got)
	}
}

// An unauthorized Clear Finished must not claim success or drop rows:
// the rejection is reported as what it is and the list stays.
func TestClearFinishedUnauthorizedKeepsRowsAndSaysSo(t *testing.T) {
	app := newTestApp(t)
	app.tab = tabJobs
	fakeEngineOf(app).err = &ipcError{Code: "unauthorized", Message: "needs admin"}
	tt := ui.NewTester(app.view, 860, 620)
	if err := tt.Click("Clear Finished"); err != nil {
		t.Fatal(err)
	}
	if len(app.shared.Jobs.List()) != 2 {
		t.Fatalf("rows dropped on a rejected clear: %v", jobIDs(app.shared.Jobs.List()))
	}
	if !tt.HasText("Clearing finished jobs needs administrator rights. Run OpenPrintCast as administrator.") {
		t.Fatalf("rejection not reported honestly; texts: %q", tt.Texts())
	}
	if tt.HasText("Cleared 2 finished jobs") || tt.HasText(clearUndoLabel) {
		t.Fatalf("rejected clear claimed success; texts: %q", tt.Texts())
	}
}

// The Undo receipt comes from the engine, including a job that
// finished after the tray's last snapshot: the count and the restored
// set are the engine's, not the stale mirror's.
func TestClearReceiptIncludesJobsFinishedSinceSnapshot(t *testing.T) {
	app := newTestApp(t)
	// The engine's log has a third finished job the mirror never saw.
	engineJobs := &core.JobLog{}
	for _, e := range app.shared.Jobs.List() {
		engineJobs.Push(e)
	}
	engineJobs.Push(storedJob("late", "late.pdf", core.JobCompleted))
	fakeEngineOf(app).jobs = engineJobs

	cleared, err := app.clearFinishedJobs()
	if err != nil || cleared.Len() != 3 {
		t.Fatalf("cleared %d, err %v; want the engine's 3", cleared.Len(), err)
	}
	if len(app.shared.Jobs.List()) != 0 {
		t.Fatalf("mirror kept cleared rows: %v", jobIDs(app.shared.Jobs.List()))
	}
	(&clearUndo{app: app, cleared: cleared}).Undo()
	if got := jobIDs(app.shared.Jobs.List()); len(got) != 3 {
		t.Fatalf("restored mirror = %v, want all 3 back", got)
	}
}

// A rejected Undo keeps the mirror as the engine has it and offers
// the Undo again, so it can be retried once the cause is fixed.
func TestUndoRejectionOffersRetry(t *testing.T) {
	app, _ := appWithRealHistory(t)
	cleared, err := app.clearFinishedJobs()
	if err != nil || cleared.Len() != 2 {
		t.Fatalf("cleared %d, err %v", cleared.Len(), err)
	}
	undo := &clearUndo{app: app, cleared: cleared}
	fakeEngineOf(app).err = &ipcError{Code: "unauthorized", Message: "needs admin"}
	undo.Undo()
	if got := jobIDs(app.shared.Jobs.List()); len(got) != 1 || got[0] != "p1" {
		t.Fatalf("mirror changed on a rejected Undo: %v", got)
	}
	notices := app.notices.Drain()
	if len(notices) != 1 || notices[0].Action != clearUndoLabel || notices[0].OnAction == nil {
		t.Fatalf("notices = %+v, want one retryable Undo offer", notices)
	}
	if !strings.Contains(notices[0].Title, "administrator rights") {
		t.Fatalf("notice = %q, want the authorization reason", notices[0].Title)
	}
	// The original toast's OnClose fires after its action; it must
	// not disarm the retry.
	undo.Expire()
	// Retry once the cause is fixed: positions are the original ones.
	fakeEngineOf(app).err = nil
	notices[0].OnAction()
	if got := jobIDs(app.shared.Jobs.List()); !reflect.DeepEqual(got, []string{"f1", "p1", "f2"}) {
		t.Fatalf("restored list = %v, want f1 p1 f2", got)
	}
}
