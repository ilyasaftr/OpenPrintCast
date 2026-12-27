package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

// The Windows program and installer carry complete file properties and an
// inspectable installer shape so antivirus engines are less likely to flag
// the downloads as packed malware. These tests pin that hygiene in place.
func TestWindowsResourcesCarryCompleteMetadata(t *testing.T) {
	data, err := os.ReadFile("winres/winres.json")
	if err != nil {
		t.Fatal(err)
	}
	var resources map[string]map[string]map[string]json.RawMessage
	if err := json.Unmarshal(data, &resources); err != nil {
		t.Fatal(err)
	}

	var manifest struct {
		Description    string `json:"description"`
		MinimumOS      string `json:"minimum-os"`
		ExecutionLevel string `json:"execution-level"`
		UIAccess       bool   `json:"ui-access"`
		DPIAwareness   string `json:"dpi-awareness"`
		LongPathAware  bool   `json:"long-path-aware"`
	}
	if err := json.Unmarshal(resources["RT_MANIFEST"]["#1"]["0409"], &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.ExecutionLevel != "as invoker" || manifest.UIAccess {
		t.Errorf("manifest execution level = %q ui-access %v, want as invoker without ui access",
			manifest.ExecutionLevel, manifest.UIAccess)
	}
	if manifest.MinimumOS != "win10" || manifest.DPIAwareness != "per monitor v2" || !manifest.LongPathAware {
		t.Errorf("manifest = %+v, want win10, per monitor v2, long path aware", manifest)
	}

	var version struct {
		Fixed struct {
			FileVersion    string `json:"file_version"`
			ProductVersion string `json:"product_version"`
		} `json:"fixed"`
		Info map[string]map[string]string `json:"info"`
	}
	if err := json.Unmarshal(resources["RT_VERSION"]["#1"]["0000"], &version); err != nil {
		t.Fatal(err)
	}
	info := version.Info["0409"]
	for _, field := range []string{
		"CompanyName", "FileDescription", "FileVersion", "InternalName",
		"LegalCopyright", "OriginalFilename", "ProductName", "ProductVersion",
	} {
		if strings.TrimSpace(info[field]) == "" {
			t.Errorf("version info %s is empty", field)
		}
	}
	if info["OriginalFilename"] != "OpenPrintCast.exe" {
		t.Errorf("OriginalFilename = %q, want OpenPrintCast.exe", info["OriginalFilename"])
	}
}

func TestInstallerShapeStaysInspectable(t *testing.T) {
	data, err := os.ReadFile("../../installer.iss")
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	for _, want := range []string{
		`#define MyCompression "zip"`,
		`#define MySolidCompression "no"`,
		`#define MySetupArchitecture "x64"`,
		`#define MySetupArchitecture "x86"`,
		"Compression={#MyCompression}",
		"SolidCompression={#MySolidCompression}",
		"SetupArchitecture={#MySetupArchitecture}",
		"VersionInfoDescription={#MyAppName} Setup",
		"VersionInfoCopyright={#MyAppCopyright}",
		"VersionInfoOriginalFileName=",
		"PrivilegesRequired=admin",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("installer.iss is missing %q", want)
		}
	}
}
