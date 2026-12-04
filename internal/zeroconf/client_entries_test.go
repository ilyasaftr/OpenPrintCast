package zeroconf

import (
	"net"
	"testing"
	"time"

	"github.com/miekg/dns"
)

func TestServiceEntriesFromMessageAssemblesDNSRecords(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	params := newLookupParams("", "_ipp._tcp", "local", true, nil, nil)
	instance, host := "Office._ipp._tcp.local.", "printer.local."
	service := params.ServiceName()
	msg := &dns.Msg{
		Answer: []dns.RR{
			&dns.A{
				Hdr: dns.RR_Header{Name: host, Rrtype: dns.TypeA, Class: dns.ClassINET, Ttl: 120},
				A:   net.ParseIP("192.0.2.10"),
			},
			&dns.PTR{
				Hdr: dns.RR_Header{Name: service, Rrtype: dns.TypePTR, Class: dns.ClassINET, Ttl: 120},
				Ptr: instance,
			},
			&dns.TXT{
				Hdr: dns.RR_Header{Name: instance, Rrtype: dns.TypeTXT, Class: dns.ClassINET, Ttl: 60},
				Txt: []string{"rp=ipp/print", "ty=Epson"},
			},
		},
		Ns: []dns.RR{
			&dns.SRV{
				Hdr:      dns.RR_Header{Name: instance, Rrtype: dns.TypeSRV, Class: dns.ClassINET, Ttl: 90},
				Port:     631,
				Target:   host,
				Priority: 0,
				Weight:   0,
			},
			&dns.AAAA{
				Hdr:  dns.RR_Header{Name: host, Rrtype: dns.TypeAAAA, Class: dns.ClassINET, Ttl: 120},
				AAAA: net.ParseIP("2001:db8::10"),
			},
		},
	}

	entries := serviceEntriesFromMessage(msg, params, now)
	entry := entries[instance]
	if entry == nil {
		t.Fatalf("service entry %q was not assembled", instance)
	}
	if entry.Instance != "Office" || entry.HostName != host || entry.Port != 631 {
		t.Fatalf("entry identity/target = %+v", entry)
	}
	if len(entry.Text) != 2 || entry.Text[0] != "rp=ipp/print" || entry.Text[1] != "ty=Epson" {
		t.Fatalf("TXT records = %v", entry.Text)
	}
	if len(entry.AddrIPv4) != 1 || !entry.AddrIPv4[0].Equal(net.ParseIP("192.0.2.10")) {
		t.Fatalf("IPv4 addresses = %v", entry.AddrIPv4)
	}
	if len(entry.AddrIPv6) != 1 || !entry.AddrIPv6[0].Equal(net.ParseIP("2001:db8::10")) {
		t.Fatalf("IPv6 addresses = %v", entry.AddrIPv6)
	}
	if !entry.Expiry.Equal(now.Add(90 * time.Second)) {
		t.Fatalf("expiry = %v, want %v", entry.Expiry, now.Add(90*time.Second))
	}
}

func TestPublishServiceEntriesDeduplicatesRefreshesAndExpires(t *testing.T) {
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	entries := make(chan *ServiceEntry, 4)
	removed := make(chan *ServiceEntry, 2)
	params := newLookupParams("Office", "_ipp._tcp", "local", false, entries, removed)
	key := params.ServiceInstanceName()
	sentEntries := make(map[string]*ServiceEntry)

	entry := newServiceEntry("Office", params.Service, params.Domain)
	entry.HostName = "printer.local."
	entry.Port = 631
	entry.AddrIPv4 = []net.IP{net.ParseIP("192.0.2.10")}
	entry.Expiry = now.Add(time.Minute)
	publishServiceEntries(map[string]*ServiceEntry{key: entry}, sentEntries, params, now)
	if got := <-entries; got != entry {
		t.Fatalf("published entry = %p, want %p", got, entry)
	}
	select {
	case <-params.stopProbing:
	default:
		t.Fatal("successful lookup did not stop active probing")
	}

	refresh := *entry
	refresh.Expiry = now.Add(2 * time.Minute)
	publishServiceEntries(map[string]*ServiceEntry{key: &refresh}, sentEntries, params, now)
	if len(entries) != 0 {
		t.Fatal("unchanged service refresh was published again")
	}
	if !sentEntries[key].Expiry.Equal(refresh.Expiry) {
		t.Fatalf("cached expiry = %v, want %v", sentEntries[key].Expiry, refresh.Expiry)
	}

	changed := refresh
	changed.Port++
	publishServiceEntries(map[string]*ServiceEntry{key: &changed}, sentEntries, params, now)
	if got := <-entries; got.Port != 632 {
		t.Fatalf("changed entry port = %d, want 632", got.Port)
	}

	expireSentEntries(sentEntries, params, now.Add(3*time.Minute))
	if len(sentEntries) != 0 {
		t.Fatalf("expired entries remain cached: %v", sentEntries)
	}
	if got := <-removed; got.Port != 632 {
		t.Fatalf("removed entry port = %d, want 632", got.Port)
	}
}
