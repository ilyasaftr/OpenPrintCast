package main

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/ilyasaftr/OpenPrintCast/cmd/openprintcast/locales"
)

type languageChoice struct {
	id    string
	tag   string
	label string
}

// Ordered by total native- and second-language speakers, using the 2025 ranking.
var languageChoices = []languageChoice{
	{id: "system", label: "System default"},
	{id: "en", tag: "en", label: "English"},
	{id: "zh", tag: "zh-Hans", label: "简体中文"},
	{id: "hi", tag: "hi", label: "हिन्दी"},
	{id: "es", tag: "es", label: "Español"},
	{id: "ar", tag: "ar", label: "العربية"},
	{id: "fr", tag: "fr", label: "Français"},
	{id: "bn", tag: "bn", label: "বাংলা"},
	{id: "pt", tag: "pt-BR", label: "Português (Brasil)"},
	{id: "ru", tag: "ru", label: "Русский"},
	{id: "id", tag: "id", label: "Bahasa Indonesia"},
	{id: "ur", tag: "ur", label: "اردو"},
	{id: "de", tag: "de", label: "Deutsch"},
	{id: "ja", tag: "ja", label: "日本語"},
	{id: "pcm", tag: "pcm", label: "Naijá (Nigerian Pidgin)"},
	{id: "arz", tag: "arz", label: "العربية المصرية"},
	{id: "mr", tag: "mr", label: "मराठी"},
	{id: "vi", tag: "vi", label: "Tiếng Việt"},
	{id: "te", tag: "te", label: "తెలుగు"},
	{id: "ha", tag: "ha", label: "Hausa"},
	{id: "tr", tag: "tr", label: "Türkçe"},
}

func normalizeLanguage(id string) string {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, choice := range languageChoices {
		if id == choice.id {
			return choice.id
		}
	}
	return "system"
}

func localeTag(id string) string {
	for _, choice := range languageChoices {
		if choice.id == normalizeLanguage(id) {
			return choice.tag
		}
	}
	return ""
}

func languageID(locale string) string {
	locale = strings.ToLower(strings.TrimSpace(locale))
	if i := strings.IndexAny(locale, "-_"); i >= 0 {
		locale = locale[:i]
	}
	for _, choice := range languageChoices {
		if choice.id == locale {
			return choice.id
		}
	}
	return "en"
}

func localize(locale, source string) string {
	spec, ok := messageSpecs[source]
	if !ok || spec.args != 0 {
		return source
	}
	return locales.Catalog.Format(locale, spec.key, nil)
}

func localizeFormat(locale, source string, args ...any) string {
	spec, ok := messageSpecs[source]
	if !ok {
		return fmt.Sprintf(source, args...)
	}
	if len(args) != spec.args {
		return source
	}
	values := make(map[string]any, len(args))
	for i, value := range args {
		values["arg"+strconv.Itoa(i+1)] = value
	}
	return locales.Catalog.Format(locale, spec.key, values)
}

func localizedBadgeName(locale, text string) string {
	fields := strings.Fields(text)
	if len(fields) == 3 && fields[1] == "new" && strings.HasPrefix(fields[2], "failure") {
		if count, err := strconv.Atoi(fields[0]); err == nil {
			return localizeFormat(locale, "%d new failure", count)
		}
	}
	return localize(locale, text)
}

func localizedUpdateText(locale, text string) string {
	if base, last, ok := strings.Cut(text, ". "+lastCheckedPrefix); ok {
		text = localizedUpdateMessage(locale, base+".") + " " + localize(locale, "Last checked") + " " + last
		return text
	}
	if strings.HasPrefix(text, lastCheckedPrefix) {
		return localize(locale, "Last checked") + " " + strings.TrimPrefix(text, lastCheckedPrefix)
	}
	return localizedUpdateMessage(locale, text)
}

func localizedUpdateMessage(locale, text string) string {
	if version, ok := strings.CutPrefix(text, "Version "); ok {
		if version, found := strings.CutSuffix(version, " is available"); found {
			return localizeFormat(locale, "Version %s is available.", version)
		}
		if version, found := strings.CutSuffix(version, " is available."); found {
			return localizeFormat(locale, "Version %s is available.", version)
		}
		if version, found := strings.CutSuffix(version, " is available (skipped)."); found {
			return localizeFormat(locale, "Version %s is available (skipped).", version)
		}
	}
	return localize(locale, text)
}

func localizedScanText(locale, text string) string {
	switch text {
	case scanBusyText, scanFailedText, scanNoChangeText, scanNoneText:
		return localize(locale, text)
	}
	if addedText, removedText, ok := strings.Cut(text, ", "); ok {
		if added, ok := scanCount(addedText, "printer", "printers", "added"); ok {
			if removed, ok := scanCount(removedText, "printer", "printers", "removed"); ok {
				return localizeFormat(locale, "%d new printer added", added) + ", " +
					localizeFormat(locale, "%d printer removed", removed)
			}
		}
	}
	if count, ok := scanCount(text, "printer", "printers", "added"); ok {
		return localizeFormat(locale, "%d new printer added", count)
	}
	if count, ok := scanCount(text, "printer", "printers", "removed"); ok {
		return localizeFormat(locale, "%d printer removed", count)
	}
	return localize(locale, text)
}

func localizedJobToast(locale, text string) string {
	switch text {
	case "Clearing finished jobs needs administrator rights. Run OpenPrintCast as administrator.",
		"Couldn't clear the finished jobs. They are still listed.",
		"Restoring finished jobs needs administrator rights. Run OpenPrintCast as administrator.",
		"Couldn't restore the finished jobs.":
		return localize(locale, text)
	}
	if name, ok := strings.CutPrefix(text, "Cancelling “"); ok {
		if name, ok := strings.CutSuffix(name, "”…"); ok {
			return localizeFormat(locale, "Cancelling “%s”…", name)
		}
	}
	for _, item := range []struct {
		prefix, template, errorSuffix string
	}{
		{"Cleared ", "Cleared %d finished job", ", but couldn't erase the saved history"},
		{"Restored ", "Restored %d finished job", ", but couldn't save them to the history file"},
	} {
		if rest, ok := strings.CutPrefix(text, item.prefix); ok {
			countText, suffix, _ := strings.Cut(rest, ", ")
			fields := strings.Fields(countText)
			if len(fields) == 3 && fields[1] == "finished" && (fields[2] == "job" || fields[2] == "jobs") {
				if count, err := strconv.Atoi(fields[0]); err == nil {
					result := localizeFormat(locale, item.template, count)
					if suffix != "" {
						result += localize(locale, item.errorSuffix)
					}
					return result
				}
			}
		}
	}
	return localize(locale, text)
}

func localizedCompatibilityDetail(locale string, gaps []string) string {
	var names []string
	for _, requirement := range missingRequirements(gaps) {
		names = append(names, localize(locale, requirement.inline))
	}
	var list string
	switch len(names) {
	case 0:
		return ""
	case 1:
		list = names[0]
	case 2:
		list = localizeFormat(locale, "%s and %s", names[0], names[1])
	default:
		list = localizeFormat(locale, "%s, %s and %s", names[0], names[1], names[2])
	}
	return localizeFormat(locale, "AirPrint needs the printer driver to report paper sizes, page orientation and print resolution. This driver didn't report: %s. %s",
		list, localize(locale, compatNextStep))
}

func localizedRequirementStatus(locale string, requirement compatRequirement, missing bool) string {
	template := "%s: reported"
	if missing {
		template = "%s: not reported"
	}
	return localizeFormat(locale, template, localize(locale, requirement.title))
}

func localizedVirtualCaption(locale string, overridden bool, reason string) string {
	switch {
	case overridden && reason != "":
		return localizeFormat(locale, "Set by you. Detected: %s.", reason)
	case overridden:
		return localize(locale, "Set by you.")
	case reason != "":
		return localizeFormat(locale, "Detected automatically: %s.", reason)
	default:
		return localize(locale, "Detected automatically.")
	}
}

func scanCount(text, singular, plural, action string) (int, bool) {
	fields := strings.Fields(text)
	if len(fields) == 2 && fields[1] == action {
		count, err := strconv.Atoi(fields[0])
		return count, err == nil
	}
	if len(fields) == 4 && fields[1] == "new" && fields[3] == action {
		count, err := strconv.Atoi(fields[0])
		return count, err == nil && (fields[2] == singular || fields[2] == plural)
	}
	if len(fields) != 3 || fields[2] != action {
		return 0, false
	}
	count, err := strconv.Atoi(fields[0])
	return count, err == nil && (fields[1] == singular || fields[1] == plural)
}

func localizedStatus(locale, status string) string {
	attention := strings.HasSuffix(status, netAttentionSuffix)
	base := strings.TrimSuffix(status, netAttentionSuffix)
	if strings.HasPrefix(base, "Sharing ") {
		sharedText, totalText, ok := strings.Cut(strings.TrimPrefix(base, "Sharing "), " of ")
		if ok {
			shared, errShared := strconv.Atoi(sharedText)
			total, errTotal := strconv.Atoi(strings.TrimSpace(totalText))
			if errShared == nil && errTotal == nil {
				base = localizeFormat(locale, "Sharing %d of %d", shared, total)
			}
		}
	} else {
		base = localize(locale, base)
	}
	if attention {
		return base + " · " + localize(locale, "Needs attention")
	}
	return base
}

func localizedNetworkBanner(locale string, banner networkBanner) networkBanner {
	banner.Headline = localize(locale, banner.Headline)
	switch {
	case strings.HasPrefix(banner.Body, "The Windows Firewall rule “"):
		if rule, ok := strings.CutPrefix(banner.Body, "The Windows Firewall rule “"); ok {
			if name, found := strings.CutSuffix(rule, "” is blocking port 631. Turn that rule off in Windows Security, then check again."); found {
				banner.Body = localizeFormat(locale,
					"The Windows Firewall rule “%s” is blocking port 631. Turn that rule off in Windows Security, then check again.", name)
				return banner
			}
		}
	case strings.HasPrefix(banner.Body, "Port 631 is already in use by "):
		if owner, ok := strings.CutPrefix(banner.Body, "Port 631 is already in use by "); ok {
			if owner, found := strings.CutSuffix(owner, ". Quit that program, then check again."); found {
				banner.Body = localizeFormat(locale, "Port 631 is already in use by %s. Quit that program, then check again.", owner)
				return banner
			}
		}
	case strings.HasPrefix(banner.Body, "Couldn't start listening: "):
		if reason, ok := strings.CutPrefix(banner.Body, "Couldn't start listening: "); ok {
			if reason, found := strings.CutSuffix(reason, ". Quit any program that uses port 631, then check again."); found {
				banner.Body = localizeFormat(locale, "Couldn't start listening: %s. Quit any program that uses port 631, then check again.", reason)
				return banner
			}
		}
	}
	banner.Body = localize(locale, banner.Body)
	return banner
}

func localizedConnectionLine(locale, host, ip string, port int) string {
	if ip == "" {
		return localize(locale, "Not connected to a network")
	}
	return localizeFormat(locale,
		"Visible on your network as %s (%s:%d). On iPhone, iPad, Mac or Android, choose Print, then pick the printer.",
		host, ip, port)
}

func localizedSharedSummary(locale string, shared, total int) string {
	return localizeFormat(locale, "%d of %d shared", shared, total)
}

func languageLabels(locale string) []string {
	labels := make([]string, 0, len(languageChoices))
	for _, choice := range languageChoices {
		labels = append(labels, localize(locale, choice.label))
	}
	return labels
}

func languageChoiceLabel(id string) string {
	id = normalizeLanguage(id)
	for _, choice := range languageChoices {
		if choice.id == id {
			return choice.label
		}
	}
	return "System default"
}

func languageIDForLabel(locale, label string) string {
	for _, choice := range languageChoices {
		if localize(locale, choice.label) == label {
			return choice.id
		}
	}
	return "system"
}
