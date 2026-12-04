package winspool

import (
	"fmt"
	"strings"
)

// JOB_STATUS_* values from WINSPOOL.H.
const (
	spoolJobStatusPaused           uint32 = 0x00000001
	spoolJobStatusError            uint32 = 0x00000002
	spoolJobStatusDeleting         uint32 = 0x00000004
	spoolJobStatusSpooling         uint32 = 0x00000008
	spoolJobStatusPrinting         uint32 = 0x00000010
	spoolJobStatusOffline          uint32 = 0x00000020
	spoolJobStatusPaperOut         uint32 = 0x00000040
	spoolJobStatusPrinted          uint32 = 0x00000080
	spoolJobStatusDeleted          uint32 = 0x00000100
	spoolJobStatusBlockedByDevice  uint32 = 0x00000200
	spoolJobStatusUserIntervention uint32 = 0x00000400
	spoolJobStatusComplete         uint32 = 0x00001000
	spoolJobStatusRetained         uint32 = 0x00002000
	spoolJobStatusRenderingLocally uint32 = 0x00004000
)

type spoolJobSnapshot struct {
	status       uint32
	statusText   string
	pagesPrinted uint32
	totalPages   uint32
}

func (s spoolJobSnapshot) sameState(other spoolJobSnapshot) bool {
	return s.status == other.status &&
		s.statusText == other.statusText &&
		s.pagesPrinted == other.pagesPrinted &&
		s.totalPages == other.totalPages
}

// terminalSpoolJobError reports terminal queue outcomes. COMPLETE and
// PRINTED mean Windows has finished handing the job to the device; DELETED
// means the job was removed before that handoff finished.
func terminalSpoolJobError(status uint32, statusText string) (finished bool, message string) {
	if status&(spoolJobStatusPrinted|spoolJobStatusComplete) != 0 {
		return true, ""
	}
	if status&(spoolJobStatusDeleting|spoolJobStatusDeleted) != 0 {
		message = "Windows print queue deleted the job"
		if statusText = strings.TrimSpace(statusText); statusText != "" {
			message += ": " + statusText
		}
		return true, message
	}
	return false, ""
}

// spoolJobStatusFeedback turns driver queue flags into a short UI message and
// an optional RFC 8011 job-state-reasons keyword.
func spoolJobStatusFeedback(s spoolJobSnapshot) (message, ippReason string) {
	switch {
	case s.status&spoolJobStatusPaperOut != 0:
		message, ippReason = "Windows queue: waiting for paper", "resources-are-not-ready"
	case s.status&spoolJobStatusOffline != 0:
		message, ippReason = "Windows queue: printer offline", "printer-stopped"
	case s.status&spoolJobStatusUserIntervention != 0:
		message, ippReason = "Windows queue: operator action required", "resources-are-not-ready"
	case s.status&spoolJobStatusBlockedByDevice != 0:
		message, ippReason = "Windows queue: blocked by the printer", "resources-are-not-ready"
	case s.status&spoolJobStatusPaused != 0:
		message, ippReason = "Windows queue: job paused", "printer-stopped"
	case s.status&spoolJobStatusError != 0:
		message, ippReason = "Windows queue: driver reported an error", "printer-stopped"
	case s.status&spoolJobStatusPrinting != 0:
		message = "Windows queue: printing"
	case s.status&spoolJobStatusSpooling != 0:
		message = "Windows queue: spooling"
	case s.status&spoolJobStatusRetained != 0:
		message = "Windows queue: job retained"
	case s.status&spoolJobStatusRenderingLocally != 0:
		message = "Windows queue: rendering"
	default:
		message = "Windows queue: waiting"
	}
	if s.totalPages > 0 {
		message += fmt.Sprintf(" (%d/%d pages)", s.pagesPrinted, s.totalPages)
	}
	if text := strings.TrimSpace(s.statusText); text != "" {
		message += ": " + text
	}
	return limitSpoolJobMessage(message), ippReason
}

func limitSpoolJobMessage(message string) string {
	const maxRunes = 240
	runes := []rune(message)
	if len(runes) > maxRunes {
		return string(runes[:maxRunes-3]) + "..."
	}
	return message
}
