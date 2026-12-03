package plugin

import (
	"testing"
)

func TestSettingsRoundTripAndFingerprint(t *testing.T) {
	dir := t.TempDir()
	if _, found, err := LoadSettings(dir); err != nil || found {
		t.Fatalf("missing settings found=%v err=%v", found, err)
	}
	settings := Settings{NetworkMode: "container", Network: "lan-copy-plugins", APIBaseURL: "http://192.168.1.2:8080"}
	if err := SaveSettings(dir, settings); err != nil {
		t.Fatal(err)
	}
	loaded, found, err := LoadSettings(dir)
	if err != nil || !found {
		t.Fatalf("found=%v err=%v", found, err)
	}
	if loaded.NetworkMode != settings.NetworkMode || loaded.Network != settings.Network || loaded.APIBaseURL != settings.APIBaseURL {
		t.Fatalf("loaded=%+v", loaded)
	}
	first := loaded.Fingerprint()
	if first == "" || loaded.WithAppliedFingerprint("changed").Fingerprint() != first || loaded.Fingerprint() != first {
		t.Fatal("fingerprint must be stable and ignore its applied marker")
	}
}

func TestSettingsValidation(t *testing.T) {
	valid := DefaultSettings()
	if err := ValidateSettings(valid); err != nil {
		t.Fatal(err)
	}
	for name, settings := range map[string]Settings{
		"mode":    {NetworkMode: "host", Network: "plugin-network"},
		"network": {NetworkMode: "loopback", Network: "-bad"},
		"url":     {NetworkMode: "loopback", Network: "plugin-network", APIBaseURL: "ftp://example"},
		"user":    {NetworkMode: "loopback", Network: "plugin-network", APIBaseURL: "http://user@example.test"},
	} {
		t.Run(name, func(t *testing.T) {
			if err := ValidateSettings(settings); err == nil {
				t.Fatalf("accepted %+v", settings)
			}
		})
	}
}
