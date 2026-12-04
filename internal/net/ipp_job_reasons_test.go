package net

import (
	"slices"
	"testing"
)

// reasonsForJob computes the job-state-reasons of one job in the given
// state against a spooler reporting the given driver status.
func reasonsForJob(state, driverState int, driverReasons []string) []string {
	spooler := &fakeSpooler{reportedState: driverState, reportedReasons: driverReasons}
	shared := NewSharedState(nil, nil)
	shared.Spool = spooler
	job := ippJob{state: state}
	return jobStateReasons(job, testPrinter(), shared)
}

// Terminal states keep their fixed RFC 8011 reasons regardless of what the
// driver reports.
func TestJobStateReasonsTerminalStates(t *testing.T) {
	for state, want := range map[int]string{
		jobStateCompleted: "job-completed-successfully",
		jobStateCanceled:  "job-canceled-by-user",
		jobStateAborted:   "aborted-by-system",
		jobStatePending:   "none",
	} {
		got := reasonsForJob(state, printerStateStopped, []string{"media-needed"})
		if len(got) != 1 || got[0] != want {
			t.Errorf("state %d: reasons = %v, want [%s]", state, got, want)
		}
	}
}

// A processing job on a healthy printer has no special reason.
func TestJobStateReasonsProcessingHealthy(t *testing.T) {
	got := reasonsForJob(jobStateProcessing, printerStateIdle, nil)
	if len(got) != 1 || got[0] != "none" {
		t.Fatalf("reasons = %v, want [none]", got)
	}
}

// A processing job on a stopped queue says so: polling clients learn why
// the job cannot advance instead of spinning without explanation.
func TestJobStateReasonsProcessingPrinterStopped(t *testing.T) {
	got := reasonsForJob(jobStateProcessing, printerStateStopped, nil)
	if !slices.Contains(got, "printer-stopped") {
		t.Fatalf("reasons = %v, want printer-stopped", got)
	}
}

// A processing job whose printer needs media reports the RFC job-side
// reason for it.
func TestJobStateReasonsProcessingMediaNeeded(t *testing.T) {
	got := reasonsForJob(jobStateProcessing, printerStateProcessing, []string{"media-needed"})
	if !slices.Contains(got, "resources-are-not-ready") {
		t.Fatalf("reasons = %v, want resources-are-not-ready", got)
	}
}

// Without shared state nothing live can be known: no reason is invented.
func TestJobStateReasonsNilShared(t *testing.T) {
	got := jobStateReasons(ippJob{state: jobStateProcessing}, testPrinter(), nil)
	if len(got) != 1 || got[0] != "none" {
		t.Fatalf("reasons = %v, want [none]", got)
	}
}

func TestProcessingJobIncludesWindowsQueueFeedback(t *testing.T) {
	job := ippJob{
		id:                 7,
		state:              jobStateProcessing,
		queueStatusMessage: "Windows queue: waiting for paper (2/5 pages)",
		queueStateReason:   "resources-are-not-ready",
		queuePagesPrinted:  2,
		queueTotalPages:    5,
		queueProgressKnown: true,
	}
	if got := jobStateReasons(job, testPrinter(), nil); !slices.Contains(got, "resources-are-not-ready") {
		t.Fatalf("job-state-reasons = %v, want resources-are-not-ready", got)
	}
	attrs := ippJobAttrs(job, testPrinter(), "pc", 631, nil)
	if got := attrValues(t, attrs, "job-state-message"); len(got) != 1 || got[0] != job.queueStatusMessage {
		t.Fatalf("job-state-message = %v, want %q", got, job.queueStatusMessage)
	}
	if got := attrValues(t, attrs, "job-impressions"); len(got) != 1 || got[0] != "5" {
		t.Fatalf("job-impressions = %v, want [5]", got)
	}
	if got := attrValues(t, attrs, "job-impressions-completed"); len(got) != 1 || got[0] != "2" {
		t.Fatalf("job-impressions-completed = %v, want [2]", got)
	}
}

func TestTerminalJobOmitsWindowsQueueFeedback(t *testing.T) {
	job := ippJob{
		id:                 7,
		state:              jobStateCompleted,
		queueStatusMessage: "Windows queue: printing",
		queueStateReason:   "printer-stopped",
	}
	if got := attrValues(t, ippJobAttrs(job, testPrinter(), "pc", 631, nil), "job-state-message"); len(got) != 0 {
		t.Fatalf("terminal job-state-message = %v, want none", got)
	}
}
