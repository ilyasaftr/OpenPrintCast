//go:build windows

package winspool

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

const (
	spoolJobInfoLevel2    = 2
	spoolJobControlCancel = 3
	spoolJobPollInterval  = time.Second
	maxSpoolJobInfoBytes  = 16 << 20
	spoolJobStallTimeout  = core.PrintStallTimeout
)

type systemTimeW struct {
	year, month, dayOfWeek, day uint16
	hour, minute, second, milli uint16
}

// jobInfo2W mirrors JOB_INFO_2W through PagesPrinted, including its security
// descriptor pointer. Go supplies the native Windows ABI pointer alignment.
type jobInfo2W struct {
	id                 uint32
	printerName        *uint16
	machineName        *uint16
	userName           *uint16
	document           *uint16
	notifyName         *uint16
	dataType           *uint16
	printProcessor     *uint16
	parameters         *uint16
	driverName         *uint16
	devMode            uintptr
	statusText         *uint16
	securityDescriptor uintptr
	status             uint32
	priority           uint32
	position           uint32
	startTime          uint32
	untilTime          uint32
	totalPages         uint32
	size               uint32
	submitted          systemTimeW
	elapsedTime        uint32
	pagesPrinted       uint32
}

func querySpoolJob(handle uintptr, jobID uint32) (spoolJobSnapshot, bool, error) {
	var needed uint32
	result, _, callErr := procGetJobW.Call(
		handle,
		uintptr(jobID),
		spoolJobInfoLevel2,
		0,
		0,
		uintptr(unsafe.Pointer(&needed)),
	)
	if result == 0 {
		if needed == 0 {
			if callErr == windows.ERROR_INVALID_PARAMETER || callErr == windows.ERROR_FILE_NOT_FOUND {
				return spoolJobSnapshot{}, false, nil
			}
			return spoolJobSnapshot{}, false, fmt.Errorf("GetJobW: %w", callErr)
		}
		if needed > maxSpoolJobInfoBytes {
			return spoolJobSnapshot{}, false, fmt.Errorf("GetJobW returned an oversized job record (%d bytes)", needed)
		}
	}
	if needed < uint32(unsafe.Sizeof(jobInfo2W{})) {
		return spoolJobSnapshot{}, false, fmt.Errorf("GetJobW returned a short job record (%d bytes)", needed)
	}
	buf := make([]byte, int(needed))
	result, _, callErr = procGetJobW.Call(
		handle,
		uintptr(jobID),
		spoolJobInfoLevel2,
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(len(buf)),
		uintptr(unsafe.Pointer(&needed)),
	)
	if result == 0 {
		if callErr == windows.ERROR_INVALID_PARAMETER || callErr == windows.ERROR_FILE_NOT_FOUND {
			return spoolJobSnapshot{}, false, nil
		}
		return spoolJobSnapshot{}, false, fmt.Errorf("GetJobW: %w", callErr)
	}
	info := (*jobInfo2W)(unsafe.Pointer(&buf[0]))
	snapshot := spoolJobSnapshot{
		status:       info.status,
		pagesPrinted: info.pagesPrinted,
		totalPages:   info.totalPages,
	}
	if info.statusText != nil {
		snapshot.statusText = windows.UTF16PtrToString(info.statusText)
	}
	runtime.KeepAlive(buf)
	return snapshot, true, nil
}

func cancelSpoolJob(handle uintptr, jobID uint32) error {
	result, _, callErr := procSetJobW.Call(
		handle,
		uintptr(jobID),
		0,
		0,
		spoolJobControlCancel,
	)
	if result == 0 && callErr != windows.ERROR_INVALID_PARAMETER && callErr != windows.ERROR_FILE_NOT_FOUND {
		return fmt.Errorf("SetJobW cancel: %w", callErr)
	}
	return nil
}

func waitForSpoolJobByName(ctx context.Context, printer string, jobID uint32) error {
	handle, err := openPrinter(printer)
	if err != nil {
		componentLogger(componentSpool).Warn("could not open printer to monitor Windows print queue job; treating spooler handoff as accepted",
			"printer", printer, "job_id", jobID, "err", err)
		return nil
	}
	defer closePrinter(handle)
	return waitForSpoolJob(ctx, printer, handle, jobID)
}

func printerQueueJobFeedback(printer string, snapshot spoolJobSnapshot) (string, string) {
	message, reason := spoolJobStatusFeedback(snapshot)
	if reason != "" {
		return message, reason
	}
	bits, ok := platformStatusBits(printer)
	if !ok {
		return message, reason
	}
	state, reasons := IPPStateFromWinspoolBits(bits)
	switch {
	case slices.Contains(reasons, "media-needed"), slices.Contains(reasons, "media-empty"), slices.Contains(reasons, "media-jam"):
		return "Windows queue: waiting for printer media", "resources-are-not-ready"
	case slices.Contains(reasons, "offline"):
		return "Windows queue: printer offline", "printer-stopped"
	case slices.Contains(reasons, "paused"):
		return "Windows queue: printer paused", "printer-stopped"
	case state == ippStateStopped:
		return "Windows queue: printer stopped", "printer-stopped"
	default:
		return message, reason
	}
}

// waitForSpoolJob keeps the app's job in processing until Windows completes
// the handoff or removes the job. Queue state changes refresh the shared
// progress watchdog; a job that remains unchanged is canceled after the same
// inactivity interval.
func waitForSpoolJob(ctx context.Context, printer string, handle uintptr, jobID uint32) error {
	if jobID == 0 {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	ticker := time.NewTicker(spoolJobPollInterval)
	defer ticker.Stop()

	var previous spoolJobSnapshot
	havePrevious := false
	lastProgress := time.Now()
	lastMessage, lastReason := "", ""
	queryFailures := 0
	for {
		if err := ctx.Err(); err != nil {
			if cancelErr := cancelSpoolJob(handle, jobID); cancelErr != nil {
				componentLogger(componentSpool).Warn("could not cancel Windows print queue job",
					"printer", printer, "job_id", jobID, "err", cancelErr)
			}
			core.ReportQueueStatus(ctx, "", "", 0, 0)
			return err
		}

		snapshot, found, err := querySpoolJob(handle, jobID)
		if err != nil {
			queryFailures++
			if queryFailures >= 3 {
				componentLogger(componentSpool).Warn("could not monitor Windows print queue job; treating spooler handoff as accepted",
					"printer", printer, "job_id", jobID, "err", err)
				core.ReportQueueStatus(ctx, "", "", 0, 0)
				return nil
			}
		} else if !found {
			core.ReportQueueStatus(ctx, "", "", 0, 0)
			return nil
		} else {
			queryFailures = 0
			if finished, message := terminalSpoolJobError(snapshot.status, snapshot.statusText); finished {
				if message != "" {
					return SpoolError(printer, message)
				}
				core.ReportQueueStatus(ctx, "", "", 0, 0)
				return nil
			}
			message, reason := printerQueueJobFeedback(printer, snapshot)
			if !havePrevious || !snapshot.sameState(previous) || message != lastMessage || reason != lastReason {
				core.ReportQueueStatus(ctx, message, reason, int(snapshot.pagesPrinted), int(snapshot.totalPages))
				core.ReportProgress(ctx)
				lastProgress = time.Now()
			}
			previous, havePrevious = snapshot, true
			lastMessage, lastReason = message, reason
			if time.Since(lastProgress) >= spoolJobStallTimeout {
				message := "Windows print queue made no progress for 15 minutes"
				if lastMessage != "" {
					message += ": " + lastMessage
				}
				if cancelErr := cancelSpoolJob(handle, jobID); cancelErr != nil {
					componentLogger(componentSpool).Warn("could not cancel stalled Windows print queue job",
						"printer", printer, "job_id", jobID, "err", cancelErr)
				}
				core.ReportQueueStatus(ctx, "", "", 0, 0)
				return SpoolError(printer, message)
			}
		}

		select {
		case <-ctx.Done():
		case <-ticker.C:
		}
	}
}
