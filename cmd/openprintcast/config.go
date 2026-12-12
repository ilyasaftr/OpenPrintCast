package main

import (
	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// configStore is where the bridge persists its settings. The UI model
// depends on this seam, not on a file path, so storage can be swapped
// (and faked in tests).
type configStore interface {
	// Save persists cfg.
	Save(cfg core.AppConfig) error
	// Location describes where settings live, for display.
	Location() string
}

// fileConfigStore keeps the settings in a JSON file at path.
type fileConfigStore struct{ path string }

// newFileConfigStore stores settings at the per-user config path.
func newFileConfigStore() fileConfigStore { return fileConfigStore{path: configPath()} }

// Load reads the stored config, applying first-run defaults and the legacy
// migration (see loadConfig).
func (s fileConfigStore) Load() core.AppConfig { return loadConfig(s.path) }

func (s fileConfigStore) Save(cfg core.AppConfig) error { return cfg.SaveConfig(s.path) }

func (s fileConfigStore) Location() string { return s.path }
