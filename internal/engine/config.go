package engine

import (
	"log/slog"
	"os"
	"path/filepath"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// ConfigFileName is the JSON settings file. It lives in the per-user
// config directory — %APPDATA%\OpenPrintCast on Windows, ~/.config on
// Linux — never beside the executable, which may not be writable
// (Program Files) and should stay clean of state.
const ConfigFileName = "config.json"

// ConfigDirMode is the permission of the created config directory.
const ConfigDirMode = 0o755

// legacyConfigPath is the pre-0.2.x location beside the executable,
// honoured once for migration and then abandoned.
func legacyConfigPath() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(exe), ConfigFileName)
}

// UserConfigPath resolves where settings load from and save to, creating the
// directory. Falls back to the temp dir only when no config home exists.
func UserConfigPath() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		dir = os.TempDir()
	}
	dir = filepath.Join(dir, "OpenPrintCast")
	if err := os.MkdirAll(dir, ConfigDirMode); err != nil {
		return filepath.Join(os.TempDir(), ConfigFileName)
	}
	return filepath.Join(dir, ConfigFileName)
}

// LoadConfigFile reads the per-user config, migrating the legacy exe-side file
// once: if the new path is missing but the legacy one exists, its values
// are adopted and immediately re-saved to the new location. A missing file
// is normal on first run, never an error.
func LoadConfigFile(path string) core.AppConfig {
	if _, err := os.Stat(path); err == nil {
		return loadExistingConfig(path)
	}
	return migrateLegacyConfig(path)
}

// loadExistingConfig loads the config at path, restoring it from its backup
// when the file is unreadable (and re-saving so the main file is valid
// again). If nothing is recoverable it falls back to the defaults.
func loadExistingConfig(path string) core.AppConfig {
	cfg, recovered, err := core.LoadConfigRecovering(path)
	if err != nil {
		slog.Default().With("component", "config").Warn("unreadable config, using defaults", "path", path, "err", err)
		return core.DefaultConfig()
	}
	if recovered {
		slog.Default().With("component", "config").Warn("config was unreadable; restored from backup", "path", path)
		if err := cfg.SaveConfig(path); err != nil {
			slog.Default().With("component", "config").Warn("could not rewrite restored config", "path", path, "err", err)
		}
	}
	return cfg
}

// migrateLegacyConfig adopts the legacy exe-side config, if any, saving it
// to path. Without a usable legacy file it returns the defaults.
func migrateLegacyConfig(path string) core.AppConfig {
	if legacy := legacyConfigPath(); legacy != "" && legacy != path {
		if _, err := os.Stat(legacy); err == nil {
			if cfg, err := core.LoadConfig(legacy); err == nil {
				cfg.SaveConfig(path)
				slog.Default().With("component", "config").Info("migrated config", "from", legacy, "path", path)
				return cfg
			}
		}
	}
	return core.DefaultConfig()
}
