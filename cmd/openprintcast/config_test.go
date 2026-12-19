package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

func writeConfigFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestLoadConfigRestoresFromBackupAndRewritesMain(t *testing.T) {
	path := filepath.Join(t.TempDir(), configFileName)
	writeConfigFile(t, path, "{corrupt")
	writeConfigFile(t, path+".bak", `{"folder_path":"Lab","max_render_dpi":600}`)

	cfg := loadConfig(path)
	if cfg.FolderPath != "Lab" || cfg.MaxRenderDPI != 600 {
		t.Fatalf("restored cfg = %+v", cfg)
	}
	reloaded, err := core.LoadConfig(path)
	if err != nil || reloaded.FolderPath != "Lab" {
		t.Fatalf("main not rewritten: %+v err %v", reloaded, err)
	}
	if _, err := os.Stat(path + ".corrupt"); err != nil {
		t.Fatalf("corrupt file not kept aside: %v", err)
	}
}

func TestLoadConfigFallsBackToDefaultsWhenUnrecoverable(t *testing.T) {
	path := filepath.Join(t.TempDir(), configFileName)
	writeConfigFile(t, path, "{corrupt")

	if cfg := loadConfig(path); cfg.FolderPath != "" || cfg.MaxRenderDPI != core.DefaultRenderDPI {
		t.Fatalf("want defaults, got %+v", cfg)
	}
}

func TestSaveUIPrefsAfterNullConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), configFileName)
	writeConfigFile(t, path, "null")
	store := fileConfigStore{path: path}
	cfg := core.DefaultConfig()
	cfg.Language = "id"
	if err := store.SaveUIPrefs(cfg); err != nil {
		t.Fatalf("SaveUIPrefs over null config: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !filepath.IsAbs(path) || len(data) == 0 {
		t.Fatalf("read back: %v %q", err, data)
	}
	if got := loadConfig(path); got.Language != "id" {
		t.Errorf("language = %q, want id", got.Language)
	}
}

func TestSaveUIPrefsKeepsPreviousAsBackup(t *testing.T) {
	path := filepath.Join(t.TempDir(), configFileName)
	previous := `{"language":"en","folder_path":"Lab"}`
	writeConfigFile(t, path, previous)
	store := fileConfigStore{path: path}
	cfg := core.DefaultConfig()
	cfg.Language = "id"
	if err := store.SaveUIPrefs(cfg); err != nil {
		t.Fatal(err)
	}
	bak, err := os.ReadFile(path + ".bak")
	if err != nil || string(bak) != previous {
		t.Errorf("backup = %q, %v; want previous content", bak, err)
	}
	if got := loadConfig(path); got.Language != "id" || got.FolderPath != "Lab" {
		t.Errorf("merged cfg = %+v, want language id and folder preserved", got)
	}
}
