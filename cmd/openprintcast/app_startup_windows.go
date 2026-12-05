//go:build windows

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"golang.org/x/sys/windows/registry"
)

const (
	legacyStartupValue = "OpenPrintCast"
	myGoStartupValue   = "io.github.ilyasaftr.openprintcast"
	loginRunKey        = `Software\Microsoft\Windows\CurrentVersion\Run`
	loginApprovedKey   = `Software\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
	loginStartupArg    = "--mygo-opened-at-login"
)

// migrateLegacyStartupEntry moves the plain-go-build Run value to MyGo's
// package identifier after an updater-enabled install, preserving a
// Task-Manager-disabled state.
func migrateLegacyStartupEntry() error {
	if !usesMyGoUpdater() {
		return nil
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	want := `"` + exe + `" ` + loginStartupArg

	run, err := registry.OpenKey(registry.CURRENT_USER, loginRunKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer run.Close()

	legacy, _, err := run.GetStringValue(legacyStartupValue)
	if errors.Is(err, registry.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !strings.EqualFold(strings.TrimSpace(legacy), want) {
		return nil
	}

	approved, approvedErr := registry.OpenKey(registry.CURRENT_USER, loginApprovedKey, registry.QUERY_VALUE|registry.SET_VALUE)
	if approvedErr == nil {
		defer approved.Close()
	} else if !errors.Is(approvedErr, registry.ErrNotExist) {
		return approvedErr
	}
	var oldState []byte
	if approved != 0 {
		oldState, _, approvedErr = approved.GetBinaryValue(legacyStartupValue)
		if approvedErr != nil && !errors.Is(approvedErr, registry.ErrNotExist) {
			return approvedErr
		}
	}

	newCommand, _, newErr := run.GetStringValue(myGoStartupValue)
	switch {
	case errors.Is(newErr, registry.ErrNotExist):
		if err := mygo.App.SetOpenAtLogin(true); err != nil {
			return err
		}
		if len(oldState) > 0 && oldState[0]&1 != 0 {
			key, _, err := registry.CreateKey(registry.CURRENT_USER, loginApprovedKey, registry.SET_VALUE)
			if err != nil {
				_ = mygo.App.SetOpenAtLogin(false)
				return err
			}
			if err := key.SetBinaryValue(myGoStartupValue, oldState); err != nil {
				_ = key.Close()
				_ = mygo.App.SetOpenAtLogin(false)
				return err
			}
			_ = key.Close()
		}
	case newErr != nil:
		return newErr
	case !strings.EqualFold(strings.TrimSpace(newCommand), want):
		return nil
	}

	if err := run.DeleteValue(legacyStartupValue); err != nil && !errors.Is(err, registry.ErrNotExist) {
		return err
	}
	if approved != 0 {
		if err := approved.DeleteValue(legacyStartupValue); err != nil && !errors.Is(err, registry.ErrNotExist) {
			return err
		}
	}
	return nil
}
