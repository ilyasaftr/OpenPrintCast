package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestImportConfigIfAbsent(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "user", configFileName)
	dst := filepath.Join(dir, "service", configFileName)
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte(`{"keep_job_history":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	imported, err := importConfigIfAbsent(src, dst)
	if err != nil || !imported {
		t.Fatalf("import = %v, %v; want true, nil", imported, err)
	}
	// Second import must not overwrite the service config.
	if err := os.WriteFile(dst, []byte(`{"changed":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	imported, err = importConfigIfAbsent(src, dst)
	if err != nil || imported {
		t.Fatalf("second import = %v, %v; want false, nil", imported, err)
	}
	data, _ := os.ReadFile(dst)
	if string(data) != `{"changed":true}` {
		t.Errorf("service config overwritten: %s", data)
	}
	// Missing source is a quiet no-op (first run, nothing to import).
	imported, err = importConfigIfAbsent(filepath.Join(dir, "nope.json"), filepath.Join(dir, "x", configFileName))
	if err != nil || imported {
		t.Errorf("missing source import = %v, %v; want false, nil", imported, err)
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
