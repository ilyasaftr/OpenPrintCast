package ipc

import (
	"fmt"
	"strings"

	"github.com/ilyasaftr/OpenPrintCast/internal/core"
)

// ConfigPatch is the subset of settings a client may change on the
// engine. Pointer fields distinguish "leave alone" from "set to zero".
// UI-only settings (language, last tab, update choices) are deliberately
// absent: they belong to the tray user's profile, not the machine.
type ConfigPatch struct {
	MaxRenderDPI        *int                `json:"max_render_dpi,omitempty"`
	ReversePageOrder    *bool               `json:"reverse_page_order,omitempty"`
	AutoRotateToFit     *bool               `json:"auto_rotate_to_fit,omitempty"`
	ShowVirtualPrinters *bool               `json:"show_virtual_printers,omitempty"`
	FolderEnabled       *bool               `json:"folder_enabled,omitempty"`
	FolderPath          *string             `json:"folder_path,omitempty"`
	NotifyOnFailure     *bool               `json:"notify_on_failure,omitempty"`
	VerboseLogging      *bool               `json:"verbose_logging,omitempty"`
	KeepJobHistory      *bool               `json:"keep_job_history,omitempty"`
	ReadSupplyLevels    *bool               `json:"read_supply_levels,omitempty"`
	Printers            []core.PrinterEntry `json:"printers,omitempty"`
}

// PatchFromConfig builds the patch that carries cfg's engine-owned
// settings; the tray sends it when a settings save happens in client
// mode.
func PatchFromConfig(cfg core.AppConfig) ConfigPatch {
	return ConfigPatch{
		MaxRenderDPI: &cfg.MaxRenderDPI, ReversePageOrder: &cfg.ReversePageOrder,
		AutoRotateToFit: &cfg.AutoRotateToFit, ShowVirtualPrinters: &cfg.ShowVirtualPrinters,
		FolderEnabled: &cfg.FolderEnabled, FolderPath: &cfg.FolderPath,
		NotifyOnFailure: &cfg.NotifyOnFailure, VerboseLogging: &cfg.VerboseLogging,
		KeepJobHistory: &cfg.KeepJobHistory, ReadSupplyLevels: &cfg.ReadSupplyLevels,
		Printers: cfg.Printers,
	}
}

func PatchForKey(key, value string) (ConfigPatch, error) {
	boolValue := func() (*bool, error) {
		switch strings.ToLower(value) {
		case "true", "on", "yes", "1":
			v := true
			return &v, nil
		case "false", "off", "no", "0":
			v := false
			return &v, nil
		}
		return nil, &Error{Code: "bad_request",
			Message: fmt.Sprintf("%s expects true or false, got %q", key, value)}
	}
	var patch ConfigPatch
	var err error
	switch key {
	case "max_render_dpi":
		var dpi int
		if _, err := fmt.Sscanf(value, "%d", &dpi); err != nil {
			return patch, &Error{Code: "bad_request",
				Message: fmt.Sprintf("max_render_dpi expects a number, got %q", value)}
		}
		patch.MaxRenderDPI = &dpi
	case "reverse_page_order":
		patch.ReversePageOrder, err = boolValue()
	case "auto_rotate_to_fit":
		patch.AutoRotateToFit, err = boolValue()
	case "show_virtual_printers":
		patch.ShowVirtualPrinters, err = boolValue()
	case "folder_enabled":
		patch.FolderEnabled, err = boolValue()
	case "folder_path":
		patch.FolderPath = &value
	case "notify_on_failure":
		patch.NotifyOnFailure, err = boolValue()
	case "verbose_logging":
		patch.VerboseLogging, err = boolValue()
	case "keep_job_history":
		patch.KeepJobHistory, err = boolValue()
	case "read_supply_levels":
		patch.ReadSupplyLevels, err = boolValue()
	default:
		return patch, &Error{Code: "bad_request", Message: fmt.Sprintf(
			"unknown or read-only config key %q (writable: max_render_dpi, reverse_page_order, "+
				"auto_rotate_to_fit, show_virtual_printers, folder_enabled, folder_path, "+
				"notify_on_failure, verbose_logging, keep_job_history, read_supply_levels)", key)}
	}
	return patch, err
}
