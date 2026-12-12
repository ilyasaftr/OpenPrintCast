package engine

import (
	"os"
	"path/filepath"

	"github.com/ilyasaftr/OpenPrintCast/internal/applog"
	"github.com/ilyasaftr/OpenPrintCast/internal/jobhistory"
)

// Paths names every file one run mode owns. Standalone (tray) mode
// keeps the historical per-user locations; service mode keeps everything
// machine-wide under %ProgramData%\OpenPrintCast so it works before any
// user signs in and one config serves every user.
type Paths struct {
	// config is the config.json path.
	Config string
	// logDir holds the rotating log files.
	LogDir string
	// history is the finished-jobs file.
	History string
}

// UserDataPaths is the standalone layout: config in the per-user config
// dir (%APPDATA%\OpenPrintCast), logs and job history in the per-user
// local data dir (%LOCALAPPDATA%\OpenPrintCast).
func UserDataPaths() Paths {
	logDir := applog.DefaultDir()
	return Paths{
		Config:  UserConfigPath(),
		LogDir:  logDir,
		History: filepath.Join(logDir, jobhistory.FileName),
	}
}

// ServiceDataDir is the machine-wide data directory for service mode:
// %ProgramData%\OpenPrintCast. ProgramData is only set on Windows; other
// platforms fall back to the temp dir so the paths stay well-formed for
// tests and `doctor` output (the service itself is Windows-only).
func ServiceDataDir() string {
	if base := os.Getenv("ProgramData"); base != "" {
		return filepath.Join(base, "OpenPrintCast")
	}
	return filepath.Join(os.TempDir(), "OpenPrintCast")
}

// ServiceDataPaths is the service-mode layout: config, logs and job
// history side by side in the machine-wide data directory.
func ServiceDataPaths() Paths {
	dir := ServiceDataDir()
	return Paths{
		Config:  filepath.Join(dir, ConfigFileName),
		LogDir:  dir,
		History: filepath.Join(dir, jobhistory.FileName),
	}
}

// PathsFor picks the layout for a run mode.
func PathsFor(serviceMode bool) Paths {
	if serviceMode {
		return ServiceDataPaths()
	}
	return UserDataPaths()
}
