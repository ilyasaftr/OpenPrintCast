//go:build windows

package winspool

import (
	"context"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// docInfo1W mirrors the DOC_INFO_1W struct: three LPWSTR pointers.
type docInfo1W struct {
	pDocName    *uint16
	pOutputFile *uint16
	pDatatype   *uint16
}

// platformSpool renders supported documents and sends non-raster data
// through the legacy RAW WritePrinter path.
func platformSpool(printer string, data []byte, mime string, settings RenderSettings) error {
	base := canonicalMIME(mime)
	if needsRasterPath(base) {
		return spoolRendered(printer, data, base, settings)
	}
	return spoolRaw(settings.ctx, printer, data, mime)
}

// spoolRaw sends data to the printer unchanged as a RAW job.
func spoolRaw(ctx context.Context, printer string, data []byte, mime string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	handle, err := openPrinter(printer)
	if err != nil {
		return err
	}
	defer closePrinter(handle)

	jobID, err := startRawDocument(handle, printer, mime)
	if err != nil {
		return err
	}
	result := writeRawChunks(ctx, handle, printer, data)
	// EndDocPrinter must run whenever a job was started, even if a chunk
	// write failed.
	if r1, _, errno := procEndDocPrinter.Call(handle); r1 == 0 && result == nil {
		result = PlatformError("EndDocPrinter",
			fmt.Sprintf("printer '%s' failed to finish the job: %s", printer, errno.Error()))
	}
	if result != nil {
		if cancelErr := cancelSpoolJob(handle, jobID); cancelErr != nil {
			componentLogger(componentSpool).Warn("could not cancel incomplete Windows print queue job",
				"printer", printer, "job_id", jobID, "err", cancelErr)
		}
		return result
	}
	return waitForSpoolJob(ctx, printer, handle, jobID)
}

// startRawDocument begins a RAW print job on handle.
func startRawDocument(handle uintptr, printer, mime string) (uint32, error) {
	titlePtr, err := windows.UTF16PtrFromString(fmt.Sprintf("AirPrint job (%s)", mime))
	if err != nil {
		return 0, SpoolError(printer, "cannot encode job title")
	}
	rawPtr, err := windows.UTF16PtrFromString("RAW")
	if err != nil {
		return 0, SpoolError(printer, "cannot encode RAW datatype")
	}
	docInfo := docInfo1W{pDocName: titlePtr, pOutputFile: nil, pDatatype: rawPtr}
	// StartDocPrinterW returns the job id, 0 on failure.
	jobID, _, errno := procStartDocPrinterW.Call(
		handle,
		1,
		uintptr(unsafe.Pointer(&docInfo)),
	)
	if jobID == 0 {
		return 0, PlatformError("StartDocPrinterW",
			fmt.Sprintf("printer '%s' rejected the job: %s", printer, errno.Error()))
	}
	return uint32(jobID), nil
}

// writeRawChunks writes data in RawChunkSize pieces, stopping at the
// first short or failed write. Every written chunk is a progress heartbeat:
// a slow write over a busy spooler is fine as long as bytes keep moving.
func writeRawChunks(ctx context.Context, handle uintptr, printer string, data []byte) error {
	for offset := 0; offset < len(data); {
		if ctx != nil {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		end := offset + RawChunkSize
		if end > len(data) {
			end = len(data)
		}
		chunk := data[offset:end]
		var written uint32
		r1, _, errno := procWritePrinter.Call(
			handle,
			uintptr(unsafe.Pointer(&chunk[0])),
			uintptr(len(chunk)),
			uintptr(unsafe.Pointer(&written)),
		)
		if r1 == 0 || int(written) != len(chunk) {
			return SpoolError(printer,
				fmt.Sprintf("WritePrinter short/failed write: %s", errno.Error()))
		}
		core.ReportProgress(ctx)
		offset = end
	}
	return nil
}
