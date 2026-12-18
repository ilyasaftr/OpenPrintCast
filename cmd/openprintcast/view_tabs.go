package main

import (
	"fmt"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// Tab bar metrics, as the toolkit's own tabs: 8 above and below the
// label, 12 beside it, a 2 high underline on the chosen tab inset by 6.
const (
	tabGap            = 4
	tabPaddingV       = 8
	tabPaddingH       = 12
	tabUnderline      = 2
	tabUnderlineInset = 6
	tabSelectedWeight = 600
	tabBadgeGap       = 6
	badgeSize         = 18
	badgePaddingH     = 5
	badgeFontSize     = 11
	badgeMaxCount     = 99
)

// tabItem is one tab: its label, the number its badge shows (none for 0)
// and what that number counts, as assistive technology says it.
type tabItem struct {
	label     string
	badge     int
	badgeName string
}

// tabAccessibleName is what assistive technology reads for a tab; the badge
// count is part of it, so the number is never visible only.
func tabAccessibleName(item tabItem) string {
	if item.badge <= 0 {
		return item.label
	}
	return item.label + ", " + item.badgeName
}

// badgeText is the count as the badge shows it, capped so it stays small.
func badgeText(count int) string {
	if count > badgeMaxCount {
		return fmt.Sprintf("%d+", badgeMaxCount)
	}
	return fmt.Sprint(count)
}

// appTabs is the tab bar: the toolkit's ui.Tabs look with room for a count
// badge beside a label, which ui.Tabs (labels only) cannot hold. It keeps
// the toolkit's behavior (click, arrows, Home and End, one Tab stop) by
// building on ui.TabsBase. A user choice writes the signal; onChange then
// syncs the app field and remakes the body with the chosen page.
func appTabs(selected *ui.Signal[int], items []tabItem, onChange func()) {
	tabs := ui.TabsBase(selected)
	tabs.List.Style(s.Gap(tabGap)).Children(func() {
		for i, item := range items {
			appTab(tabs.Tab(), item, i == selected.Peek())
		}
	}).OnChange(onChange)
}

// appTab styles one tab: muted until chosen or hovered, the chosen one in
// full text color, semibold and underlined in the accent.
func appTab(tab ui.Element, item tabItem, chosen bool) {
	c := ui.Current()
	t := currentTheme()
	item.label = localize(c.Locale(), item.label)
	item.badgeName = localizedBadgeName(c.Locale(), item.badgeName)
	attrs := []s.Attr{
		s.Padding(tabPaddingV, tabPaddingH), s.Gap(tabBadgeGap),
		s.TextColor(s.Palette.TextMuted), s.Hover(s.TextColor(s.Palette.Text)),
	}
	if chosen {
		attrs = append(attrs, s.TextColor(s.Palette.Text), s.FontWeight(tabSelectedWeight))
	}
	tab.Style(attrs...).FocusRing(false).Label(tabAccessibleName(item))
	tab.DrawOver(func(p *ui.Painter, r ui.Rect) {
		if chosen {
			p.Fill(ui.Rect{X: r.X + tabUnderlineInset, Y: r.Y + r.H - tabUnderline, W: r.W - 2*tabUnderlineInset, H: tabUnderline},
				tabUnderlineColor(t), tabUnderline/2)
		}
		if tab.FocusVisible() {
			p.FocusRing(r, t.Radius)
		}
	})
	tab.Children(func() {
		translatedText(item.label).Style(s.SingleLine(true))
		if item.badge > 0 {
			countBadge(item.badge)
		}
	})
}

// tabUnderlineColor is the chosen tab's underline: the accent, faded to
// muted text in a window that is not the active one, as the toolkit's do.
// It is read at paint time inside DrawOver, so it follows activation.
func tabUnderlineColor(t *ui.Theme) s.Color {
	c := ui.Current()
	if c.WindowActive().Peek() {
		return t.Accent
	}
	return t.TextMuted
}

// countBadge is the red capsule with a number. The number, not the color,
// carries the meaning; the fill only has to stand out.
func countBadge(count int) {
	fill, text := badgeColors(currentTheme())
	ui.Box().Style(s.Height(badgeSize), s.MinWidth(badgeSize), s.Padding(0, badgePaddingH), s.Radius(fullyRounded), s.Background(fill), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
		ui.Text(badgeText(count)).Style(s.FontSize(badgeFontSize), s.FontWeight(s.Bold), s.TextColor(text), s.SingleLine(true))
	})
}

// tabItems lists the tabs, the Jobs one carrying its unseen failures and
// the Settings one a mark while an update is on offer.
func (a *bridgeApp) tabItems() []tabItem {
	items := []tabItem{{label: "Printers"}, {label: "Jobs"}, {label: "Settings"}}
	if a.failures != nil {
		unseen := a.failures.Unseen()
		items[tabJobs].badge, items[tabJobs].badgeName = unseen, plural(unseen, "new failure")
	}
	if a.updates().Status().Notable() {
		items[tabSettings].badge, items[tabSettings].badgeName = 1, updateBadgeName
	}
	return items
}

// viewTabs shows the tab bar. A failure counts as seen once the Jobs page
// is the one shown, so nothing is unseen there.
func (a *bridgeApp) viewTabs() {
	a.markFailuresSeenOnJobsTab()
	appTabs(a.tabSignal(), a.tabItems(), func() {
		a.setTab(a.tabSignal().Peek())
	})
}

// markFailuresSeenOnJobsTab clears the unseen failures while the Jobs tab
// is chosen.
func (a *bridgeApp) markFailuresSeenOnJobsTab() {
	if a.failures != nil && a.tab == tabJobs {
		a.failures.MarkSeen()
	}
}
