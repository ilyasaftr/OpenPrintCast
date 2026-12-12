package engine

import (
	"github.com/ilyasaftr/OpenPrintCast/internal/core"
	"github.com/ilyasaftr/OpenPrintCast/internal/winspool"
)

// RenderSettingsSetter is implemented by spooler backends that take
// render settings; other backends simply ignore them.
type RenderSettingsSetter interface {
	SetRenderSettings(winspool.RenderSettings)
}

// SupplyReadingSetter is implemented by spooler backends that can read
// supply levels from the printers; other backends ignore the setting.
type SupplyReadingSetter interface {
	SetReadSupplyLevels(bool)
}

// ApplyReadSupplyLevels hands the Read ink and toner levels setting to the
// backend, which sends no SNMP traffic while it is off.
func ApplyReadSupplyLevels(backend winspool.Backend, cfg core.AppConfig) {
	if setter, ok := backend.(SupplyReadingSetter); ok {
		setter.SetReadSupplyLevels(cfg.ReadSupplyLevels)
	}
}

// RenderSettingsFrom maps the persisted render options to the backend's.
func RenderSettingsFrom(cfg core.AppConfig) winspool.RenderSettings {
	return winspool.RenderSettings{
		MaxDPI: cfg.MaxRenderDPI, ReversePages: cfg.ReversePageOrder, AutoRotateToFit: cfg.AutoRotateToFit,
	}
}
