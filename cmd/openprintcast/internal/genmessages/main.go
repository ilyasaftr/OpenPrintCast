package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/format"
	"os"
	"sort"
	"strings"

	"github.com/egoist/mygo/i18n"
)

type metadata struct {
	Description  string                     `json:"description"`
	Placeholders map[string]json.RawMessage `json:"placeholders"`
}

type entry struct {
	source string
	key    string
	args   int
}

func main() {
	if err := generate(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func generate() error {
	raw, err := os.ReadFile("locales/en.json")
	if err != nil {
		return err
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return fmt.Errorf("decode locales/en.json: %w", err)
	}
	var lang string
	if err := json.Unmarshal(values["@@locale"], &lang); err != nil || lang != "en" {
		return fmt.Errorf("locales/en.json must declare @@locale en")
	}

	var entries []entry
	seen := make(map[string]string)
	for key, rawMessage := range values {
		if strings.HasPrefix(key, "@") {
			continue
		}
		if _, ok := values["@"+key]; !ok {
			return fmt.Errorf("locales/en.json: %q has no metadata or source description", key)
		}
		var meta metadata
		if err := json.Unmarshal(values["@"+key], &meta); err != nil {
			return fmt.Errorf("locales/en.json: decode metadata for %q: %w", key, err)
		}
		if meta.Description == "" {
			return fmt.Errorf("locales/en.json: %q has no source description", key)
		}
		if other, ok := seen[meta.Description]; ok {
			return fmt.Errorf("locales/en.json: %q and %q share source description %q", other, key, meta.Description)
		}
		seen[meta.Description] = key
		var message string
		if err := json.Unmarshal(rawMessage, &message); err != nil {
			return fmt.Errorf("locales/en.json: %q must be a string", key)
		}
		if err := checkArguments(key, message, meta.Placeholders); err != nil {
			return err
		}
		entries = append(entries, entry{source: meta.Description, key: key, args: len(meta.Placeholders)})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].source < entries[j].source })

	var source bytes.Buffer
	source.WriteString("// Code generated from locales/en.json; DO NOT EDIT.\npackage main\n\ntype messageSpec struct {\n\tkey string\n\targs int\n}\n\nvar messageSpecs = map[string]messageSpec{\n")
	for _, item := range entries {
		fmt.Fprintf(&source, "\t%q: {key: %q, args: %d},\n", item.source, item.key, item.args)
	}
	source.WriteString("}\n")
	formatted, err := format.Source(source.Bytes())
	if err != nil {
		return fmt.Errorf("format generated message lookup: %w", err)
	}
	return os.WriteFile("message_keys_gen.go", formatted, 0o644)
}

func checkArguments(key, message string, placeholders map[string]json.RawMessage) error {
	parsed, err := i18n.ParseMessage(message)
	if err != nil {
		return fmt.Errorf("locales/en.json: %q does not parse: %w", key, err)
	}
	args := parsed.Args()
	if len(args) != len(placeholders) {
		return fmt.Errorf("locales/en.json: %q declares %d placeholders but uses %d", key, len(placeholders), len(args))
	}
	for _, arg := range args {
		if _, ok := placeholders[arg.Name]; !ok {
			return fmt.Errorf("locales/en.json: %q uses undeclared placeholder %q", key, arg.Name)
		}
		if arg.Kind == "plural" && arg.Name == "" {
			return fmt.Errorf("locales/en.json: %q has an unnamed plural argument", key)
		}
	}
	return nil
}
