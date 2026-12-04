package zeroconf

import (
	"reflect"
	"strings"
	"time"

	"github.com/miekg/dns"
)

// serviceEntriesFromMessage assembles PTR, SRV, TXT, and address records from
// one DNS response. Address records are applied after service records because
// their targets may appear anywhere in the response sections.
func serviceEntriesFromMessage(msg *dns.Msg, params *lookupParams, now time.Time) map[string]*ServiceEntry {
	records := make([]dns.RR, 0, len(msg.Answer)+len(msg.Ns)+len(msg.Extra))
	records = append(records, msg.Answer...)
	records = append(records, msg.Ns...)
	records = append(records, msg.Extra...)

	entries := make(map[string]*ServiceEntry)
	for _, record := range records {
		addServiceRecord(entries, record, params, now)
	}
	for _, record := range records {
		addAddressRecord(entries, record)
	}
	return entries
}

func addServiceRecord(entries map[string]*ServiceEntry, record dns.RR, params *lookupParams, now time.Time) {
	switch rr := record.(type) {
	case *dns.PTR:
		if rr.Hdr.Name != params.ServiceName() {
			return
		}
		if instance := params.ServiceInstanceName(); instance != "" && instance != rr.Ptr {
			return
		}
		entry := ensureServiceEntry(entries, rr.Ptr,
			trimDot(strings.Replace(rr.Ptr, rr.Hdr.Name, "", -1)), params)
		entry.Expiry = now.Add(time.Duration(rr.Hdr.Ttl) * time.Second)
	case *dns.SRV:
		if !matchesServiceInstance(rr.Hdr.Name, params) {
			return
		}
		entry := ensureServiceEntry(entries, rr.Hdr.Name,
			trimDot(strings.Replace(rr.Hdr.Name, params.ServiceName(), "", 1)), params)
		entry.HostName = rr.Target
		entry.Port = int(rr.Port)
		entry.Expiry = now.Add(time.Duration(rr.Hdr.Ttl) * time.Second)
	case *dns.TXT:
		if !matchesServiceInstance(rr.Hdr.Name, params) {
			return
		}
		entry := ensureServiceEntry(entries, rr.Hdr.Name,
			trimDot(strings.Replace(rr.Hdr.Name, params.ServiceName(), "", 1)), params)
		entry.Text = rr.Txt
		entry.Expiry = now.Add(time.Duration(rr.Hdr.Ttl) * time.Second)
	}
}

func matchesServiceInstance(name string, params *lookupParams) bool {
	if instance := params.ServiceInstanceName(); instance != "" {
		return instance == name
	}
	return strings.HasSuffix(name, params.ServiceName())
}

func ensureServiceEntry(entries map[string]*ServiceEntry, key, instance string, params *lookupParams) *ServiceEntry {
	if entry := entries[key]; entry != nil {
		return entry
	}
	entry := newServiceEntry(instance, params.Service, params.Domain)
	entries[key] = entry
	return entry
}

func addAddressRecord(entries map[string]*ServiceEntry, record dns.RR) {
	switch rr := record.(type) {
	case *dns.A:
		for _, entry := range entries {
			if entry.HostName == rr.Hdr.Name {
				entry.AddrIPv4 = append(entry.AddrIPv4, rr.A)
			}
		}
	case *dns.AAAA:
		for _, entry := range entries {
			if entry.HostName == rr.Hdr.Name {
				entry.AddrIPv6 = append(entry.AddrIPv6, rr.AAAA)
			}
		}
	}
}

func publishServiceEntries(entries, sentEntries map[string]*ServiceEntry, params *lookupParams, now time.Time) {
	for key, entry := range entries {
		if !entry.Expiry.After(now) {
			if sent, ok := sentEntries[key]; ok {
				params.Removed <- sent
				delete(sentEntries, key)
			}
			continue
		}

		if sent, ok := sentEntries[key]; ok && sameServiceEntry(entry, sent, now) {
			sent.Expiry = entry.Expiry
			continue
		}

		// Enumeration responses may contain PTR records without resolved
		// addresses; normal lookups are published only after address resolution.
		if params.ServiceRecord.ServiceTypeName() != params.ServiceRecord.ServiceName() &&
			len(entry.AddrIPv4) == 0 && len(entry.AddrIPv6) == 0 {
			continue
		}
		params.Entries <- entry
		sentEntries[key] = entry
		if !params.isBrowsing {
			params.disableProbing()
		}
	}
}

func sameServiceEntry(entry, sent *ServiceEntry, now time.Time) bool {
	return entry.HostName == sent.HostName &&
		entry.Port == sent.Port &&
		reflect.DeepEqual(entry.Text, sent.Text) &&
		entry.Expiry.After(now) == sent.Expiry.After(now) &&
		reflect.DeepEqual(entry.AddrIPv4, sent.AddrIPv4) &&
		reflect.DeepEqual(entry.AddrIPv6, sent.AddrIPv6)
}

func expireSentEntries(sentEntries map[string]*ServiceEntry, params *lookupParams, now time.Time) {
	for key, entry := range sentEntries {
		if now.After(entry.Expiry) {
			params.Removed <- entry
			delete(sentEntries, key)
		}
	}
}
