package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// configStore is where the tray persists its per-user UI preferences
// (language, last tab, update choices). Sharing settings belong to the
// service's machine-wide config and never pass through here; the UI
// model depends on this seam, not on a file path, so storage can be
// swapped (and faked in tests).
type configStore interface {
	// SaveUIPrefs persists only the UI-preference fields of cfg,
	// leaving any other keys in the file untouched.
	SaveUIPrefs(cfg core.AppConfig) error
	// Location describes where the preferences live, for display.
	Location() string
}

// fileConfigStore keeps the preferences in a JSON file at path. The
// file is the legacy per-user config: before the service existed it
// also held the sharing settings, and the service imports those once
// at install time, so saving preferences must not erase them.
type fileConfigStore struct{ path string }

// newFileConfigStore stores preferences at the per-user config path.
func newFileConfigStore() fileConfigStore { return fileConfigStore{path: configPath()} }

// Load reads the stored config, applying first-run defaults and the legacy
// migration (see loadConfig).
func (s fileConfigStore) Load() core.AppConfig { return loadConfig(s.path) }

// uiPrefKeys are the config keys the tray owns.
var uiPrefKeys = []string{
	"language", "last_tab", "last_settings_section",
	"auto_update_check", "update_beta", "skipped_update", "last_update_check",
}

// SaveUIPrefs merges the UI-preference keys of cfg into the file,
// preserving every other key exactly as it was. A missing or unreadable
// file starts from an empty object.
func (s fileConfigStore) SaveUIPrefs(cfg core.AppConfig) error {
	values := map[string]json.RawMessage{}
	var previous []byte
	if data, err := os.ReadFile(s.path); err == nil {
		if err := json.Unmarshal(data, &values); err == nil && values != nil {
			previous = data
		}
		if values == nil {
			// A stored "null" decodes to a nil map without an error;
			// assigning preferences into it would panic.
			values = map[string]json.RawMessage{}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	full, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	var encoded map[string]json.RawMessage
	if err := json.Unmarshal(full, &encoded); err != nil {
		return err
	}
	for _, key := range uiPrefKeys {
		if raw, ok := encoded[key]; ok {
			values[key] = raw
		} else {
			delete(values, key)
		}
	}
	data, err := json.MarshalIndent(values, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), configDirMode); err != nil {
		return err
	}
	// Keep the previous valid content as .bak, like SaveConfig does,
	// then replace atomically: a failed write (disk full, crash) must
	// leave the old preferences intact, not a truncated file.
	if previous != nil {
		_ = core.WriteFileAtomic(s.path+".bak", previous, 0o600)
	}
	return core.WriteFileAtomic(s.path, append(data, '\n'), 0o600)
}

func (s fileConfigStore) Location() string { return s.path }
