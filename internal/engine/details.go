package engine

import (
	"time"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/ipc"
	bridgenet "github.com/ilyasaftr/OpenPrintCast/internal/net"
)

// compatTTL bounds how often the IPP/2.0 compatibility check queries a
// driver; drivers rarely change what they report. It matches the
// interval the tray monitor used before the check moved here.
const compatTTL = 5 * time.Minute

// The optional backend capabilities the details snapshot reads. The
// production backend implements all three; fakes may implement none.
type supplyReader interface {
	SupplyLevels(printer string) ([]core.Supply, string)
}

type factsReader interface {
	DeviceFacts(printer string) (serial, firmware string, stateReasons []string, totalPages int, pagesKnown bool)
}

type reasonReader interface {
	IPPStatus(printer string) (state int, reasons []string, ok bool)
}

// listenStatus is the IPP server's listening state for the snapshot.
func (e *Engine) listenStatus() ipc.ListenStatus {
	s := e.shared.ListenStatus()
	return ipc.ListenStatus{
		Attempted: s.Attempted(), Listening: s.Listening, Addr: s.Addr, Err: s.Err,
	}
}

// detailsSnapshot reads the live per-printer state clients render:
// queue condition, supply levels, device facts and the cached IPP/2.0
// verdict. Supplies and facts come from the backend's cache and never
// wait for the network; the queue condition is one spooler query per
// printer, as the tray's poll used to make. The caller holds e.mu.
func (e *Engine) detailsSnapshot() []ipc.PrinterDetails {
	details := make([]ipc.PrinterDetails, 0, len(e.printers))
	for _, p := range e.printers {
		d := ipc.PrinterDetails{WindowsName: p.WindowsName, Status: string(e.backend.QueryStatus(p.WindowsName))}
		if reader, ok := e.backend.(reasonReader); ok {
			if _, reasons, ok := reader.IPPStatus(p.WindowsName); ok {
				d.Reasons = reasons
			}
		}
		if reader, ok := e.backend.(supplyReader); ok {
			d.Supplies, _ = reader.SupplyLevels(p.WindowsName)
		}
		if reader, ok := e.backend.(factsReader); ok {
			serial, firmware, reasons, pages, known := reader.DeviceFacts(p.WindowsName)
			d.Facts = ipc.DeviceFacts{
				Serial: serial, Firmware: firmware, StateReasons: reasons,
				TotalPages: pages, PagesKnown: known,
			}
		}
		if p.Enabled && !p.IsFolderDestination() {
			d.CompatGaps, d.CompatKnown = e.compatVerdict(p)
		}
		details = append(details, d)
	}
	return details
}

// compatVerdict returns the cached IPP/2.0 verdict for p, re-checking
// against the driver's reported capabilities when the cache is stale.
// A check that could not be determined never replaces a known verdict.
// The caller holds e.mu.
func (e *Engine) compatVerdict(p core.PrinterInfo) (gaps []string, known bool) {
	if e.compatCache == nil {
		e.compatCache = map[string]compatEntry{}
	}
	if entry, ok := e.compatCache[p.ID]; ok && time.Since(entry.at) < compatTTL {
		return entry.gaps, entry.known
	}
	gaps, known = bridgenet.IPP20Gaps(e.shared, p)
	if !known {
		if entry, ok := e.compatCache[p.ID]; ok && entry.known {
			return entry.gaps, entry.known
		}
	}
	e.compatCache[p.ID] = compatEntry{gaps: gaps, known: known, at: time.Now()}
	return gaps, known
}

// compatEntry is one cached compatibility verdict.
type compatEntry struct {
	gaps  []string
	known bool
	at    time.Time
}

// invalidateCompat drops cached verdicts after a rescan or printer
// edit, so the next snapshot re-checks. The caller holds e.mu.
func (e *Engine) invalidateCompat() { e.compatCache = nil }
