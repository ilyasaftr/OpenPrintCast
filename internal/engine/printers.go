package engine

import (
	"fmt"
	"sort"
	"strings"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

const (
	FolderPrinterID = "bridge-print-to-folder"
	PrinterIDPrefix = "printer-"
)

// SeedPrinters converts the spooler's descriptors into bridge printer
// records, mirroring the Rust shell: stable "printer-<index>" ids, an
// AirPrint name carrying the PC host label so same-named printers on
// several PCs stay distinguishable on iOS, physical printers shared and
// built-in virtual ones off. It takes the Backend interface (not the
// system spooler) so seeding stays unit-testable off Windows.
func SeedPrinters(backend winspool.Backend, host string) []core.PrinterInfo {
	return SeedPrintersWithSaved(backend, host, nil)
}

// SeedPrintersWithSaved collapses duplicate physical queues before the
// descriptors lose their port identity. Saved selections guide which queue
// represents a shared or customized duplicate.
func SeedPrintersWithSaved(backend winspool.Backend, host string, saved []core.PrinterEntry) []core.PrinterInfo {
	descriptors := DeduplicatePrinterDescriptors(backend.ListPrinters(), host, saved)
	return seedPrinterDescriptors(backend, descriptors, host)
}

func seedPrinterDescriptors(backend winspool.Backend, descriptors []winspool.PrinterDescriptor, host string) []core.PrinterInfo {
	printers := make([]core.PrinterInfo, 0, len(descriptors))
	for _, descriptor := range descriptors {
		printers = append(printers, seedPrinter(backend, descriptor, host))
	}
	return printers
}

type printerPortKey struct {
	port   string
	driver string
	remote bool
}

// deduplicatePrinterDescriptors groups physical queues that use the same
// non-empty spooler port and driver. Virtual queues and unknown drivers stay
// separate because a shared port name alone is not enough to prove they are
// aliases of one device.
func DeduplicatePrinterDescriptors(descriptors []winspool.PrinterDescriptor, host string, saved []core.PrinterEntry) []winspool.PrinterDescriptor {
	savedByName := make(map[string]core.PrinterEntry, len(saved))
	for _, entry := range saved {
		savedByName[WindowsNameKey(entry.WindowsName)] = entry
	}

	out := make([]winspool.PrinterDescriptor, 0, len(descriptors))
	groups := make(map[printerPortKey]int, len(descriptors))
	for _, descriptor := range descriptors {
		key, eligible := physicalPrinterPortKey(descriptor)
		if !eligible {
			out = append(out, descriptor)
			continue
		}
		index, exists := groups[key]
		if !exists {
			groups[key] = len(out)
			out = append(out, descriptor)
			continue
		}

		wasDefault := out[index].IsDefault || descriptor.IsDefault
		wasRemote := out[index].IsRemote || descriptor.IsRemote
		if preferPrinterQueue(descriptor, out[index], savedByName, host) {
			out[index] = descriptor
		}
		out[index].IsDefault = wasDefault
		out[index].IsRemote = wasRemote
	}
	return out
}

func physicalPrinterPortKey(descriptor winspool.PrinterDescriptor) (printerPortKey, bool) {
	port := strings.ToLower(strings.TrimSpace(descriptor.PortName))
	driver := strings.ToLower(strings.TrimSpace(descriptor.DriverName))
	if descriptor.IsVirtual || port == "" || driver == "" {
		return printerPortKey{}, false
	}
	return printerPortKey{port: port, driver: driver, remote: descriptor.IsRemote}, true
}

func preferPrinterQueue(candidate, current winspool.PrinterDescriptor, saved map[string]core.PrinterEntry, host string) bool {
	candidateEnabled, candidateCustomized := savedQueuePreference(candidate, saved, host)
	currentEnabled, currentCustomized := savedQueuePreference(current, saved, host)
	if candidateEnabled != currentEnabled {
		return candidateEnabled
	}
	if candidateCustomized != currentCustomized {
		return candidateCustomized
	}
	if len(candidate.Name) != len(current.Name) {
		return len(candidate.Name) < len(current.Name)
	}
	if candidate.IsDefault != current.IsDefault {
		return candidate.IsDefault
	}
	return strings.ToLower(candidate.Name) < strings.ToLower(current.Name)
}

func savedQueuePreference(descriptor winspool.PrinterDescriptor, saved map[string]core.PrinterEntry, host string) (enabled, customized bool) {
	entry, ok := saved[WindowsNameKey(descriptor.Name)]
	if !ok {
		return false, false
	}
	defaultName := fmt.Sprintf("%s (%s)", descriptor.Name, host)
	customized = entry.AirPrintName != "" && entry.AirPrintName != defaultName ||
		entry.Location != "" || entry.VirtualOverride != nil
	return entry.Enabled, customized
}

// seedPrinter builds the bridge record for one spooler printer.
func seedPrinter(backend winspool.Backend, descriptor winspool.PrinterDescriptor, host string) core.PrinterInfo {
	printer := descriptor.ToCore(
		// Stable slug ids, not enumeration indexes: indexes shift
		// when printers are added/removed, orphaning the UUIDs and
		// rp paths iOS already cached and causing stale entries.
		PrinterIDPrefix+Slugify(descriptor.Name),
		fmt.Sprintf("%s (%s)", descriptor.Name, host),
		"",
		!descriptor.IsVirtual,
	)
	printer.DriverName = descriptor.DriverName
	printer.IsRemote = descriptor.IsRemote
	printer.IsDefault = descriptor.IsDefault
	printer.SetDetectedVirtual(descriptor.IsVirtual, descriptor.VirtualReason)
	if color, known := colorSupport(backend, descriptor.Name); known {
		printer.ColorCapable = &color
	}
	if duplex, known := duplexSupport(backend, descriptor.Name); known {
		printer.DuplexCapable = &duplex
	}
	return printer
}

// colorSupport asks backends that can tell whether a printer prints in
// color; known is false when the backend cannot say.
func colorSupport(backend winspool.Backend, name string) (color, known bool) {
	provider, ok := backend.(interface{ ColorSupported(string) (bool, bool) })
	if !ok {
		return false, false
	}
	return provider.ColorSupported(name)
}

// duplexSupport asks backends that can probe duplex whether a printer
// accepts two-sided output; known is false when the backend cannot say.
func duplexSupport(backend winspool.Backend, name string) (duplex, known bool) {
	provider, ok := backend.(interface{ DuplexSupported(string) bool })
	if !ok {
		return false, false
	}
	return provider.DuplexSupported(name), true
}

// DiscoverPrinters enumerates the spooler, overlays the saved choices and
// orders the result by the effective virtual state.
func DiscoverPrinters(backend winspool.Backend, host string, saved []core.PrinterEntry) []core.PrinterInfo {
	printers := ApplySavedPrinters(SeedPrintersWithSaved(backend, host, saved), saved)
	OrderPrinters(printers)
	return printers
}

// OrderPrinters puts the default printer first, then physical printers,
// then virtual ones, by the effective verdict (so a user override moves a
// printer between the groups). The sort is stable: the spooler's name
// order survives inside each group.
func OrderPrinters(printers []core.PrinterInfo) {
	sort.SliceStable(printers, func(i, j int) bool {
		a, b := printers[i], printers[j]
		if a.IsDefault != b.IsDefault {
			return a.IsDefault
		}
		return !a.IsVirtual && b.IsVirtual
	})
}

// slugify maps a Windows printer name to a DNS-safe id fragment.
func Slugify(name string) string {
	var sb strings.Builder
	dash := false
	for _, r := range strings.ToLower(name) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			sb.WriteRune(r)
			dash = false
		} else if !dash {
			sb.WriteRune('-')
			dash = true
		}
	}
	slug := strings.Trim(sb.String(), "-")
	if slug == "" {
		return "printer"
	}
	return slug
}

// ApplySavedPrinters overlays the persisted per-printer customisation onto
// freshly enumerated printers, matched by Windows name (case-insensitive:
// Windows printer names are). Saved printers that no longer exist are
// dropped; new ones keep the seeded defaults.
func ApplySavedPrinters(printers []core.PrinterInfo, saved []core.PrinterEntry) []core.PrinterInfo {
	byName := make(map[string]core.PrinterEntry, len(saved))
	for _, entry := range saved {
		byName[WindowsNameKey(entry.WindowsName)] = entry
	}
	for i := range printers {
		if entry, ok := byName[WindowsNameKey(printers[i].WindowsName)]; ok {
			OverlaySaved(&printers[i], entry)
		}
	}
	return printers
}

// WindowsNameKey is the case-insensitive lookup key for a Windows name.
func WindowsNameKey(name string) string { return strings.ToLower(name) }

// OverlaySaved applies one saved entry's customisation to a printer.
func OverlaySaved(printer *core.PrinterInfo, entry core.PrinterEntry) {
	if entry.AirPrintName != "" {
		printer.AirPrintName = entry.AirPrintName
	}
	printer.Location = entry.Location
	printer.Enabled = entry.Enabled
	printer.SetVirtualOverride(entry.VirtualOverride)
}
