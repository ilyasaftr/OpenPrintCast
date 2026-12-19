package main

import (
	"sync/atomic"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// Wording of the job-failure notice. The constant ID makes a new failure
// replace one still shown, which also collapses bursts into one notice.
const (
	jobFailureNoticeID  = "job-failed"
	jobFailureTitle     = "Print job failed"
	unnamedDocument     = "A document"
	unknownFailureCause = "Something went wrong."
)

// printerNamer resolves a printer id to its record; *SharedState does.
type printerNamer interface {
	PrinterByID(id string) (core.PrinterInfo, bool)
}

// pausedChecker reports whether sharing is paused; *SharedState does.
type pausedChecker interface {
	IsPaused() bool
}

// jobFailureAnnouncer decides whether a finished job deserves a
// notification and words it. OnJob runs on the server goroutine, so the
// enabled flag is atomic and nothing UI-owned is read.
type jobFailureAnnouncer struct {
	notifier notifier
	printers printerNamer
	paused   pausedChecker
	enabled  atomic.Bool
	locale   func() string
}

// newJobFailureAnnouncer builds an announcer that starts with the given
// enabled state.
func newJobFailureAnnouncer(n notifier, printers printerNamer, paused pausedChecker, enabled bool, locale ...func() string) *jobFailureAnnouncer {
	a := &jobFailureAnnouncer{notifier: n, printers: printers, paused: paused, locale: func() string { return "en" }}
	if len(locale) > 0 && locale[0] != nil {
		a.locale = locale[0]
	}
	a.enabled.Store(enabled)
	return a
}

// SetEnabled turns failure notifications on or off.
func (a *jobFailureAnnouncer) SetEnabled(enabled bool) { a.enabled.Store(enabled) }

// OnJob is the JobLog observer: it notifies only for failed jobs, only
// when enabled, and not for pause rejections (they are expected). The
// job's own reason identifies a pause rejection even when this tray's
// paused flag has not caught up with a pause made elsewhere yet; the
// flag covers rejections recorded without that reason.
func (a *jobFailureAnnouncer) OnJob(job core.JobEntry) {
	if job.Status != core.JobFailed || !a.enabled.Load() ||
		job.Reason == core.ReasonSharingPaused || a.paused.IsPaused() {
		return
	}
	locale := a.locale()
	a.notifier.Notify(userNotice{
		ID:    jobFailureNoticeID,
		Title: localize(locale, jobFailureTitle),
		Body:  a.failureBody(locale, job),
	})
}

// failureBody reads "<document> on <printer>: <reason>".
func (a *jobFailureAnnouncer) failureBody(locale string, job core.JobEntry) string {
	return localizeFormat(locale, "%s on %s: %s",
		orDefault(job.Filename, localize(locale, unnamedDocument)),
		a.printerLabel(job.PrinterID),
		orDefault(job.Reason, localize(locale, unknownFailureCause)))
}

// printerLabel is the printer's display name, or the raw id when unknown.
func (a *jobFailureAnnouncer) printerLabel(id string) string {
	if p, ok := a.printers.PrinterByID(id); ok {
		return p.DisplayName()
	}
	return id
}

// orDefault returns value, or fallback when value is empty.
func orDefault(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
