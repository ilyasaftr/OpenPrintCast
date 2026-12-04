package core

import (
	"context"
	"testing"
)

func collectPages(ctx context.Context, reports ...int) []int {
	var got []int
	ctx = WithPageCounter(ctx, func(n int) { got = append(got, n) })
	for _, n := range reports {
		ReportPageCount(ctx, n)
	}
	return got
}

func TestReportPageCountDeliversPositiveCounts(t *testing.T) {
	got := collectPages(context.Background(), 3, 3)
	if len(got) != 2 || got[0] != 3 || got[1] != 3 {
		t.Fatalf("reports = %v, want [3 3]", got)
	}
}

func TestReportPageCountIgnoresNonPositiveCounts(t *testing.T) {
	if got := collectPages(context.Background(), 0, -1); len(got) != 0 {
		t.Fatalf("reports = %v, want none", got)
	}
}

func TestReportPageCountWithoutCounterIsNoOp(t *testing.T) {
	ReportPageCount(context.Background(), 5)
	var nilContext context.Context
	ReportPageCount(nilContext, 5)
	ctx := WithPageCounter(context.Background(), nil)
	ReportPageCount(ctx, 5)
}

func TestReportPageCountSurvivesDerivedContexts(t *testing.T) {
	var got int
	ctx := WithPageCounter(context.Background(), func(n int) { got = n })
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	ReportPageCount(child, 7)
	if got != 7 {
		t.Fatalf("got %d, want 7", got)
	}
}

func TestWithPageCounterInnermostWins(t *testing.T) {
	var outer, inner int
	ctx := WithPageCounter(context.Background(), func(n int) { outer = n })
	ctx = WithPageCounter(ctx, func(n int) { inner = n })
	ReportPageCount(ctx, 2)
	if outer != 0 || inner != 2 {
		t.Fatalf("outer=%d inner=%d, want 0 and 2", outer, inner)
	}
}

func TestReportProgressCallsReporter(t *testing.T) {
	calls := 0
	ctx := WithProgressReporter(context.Background(), func() { calls++ })
	ReportProgress(ctx)
	ReportProgress(ctx)
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

func TestReportProgressWithoutReporterIsSilent(t *testing.T) {
	ReportProgress(context.Background())
	var nilContext context.Context
	ReportProgress(nilContext)
	ReportProgress(WithProgressReporter(context.Background(), nil))
}

func TestReportQueueStatusCallsReporter(t *testing.T) {
	var messages []string
	var reasons []string
	var pagesPrinted, totalPages []int
	ctx := WithQueueStatusReporter(context.Background(), func(message, reason string, printed, total int) {
		messages = append(messages, message)
		reasons = append(reasons, reason)
		pagesPrinted = append(pagesPrinted, printed)
		totalPages = append(totalPages, total)
	})
	ReportQueueStatus(ctx, "Windows queue: printing (2/5 pages)", "", 2, 5)
	ReportQueueStatus(ctx, "", "", 0, 0)
	if len(messages) != 2 || messages[0] != "Windows queue: printing (2/5 pages)" || messages[1] != "" {
		t.Fatalf("messages = %v", messages)
	}
	if len(reasons) != 2 || reasons[0] != "" || reasons[1] != "" {
		t.Fatalf("reasons = %v", reasons)
	}
	if len(pagesPrinted) != 2 || pagesPrinted[0] != 2 || pagesPrinted[1] != 0 ||
		len(totalPages) != 2 || totalPages[0] != 5 || totalPages[1] != 0 {
		t.Fatalf("page counters = %v/%v", pagesPrinted, totalPages)
	}
}

func TestReportQueueStatusWithoutReporterIsSilent(t *testing.T) {
	ReportQueueStatus(context.Background(), "waiting", "", 0, 0)
	var nilContext context.Context
	ReportQueueStatus(nilContext, "waiting", "", 0, 0)
	ReportQueueStatus(WithQueueStatusReporter(context.Background(), nil), "waiting", "", 0, 0)
}
