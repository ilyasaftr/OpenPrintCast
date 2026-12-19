package main

import (
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Settings navigation metrics: the sidebar is a narrow list at the leading
// edge, as in System Settings, with the chosen section's groups beside it.
const (
	settingsSidebarWidth = 176
	settingsSidebarIcon  = 16
)

// Section IDs; they are also the config values of the remembered section.
const (
	sectionGeneral  = "general"
	sectionPrinting = "printing"
	sectionNetwork  = "network"
	sectionUpdates  = "updates"
	sectionAbout    = "about"
)

// settingsSection is one entry of the Settings sidebar and the groups of
// its pane, in the order they are drawn.
type settingsSection struct {
	id     string
	label  string
	icon   *ui.SVG
	groups []func()
}

// settingsSections lists the sections in sidebar order.
func (a *bridgeApp) settingsSections() []settingsSection {
	return []settingsSection{
		{sectionGeneral, "General", slidersIcon, []func(){a.languageGroup, a.startupGroup, a.notificationsGroup, a.historyGroup}},
		{sectionPrinting, "Printing", printerIcon, []func(){a.printingSettingsGroup}},
		{sectionNetwork, "Network", globeIcon, []func(){a.computerGroup, a.networkGroup}},
		{sectionUpdates, "Updates", downloadIcon, []func(){a.updatesGroup}},
		{sectionAbout, "About", infoIcon, []func(){a.aboutGroup, a.diagnosticsGroup}},
	}
}

// sectionIDOrDefault is id when it names a section, else the first one, so
// an empty or hand-edited stored value still opens a page.
func sectionIDOrDefault(id string) string {
	switch id {
	case sectionGeneral, sectionPrinting, sectionNetwork, sectionUpdates, sectionAbout:
		return id
	}
	return sectionGeneral
}

// viewSettings is the sidebar of sections beside the pane of the chosen
// one. Every change applies and saves at once, with no Apply button.
func (a *bridgeApp) viewSettings() {
	sections := a.settingsSections()
	a.settingsSection = sectionIDOrDefault(a.settingsSection)
	ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Gap(sectionGap), style.Align(style.Stretch)).Children(func() {
		a.settingsSidebar(sections)
		a.settingsPane(sections)
	})
	a.rememberSettingsSection()
}

// settingsSidebar is the list of sections; the Updates one carries the same
// mark as the Settings tab while an update is on offer.
func (a *bridgeApp) settingsSidebar(sections []settingsSection) {
	c := ui.Current()
	offer := a.updates().Status().Notable()
	ui.Sidebar(a.sectionSignal(), func() {
		for _, s := range sections {
			a.settingsSidebarItem(s, offer && s.id == sectionUpdates)
		}
	}).Style(style.Width(settingsSidebarWidth), style.NoShrink(true)).Label(localize(c.Locale(), "Settings sections")).OnChange(func() {
		a.settingsSection = sectionIDOrDefault(a.sectionSignal().Peek())
		a.rememberSettingsSection()
	})
}

func (a *bridgeApp) settingsSidebarItem(s settingsSection, marked bool) {
	c := ui.Current()
	label := localize(c.Locale(), s.label)
	item := ui.SidebarItem(s.id, s.icon, label)
	if !marked {
		return
	}
	item.Label(tabAccessibleName(tabItem{label: label, badge: 1, badgeName: localizedBadgeName(c.Locale(), updateBadgeName)})).Children(func() {
		countBadge(1)
	})
}

// settingsPane shows the groups of the chosen section in a column at a
// readable width beside the sidebar, scrolling only when they do not fit.
// The automatic margins center the column in the pane: on a wide or
// maximized window the settings sit in the middle at their readable width
// rather than clinging to the sidebar with blank space beside them.
func (a *bridgeApp) settingsPane(sections []settingsSection) {
	ui.ScrollView().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
		// The pane remakes when the sidebar choice changes; the sidebar
		// itself stays mounted and keeps keyboard focus.
		ui.DynamicOn(a.sectionSignal().Get, func(section string) {
			ui.Column().Key("settings-section-"+section).Style(style.MaxWidth(settingsWidth), style.Width(style.Percent(100)), style.AlignSelf(style.Stretch), style.Margin(0, style.AutoMargin), style.Gap(controlGap)).Children(func() {
				for _, s := range sections {
					if s.id != section {
						continue
					}
					for i, group := range s.groups {
						if i > 0 {
							groupSpacer()
						}
						group()
					}
				}
			})
		})
	})
}

// rememberSettingsSection saves the chosen section when it differs from the
// stored one, so the page reopens where it was left.
func (a *bridgeApp) rememberSettingsSection() {
	if a.settingsSection == a.cfg.LastSettingsSection {
		return
	}
	a.cfg.LastSettingsSection = a.settingsSection
	a.saveConfig("save settings section")
}
