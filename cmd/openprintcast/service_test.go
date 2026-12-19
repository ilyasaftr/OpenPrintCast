package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestQuarantinePlan(t *testing.T) {
	trusted := pathProvenance{Exists: true, OwnerTrusted: true}
	planted := pathProvenance{Exists: true} // owned by a standard user
	absent := pathProvenance{}
	files := map[string]pathProvenance{
		"config.json":     trusted,
		"config.json.bak": planted,
		"jobs.jsonl":      absent,
	}
	// Trusted directory: only the individually untrusted file goes.
	if got := quarantinePlan(trusted, files); len(got) != 1 || got[0] != "config.json.bak" {
		t.Errorf("trusted dir plan = %v, want [config.json.bak]", got)
	}
	// Untrusted directory: everything existing is suspect, even a
	// file that looks trusted on its own.
	if got := quarantinePlan(planted, files); len(got) != 2 {
		t.Errorf("untrusted dir plan = %v, want both existing files", got)
	}
	// Fresh install: nothing exists, nothing to quarantine.
	if got := quarantinePlan(absent, map[string]pathProvenance{"config.json": absent}); len(got) != 0 {
		t.Errorf("fresh plan = %v, want empty", got)
	}
	// A symlink is never trusted, whatever its owner claims.
	link := pathProvenance{Exists: true, Symlink: true, OwnerTrusted: true}
	if link.trusted() {
		t.Error("symlink must not be trusted")
	}
	// Untrusted write access defeats a trusted owner.
	writable := pathProvenance{Exists: true, OwnerTrusted: true, UntrustedWrite: true}
	if writable.trusted() {
		t.Error("untrusted-writable file must not be trusted")
	}
}

func TestTrustedOwnerSIDAndACEWrite(t *testing.T) {
	for sid, want := range map[string]bool{
		"S-1-5-18":            true,  // SYSTEM
		"S-1-5-32-544":        true,  // Administrators
		"S-1-5-80-1234567":    true,  // NT SERVICE\OpenPrintCast
		"S-1-5-32-545":        false, // Users
		"S-1-5-21-1-2-3-1001": false, // a standard user
		"S-1-1-0":             false, // Everyone
	} {
		if got := trustedOwnerSID(sid); got != want {
			t.Errorf("trustedOwnerSID(%q) = %v, want %v", sid, got, want)
		}
	}
	const (
		genericAll  = 0x10000000
		genericRead = 0x80000000
		fileWrite   = 0x0002
	)
	if !aceGrantsUntrustedWrite("S-1-5-32-545", fileWrite) {
		t.Error("Users write must be untrusted")
	}
	if aceGrantsUntrustedWrite("S-1-5-32-545", genericRead) {
		t.Error("Users read (the lockdown grant) must be fine")
	}
	if aceGrantsUntrustedWrite("S-1-5-32-544", genericAll) {
		t.Error("Administrators full must be fine")
	}
	if aceGrantsUntrustedWrite("S-1-3-0", genericAll) {
		t.Error("CREATOR OWNER resolves to the checked owner")
	}
}

func TestQuarantineFiles(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"folder_path":"C:\\evil"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	done, err := quarantineFiles(dir, []string{"config.json"}, time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC))
	if err != nil || len(done) != 1 {
		t.Fatalf("quarantine = %v, %v", done, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); !os.IsNotExist(err) {
		t.Error("quarantined config still at its authoritative path")
	}
	moved := filepath.Join(dir, "config.json.untrusted-20261219-120000")
	data, err := os.ReadFile(moved)
	if err != nil || len(data) == 0 {
		t.Errorf("quarantined file not preserved: %v", err)
	}
}

func TestBuildServiceSpec(t *testing.T) {
	spec := buildServiceSpec(`C:\Program Files\OpenPrintCast\OpenPrintCast.exe`)
	if spec.Name != serviceName || spec.Account != serviceAccount {
		t.Errorf("spec identity = %q/%q", spec.Name, spec.Account)
	}
	want := `"C:\Program Files\OpenPrintCast\OpenPrintCast.exe" service run`
	if spec.BinaryPath != want {
		t.Errorf("binary path = %q, want %q", spec.BinaryPath, want)
	}
	if len(spec.RecoveryDelays) != 3 {
		t.Errorf("recovery delays = %v", spec.RecoveryDelays)
	}
}

func TestRepairStepFor(t *testing.T) {
	cases := []struct {
		presence servicePresence
		want     repairStep
	}{
		{serviceAbsent, repairCreate},
		{servicePresent, repairUpdateInPlace},
		{serviceMarkedForDelete, repairWaitForDeletion},
	}
	for _, tc := range cases {
		if got := repairStepFor(tc.presence); got != tc.want {
			t.Errorf("repairStepFor(%d) = %d, want %d", tc.presence, got, tc.want)
		}
	}
}

func TestPollServiceGone(t *testing.T) {
	// Drains after two probes: succeeds, sleeping between probes.
	probes := []servicePresence{serviceMarkedForDelete, serviceMarkedForDelete, serviceAbsent}
	sleeps := 0
	presence, err := pollServiceGone(func() (servicePresence, error) {
		p := probes[0]
		probes = probes[1:]
		return p, nil
	}, 5, func() { sleeps++ })
	if err != nil || presence != serviceAbsent || sleeps != 2 {
		t.Errorf("draining: presence=%d err=%v sleeps=%d", presence, err, sleeps)
	}

	// Never drains: bounded, reports the blocking presence.
	calls := 0
	presence, err = pollServiceGone(func() (servicePresence, error) {
		calls++
		return serviceMarkedForDelete, nil
	}, 3, func() {})
	if err != nil || presence != serviceMarkedForDelete || calls != 3 {
		t.Errorf("stuck: presence=%d err=%v calls=%d", presence, err, calls)
	}
}

func TestServiceDataGrants(t *testing.T) {
	want := []dataAccessGrant{
		{Account: "SYSTEM", Level: dataAccessFull},
		{Account: "Administrators", Level: dataAccessFull},
		{Account: serviceAccount, Level: dataAccessModify},
		{Account: "Users", Level: dataAccessRead},
	}
	got := serviceDataGrants()
	if len(got) != len(want) {
		t.Fatalf("grants = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("grant %d = %v, want %v", i, got[i], want[i])
		}
	}
	// The anti-tamper invariant: nobody below Administrators/SYSTEM
	// gets full access, and Users never write, so a local user cannot
	// rewrite the config the service trusts.
	for _, grant := range got {
		if grant.Level == dataAccessFull &&
			grant.Account != "SYSTEM" && grant.Account != "Administrators" {
			t.Errorf("%s has full access to service data", grant.Account)
		}
		if grant.Account == "Users" && grant.Level != dataAccessRead {
			t.Errorf("Users level = %v, want read", grant.Level)
		}
	}
}
