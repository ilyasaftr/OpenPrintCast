package main

import (
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// jobsRefreshInterval matches the Rust shell's 2 s Jobs poll: the Jobs
// page re-reads the shared JobLog on every frame it schedules.
const jobsRefreshInterval = 2 * time.Second

// clearFinishedTip explains what Clear Finished removes.
const clearFinishedTip = "Remove completed, failed and cancelled jobs from this list"

// Jobs table titles double as column keys for the cell renderer.
const (
	colReceived = "Received"
	colDocument = "Document"
	colUser     = "User"
	colPrinter  = "Printer"
	colPages    = "Pages"
	colStatus   = "Status"
	colDetails  = "Details"
)

// Jobs table metrics: from wideJobsWidth the table also shows User and
// Pages and gives Printer more room.
const (
	wideJobsWidth         = 840 // the wide columns leave Document about 100 wide here
	jobsRowHeight         = 36
	jobReceivedWidth      = 172 // fits "Yesterday, 12:38 AM" and its longer German and Indonesian forms
	jobReceivedNarrow     = 152 // fits the widest narrow-layout date, "2025年10月22日", with room for wider CJK fallback fonts
	jobUserWidth          = 80
	jobPrinterWidth       = 190
	jobPrinterWideWidth   = 150
	jobPagesWidth         = 72
	jobStatusWidth        = 148
	jobDetailsWidth       = 88
	jobStatusIconSize     = 16
	clearFinishedIconSize = 16
)

// statusColor is the tint of a job's status symbol; the label next to it
// always carries the meaning, so color is never the only signal.
func statusColor(t *ui.Theme, s core.JobStatus) style.Color {
	if s == core.JobPrinting {
		return accentForeground(t)
	}
	_, lvl := jobStatus(s)
	return levelColor(t, lvl)
}

// viewJobs shows the shared job history newest first in a virtualized
// table inside a rounded container. A timer re-reads the shared JobLog
// into the table's items signal every jobsRefreshInterval, so rows
// update in place; the surrounding chrome remakes only when the page
// flips between empty and non-empty, Clear Finished becomes available,
// or the window crosses the wide-layout width. Status pairs a symbol
// with its label.
func (a *bridgeApp) viewJobs() {
	c := ui.Current()
	a.armJobsTimer()
	// Re-read the log when the page is made and at each body remake;
	// between remakes the timer keeps the signal fresh.
	ui.Watch(a.revision().Get, func(int, int) {
		a.jobsSignal().Set(newestFirst(a.shared.Jobs.List()))
	})
	type jobsKey struct {
		empty, finished, compact bool
		// day is the calendar date the Received labels are relative
		// to. The timer sets the items signal every refresh, which
		// reruns this key; when the date rolls over the key changes
		// and the table remakes with fresh times, so yesterday's
		// jobs stop reading as today's.
		day string
	}
	ui.DynamicOn(func() jobsKey {
		current := a.jobsSignal().Get()
		return jobsKey{len(current) == 0, hasFinishedJobs(current), c.Size().Get().Width < wideJobsWidth,
			a.currentTime().Format("2006-01-02")}
	}, func(key jobsKey) {
		current := a.jobsSignal().Peek()
		a.jobsToolbar(current)
		if key.empty {
			a.jobsEmptyState()
			return
		}
		a.jobsTable(key.compact)
	})
}

// armJobsTimer keeps the Jobs items signal fresh. It is armed once; the
// wake reschedules itself, so leaving the page does not stack timers and
// returning finds current rows.
func (a *bridgeApp) armJobsTimer() {
	if a.jobsWakeCancel != nil {
		return
	}
	var tick func()
	tick = func() {
		a.jobsSignal().Set(newestFirst(a.shared.Jobs.List()))
		a.jobsWakeCancel = ui.Current().After(jobsRefreshInterval, tick)
	}
	a.jobsWakeCancel = ui.Current().After(jobsRefreshInterval, tick)
}

// jobsToolbar holds the page caption and the Clear Finished action.
func (a *bridgeApp) jobsToolbar(jobs []core.JobEntry) {
	c := ui.Current()
	ui.Row().Style(style.Gap(controlGap)).Children(func() {
		translatedText("Latest jobs from your devices, newest first.").Style(style.TextColor(style.Palette.TextMuted), style.Grow(1), style.MinWidth(0), style.SingleLine(true))
		ui.Button("").Label(localize(c.Locale(), "Clear Finished")).Tooltip(localize(c.Locale(), clearFinishedTip)).Disabled(!hasFinishedJobs(jobs)).Children(func() {
			ui.Icon(trashIcon).Style(style.FontSize(clearFinishedIconSize))
			translatedText("Clear Finished").Style(style.SingleLine(true))
		}).OnClick(func() {
			a.clearFinishedWithUndo()
		})
	})
}

// jobsEmptyState explains the empty history and offers a way back to the
// printers page.
func (a *bridgeApp) jobsEmptyState() {
	c := ui.Current()
	emptyState(printerIcon, "No Print Jobs",
		"When someone prints to a shared printer from an iPhone, iPad, Mac or Android device, the job shows up here.", func() {
			ui.Button(localize(c.Locale(), "Show Printers")).OnClick(func() {
				a.setTab(tabPrinters)
			})
		})
}

// jobsTable renders the job history inside a rounded, clipped container.
// Items come from the signal the timer refreshes; rows are keyed by job
// ID, so a status change remakes only that row.
func (a *bridgeApp) jobsTable(compact bool) {
	c := ui.Current()
	width := float32(wideJobsWidth)
	if compact {
		width = wideJobsWidth - 1
	}
	cols := jobColumns(width)
	keys := make([]string, len(cols))
	for i := range cols {
		keys[i] = cols[i].Title
		cols[i].Title = localize(c.Locale(), cols[i].Title)
	}
	times := jobTimes{now: a.currentTime(), dates: newCLDRDates(c.Locale(), c.Region().Peek()), layouts: fullTimeLayouts}
	rowHeight := float32(jobsRowHeight)
	if compact {
		rowHeight = 0 // rows with a reason under their status are taller
		times.layouts = compactTimeLayouts
	}
	ui.Column().Style(style.Grow(1), style.Radius(groupRadius), style.BorderWidth(hairline), style.BorderColor(style.Palette.Border), style.Overflow(style.Clip)).Children(func() {
		ui.Table(a.jobsSignal(), func(job core.JobEntry) string { return job.ID }, cols, func(job core.JobEntry, col int) {
			a.jobCell(job, keys[col], compact, times)
		}).RowHeight(rowHeight).Style(style.Grow(1))
	})
}

// currentTime is the moment the Jobs table dates its rows against.
func (a *bridgeApp) currentTime() time.Time {
	if a.clock != nil {
		return a.clock()
	}
	return time.Now()
}

// jobColumns is the column set for the given window width: the narrow
// layout drops User and Pages so Status always stays visible.
func jobColumns(width float32) []ui.TableColumn {
	if width < wideJobsWidth {
		return []ui.TableColumn{
			{Title: colReceived, Width: jobReceivedNarrow}, {Title: colDocument},
			{Title: colPrinter, Width: jobPrinterWidth}, {Title: colStatus, Width: jobStatusWidth},
		}
	}
	return []ui.TableColumn{
		{Title: colReceived, Width: jobReceivedWidth}, {Title: colDocument}, {Title: colUser, Width: jobUserWidth},
		{Title: colPrinter, Width: jobPrinterWideWidth}, {Title: colPages, Width: jobPagesWidth, Align: style.End},
		{Title: colStatus, Width: jobStatusWidth}, {Title: colDetails, Width: jobDetailsWidth},
	}
}

// jobCell renders one cell of the jobs table for the named column; compact
// is the narrow layout, which has no Details column.
func (a *bridgeApp) jobCell(job core.JobEntry, column string, compact bool, times jobTimes) {
	c := ui.Current()
	switch column {
	case colReceived:
		fullTextOf(ui.Text(times.label(job.CreatedAt)), times.detail(job.CreatedAt))
	case colDocument:
		fullText(jobDocument(job.Filename))
	case colUser:
		fullText(job.User)
	case colPrinter:
		label := printerLabel(a.printers, job.PrinterID)
		if job.PrinterID == folderPrinterID {
			label = localize(c.Locale(), label)
		}
		fullText(label)
	case colPages:
		translatedText(jobPages(job.Pages)).Style(style.SingleLine(true))
	case colStatus:
		a.jobStatusCell(job, compact)
	case colDetails:
		jobDetailsCell(job.Reason)
	}
}

// fullText is a single-line cell whose tooltip shows the whole text, for
// when the column is too narrow to.
func fullText(text string) {
	fullTextOf(ui.Text(text), text)
}

// fullTextOf makes text single-line with the whole of it as its tooltip.
func fullTextOf(text ui.Element, whole string) {
	text.Style(style.SingleLine(true)).Tooltip(whole)
}

// showsReasonInline reports whether a job's reason goes under its status:
// in the narrow layout, which has no Details column, failed and live queue
// status details would otherwise show only as a tooltip.
func showsReasonInline(compact bool, job core.JobEntry) bool {
	return compact && (job.Status == core.JobFailed || job.Status == core.JobPrinting) && strings.TrimSpace(job.Reason) != ""
}

// jobStatusCell pairs the status symbol with its label, and offers Cancel
// while the job is still in flight. A reason shown inline sits under them.
func (a *bridgeApp) jobStatusCell(job core.JobEntry, compact bool) {
	c := ui.Current()
	inline := showsReasonInline(compact, job)
	ui.Column().Style(style.Gap(captionTextGap)).Children(func() {
		ui.Row().Style(style.Gap(statusCellGap)).Children(func() {
			jobStatusLabel(job, !inline)
			if jobInFlight(job.Status) {
				iconButton(closeIcon, "Cancel job "+jobDocument(job.Filename), "Cancel this job", func() {
					c.Toast(localizedJobToast(c.Locale(), a.cancelJob(job)))
					a.jobsSignal().Set(newestFirst(a.shared.Jobs.List()))
				})
			}
		})
		if inline {
			fullTextOf(captionText(job.Reason, style.Palette.TextMuted), job.Reason)
		}
	})
}

// jobStatusLabel is the status symbol and label; the job's reason, when it
// has one and tip is set, is the tooltip (the label names the element for
// assistive technology, which reads the tooltip as its description). tip is
// off when the reason is already shown as text beside it.
func jobStatusLabel(job core.JobEntry, tip bool) {
	label, _ := jobStatus(job.Status)
	row := ui.Row().Style(style.Gap(statusCellGap), style.NoShrink(true)).Children(func() {
		ui.Icon(jobStatusIcon(job.Status)).Style(style.FontSize(jobStatusIconSize), style.TextColor(statusColor(currentTheme(), job.Status)))
		translatedText(label).Style(style.SingleLine(true))
	})
	if tip && job.Reason != "" {
		row.Label(label).Tooltip(job.Reason)
	}
}

// jobDetailsCell is the muted failure or cancel reason, truncated to the
// column with the full text as its tooltip.
func jobDetailsCell(reason string) {
	text := translatedText(jobDetails(reason)).Style(style.TextColor(style.Palette.TextMuted), style.SingleLine(true))
	if reason != "" {
		text.Tooltip(reason)
	}
}

// printerLabel resolves a job's printer id to its display name, falling
// back to the raw id for printers that have since disappeared.
func printerLabel(printers []core.PrinterInfo, id string) string {
	if id == folderPrinterID {
		return "Print to Folder"
	}
	for _, p := range printers {
		if p.ID == id {
			return p.DisplayName()
		}
	}
	return id
}
