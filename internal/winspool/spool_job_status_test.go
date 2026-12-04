package winspool

import "testing"

func TestSpoolJobStatusFeedback(t *testing.T) {
	tests := []struct {
		name    string
		status  uint32
		want    string
		wantIPP string
	}{
		{"waiting", 0, "Windows queue: waiting", ""},
		{"spooling", spoolJobStatusSpooling, "Windows queue: spooling", ""},
		{"printing", spoolJobStatusPrinting, "Windows queue: printing (2/5 pages)", ""},
		{"offline", spoolJobStatusOffline, "Windows queue: printer offline", "printer-stopped"},
		{"paper out", spoolJobStatusPaperOut, "Windows queue: waiting for paper", "resources-are-not-ready"},
		{"driver error", spoolJobStatusError, "Windows queue: driver reported an error", "printer-stopped"},
		{"status text", spoolJobStatusError, "Windows queue: driver reported an error: paper feed error", "printer-stopped"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			snapshot := spoolJobSnapshot{status: test.status, statusText: ""}
			if test.name == "printing" {
				snapshot.pagesPrinted, snapshot.totalPages = 2, 5
			}
			if test.name == "status text" {
				snapshot.statusText = "paper feed error"
			}
			got, reason := spoolJobStatusFeedback(snapshot)
			if got != test.want || reason != test.wantIPP {
				t.Fatalf("feedback=(%q, %q), want (%q, %q)", got, reason, test.want, test.wantIPP)
			}
		})
	}
}

func TestTerminalSpoolJobError(t *testing.T) {
	tests := []struct {
		name       string
		status     uint32
		statusText string
		finished   bool
		wantError  string
	}{
		{"normal remains active", 0, "", false, ""},
		{"printing remains active", spoolJobStatusPrinting, "", false, ""},
		{"complete", spoolJobStatusComplete, "", true, ""},
		{"printed", spoolJobStatusPrinted, "", true, ""},
		{"deleted", spoolJobStatusDeleted, "", true, "Windows print queue deleted the job"},
		{"deleting with detail", spoolJobStatusDeleting, "user canceled", true, "Windows print queue deleted the job: user canceled"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			finished, message := terminalSpoolJobError(test.status, test.statusText)
			if finished != test.finished || message != test.wantError {
				t.Fatalf("terminal=(%t, %q), want (%t, %q)", finished, message, test.finished, test.wantError)
			}
		})
	}
}

func TestSpoolJobSnapshotDetectsProgress(t *testing.T) {
	previous := spoolJobSnapshot{status: spoolJobStatusPrinting, totalPages: 5}
	if previous.sameState(spoolJobSnapshot{status: spoolJobStatusPrinting, pagesPrinted: 1, totalPages: 5}) {
		t.Fatal("page count change was not detected")
	}
	if previous.sameState(spoolJobSnapshot{status: spoolJobStatusSpooling, totalPages: 5}) {
		t.Fatal("status change was not detected")
	}
	if !previous.sameState(spoolJobSnapshot{status: spoolJobStatusPrinting, totalPages: 5}) {
		t.Fatal("identical state was not recognized")
	}
}
