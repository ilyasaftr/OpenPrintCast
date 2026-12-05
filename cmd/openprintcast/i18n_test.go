package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/ilyasaftr/OpenPrintCast/cmd/openprintcast/locales"
)

func TestLanguageCatalogCoversTheTopTwentyLocales(t *testing.T) {
	want := []string{
		"en", "ar", "arz", "bn", "de", "es", "fr", "ha", "hi", "id",
		"ja", "mr", "pcm", "pt-BR", "ru", "te", "tr", "ur", "vi", "zh-Hans",
	}
	got := locales.Catalog.Languages()
	for i := range got {
		got[i] = strings.TrimSpace(got[i])
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("catalog languages = %v, want %v", got, want)
	}

	choiceTags := make([]string, 0, len(languageChoices)-1)
	for _, choice := range languageChoices {
		if choice.id != "system" {
			choiceTags = append(choiceTags, choice.tag)
		}
	}
	if len(choiceTags) != len(want) {
		t.Fatalf("language choices = %v, want twenty locales", choiceTags)
	}

	for source, spec := range messageSpecs {
		for _, tag := range want {
			if _, _, ok := locales.Catalog.Message(tag, spec.key); !ok {
				t.Errorf("%s has no catalog entry for %q", tag, source)
			}
		}
	}
	sourceKeys := catalogKeys(t, "locales/en.json")
	for _, tag := range want[1:] {
		keys := catalogKeys(t, "locales/"+tag+".json")
		for key := range sourceKeys {
			if _, ok := keys[key]; !ok {
				t.Errorf("%s is missing translation for %q", tag, key)
			}
		}
	}
	if got := locales.Catalog.Format("pcm", messageSpecs["No printers found. Add a printer in Windows Settings, or show virtual printers."].key, nil); got != "No printer dey. Add one for Windows Settings, or show virtual printers." {
		t.Fatalf("Nigerian Pidgin translation = %q", got)
	}
}

func catalogKeys(t *testing.T, path string) map[string]json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var catalog map[string]json.RawMessage
	if err := json.Unmarshal(data, &catalog); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	keys := make(map[string]json.RawMessage)
	for key, value := range catalog {
		if key != "@@locale" && !strings.HasPrefix(key, "@") {
			keys[key] = value
		}
	}
	return keys
}

func TestLocaleResolutionAndFormatting(t *testing.T) {
	for locale, want := range map[string]string{
		"zh-Hans": "zh", "zh-CN": "zh", "pt-BR": "pt", "id-ID": "id", "de-DE": "de",
		"ja-JP": "ja", "arz-EG": "arz",
	} {
		if got := languageID(locale); got != want {
			t.Errorf("languageID(%q) = %q, want %q", locale, got, want)
		}
	}
	if got := localizeFormat("es", "Sharing %d of %d", 2, 4); got != "Compartiendo 2 de 4" {
		t.Fatalf("localized format = %q", got)
	}
	if got := localizedStatus("fr", "Sharing 2 of 4 · Needs attention"); !strings.Contains(got, "2") || !strings.Contains(got, "4") {
		t.Fatalf("localized status = %q", got)
	}
	if got := localizeFormat("ru", "%d new failure", 5); !strings.Contains(got, "новых ошибок") {
		t.Fatalf("plural failure badge = %q", got)
	}
	if got := localizedScanText("es", "2 new printers added, 1 removed"); !strings.Contains(got, "impresoras nuevas") {
		t.Fatalf("localized scan result = %q", got)
	}
	if got := localizedUpdateText("es", "Version 1.2.3 is available. Last checked 5 minutes ago."); !strings.HasPrefix(got, "La versión 1.2.3 está disponible.") {
		t.Fatalf("localized update status = %q", got)
	}
	if got := localizedJobToast("fr", "Cleared 2 finished jobs, but couldn't erase the saved history"); !strings.Contains(got, "tâches terminées") || !strings.Contains(got, "historique") {
		t.Fatalf("localized job toast = %q", got)
	}
	if got := localizedVirtualCaption("es", true, "software driver"); !strings.Contains(got, "Configurado por ti") || !strings.Contains(got, "software driver") {
		t.Fatalf("localized virtual printer caption = %q", got)
	}
	if got := normalizeLanguage("not-supported"); got != "system" {
		t.Fatalf("unsupported language normalized to %q", got)
	}
	for _, id := range []string{"ur", "de", "ja", "pcm", "arz", "mr", "vi", "te", "ha", "tr"} {
		if got := normalizeLanguage(id); got != id {
			t.Errorf("normalizeLanguage(%q) = %q", id, got)
		}
		if got := languageID(id); got != id {
			t.Errorf("languageID(%q) = %q", id, got)
		}
		if got := localeTag(id); got != id {
			t.Errorf("localeTag(%q) = %q", id, got)
		}
	}
}
