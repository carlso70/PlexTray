//go:build linux

package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParsePlexPreferencesXML(t *testing.T) {
	raw := `<?xml version="1.0" encoding="utf-8"?>
<Preferences FriendlyName="HomePlex" PlexOnlineToken="sample-token-123" MachineIdentifier="abc"/>`
	tok, ok := parsePlexPreferencesXML(strings.NewReader(raw))
	if !ok || tok != "sample-token-123" {
		t.Fatalf("got (%q, %v), want (sample-token-123, true)", tok, ok)
	}

	if _, ok := parsePlexPreferencesXML(strings.NewReader(`<Preferences FriendlyName="NoToken"/>`)); ok {
		t.Fatalf("expected ok=false when PlexOnlineToken attribute is missing")
	}
}

func TestLinuxAutostartDesktopFile(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)

	if IsStartupEnabled() {
		t.Fatalf("expected startup disabled initially")
	}
	if err := SetStartupEnabled(true); err != nil {
		t.Fatalf("SetStartupEnabled(true): %v", err)
	}
	if !IsStartupEnabled() {
		t.Fatalf("expected startup enabled after SetStartupEnabled(true)")
	}
	data, err := os.ReadFile(filepath.Join(tmp, "autostart", "plextray.desktop"))
	if err != nil {
		t.Fatalf("reading desktop file: %v", err)
	}
	if !strings.Contains(string(data), "[Desktop Entry]") || !strings.Contains(string(data), "Name=PlexTray") {
		t.Fatalf("unexpected desktop entry contents:\n%s", string(data))
	}

	if err := SetStartupEnabled(false); err != nil {
		t.Fatalf("SetStartupEnabled(false): %v", err)
	}
	if IsStartupEnabled() {
		t.Fatalf("expected startup disabled after SetStartupEnabled(false)")
	}
}
