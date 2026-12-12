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
