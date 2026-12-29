//go:build linux

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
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

func TestLinuxWidgetServerSecurityAndConfig(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmp)
	cfgPath := filepath.Join(tmp, "config.json")

	app := NewLinuxApp(Config{
		ServerURL:       "http://127.0.0.1:32400",
		Token:           "super-secret-plex-token",
		PollIntervalSec: 12,
	}, cfgPath)

	srv, err := NewLinuxWidgetServer(app)
	if err != nil {
		t.Fatalf("NewLinuxWidgetServer: %v", err)
	}
	defer srv.Close()

	base := "http://" + srv.addr

	// 1. Unauthenticated request must fail with 401.
	resp, err := http.Get(base + "/api/status")
	if err != nil {
		t.Fatalf("GET /api/status: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /api/status got %d, want 401", resp.StatusCode)
	}

	// 2. DNS rebinding / bad Host header must fail with 403.
	reqBadHost, _ := http.NewRequest(http.MethodGet, base+"/api/status", nil)
	reqBadHost.Host = "evil.example.com"
	respBadHost, err := http.DefaultClient.Do(reqBadHost)
	if err != nil {
		t.Fatalf("bad host request: %v", err)
	}
	_ = respBadHost.Body.Close()
	if respBadHost.StatusCode != http.StatusForbidden {
		t.Fatalf("bad Host got %d, want 403", respBadHost.StatusCode)
	}

	// 3. Exchange launch token for HttpOnly SameSite=Strict cookie.
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	respAuth, err := client.Get(srv.LaunchURL(false))
	if err != nil {
		t.Fatalf("GET LaunchURL: %v", err)
	}
	_ = respAuth.Body.Close()
	if respAuth.StatusCode != http.StatusOK {
		t.Fatalf("authenticated index got %d, want 200", respAuth.StatusCode)
	}

	// 4. GET /api/config must NOT expose the raw X-Plex-Token.
	respCfg, err := client.Get(base + "/api/config")
	if err != nil {
		t.Fatalf("GET /api/config: %v", err)
	}
	cfgBody, _ := io.ReadAll(respCfg.Body)
	_ = respCfg.Body.Close()
	if respCfg.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/config got %d", respCfg.StatusCode)
	}
	if strings.Contains(string(cfgBody), "super-secret-plex-token") {
		t.Fatalf("GET /api/config leaked raw X-Plex-Token")
	}
	var gotCfg apiConfigGetResp
	if err := json.Unmarshal(cfgBody, &gotCfg); err != nil || !gotCfg.HasToken {
		t.Fatalf("unexpected /api/config JSON: %s (err=%v)", string(cfgBody), err)
	}

	// 5. POST without X-PlexTray-Request header must fail with 403.
	reqNoHdr, _ := http.NewRequest(http.MethodPost, base+"/api/config", strings.NewReader(`{}`))
	respNoHdr, err := client.Do(reqNoHdr)
	if err != nil {
		t.Fatalf("POST without header: %v", err)
	}
	_ = respNoHdr.Body.Close()
	if respNoHdr.StatusCode != http.StatusForbidden {
		t.Fatalf("POST without CSRF header got %d, want 403", respNoHdr.StatusCode)
	}

	// 6. POST with header and keep_existing_token preserves saved token.
	payload := []byte(`{"server_url":"http://192.168.1.20:32400","token":"","keep_existing_token":true,"poll_interval_sec":20,"startup_enabled":false}`)
	reqSave, _ := http.NewRequest(http.MethodPost, base+"/api/config", bytes.NewReader(payload))
	reqSave.Header.Set("Content-Type", "application/json")
	reqSave.Header.Set("X-PlexTray-Request", "1")
	respSave, err := client.Do(reqSave)
	if err != nil {
		t.Fatalf("POST /api/config: %v", err)
	}
	_ = respSave.Body.Close()
	if respSave.StatusCode != http.StatusOK {
		t.Fatalf("POST /api/config got %d, want 200", respSave.StatusCode)
	}
	updated := app.GetConfig()
	if updated.Token != "super-secret-plex-token" || updated.ServerURL != "http://192.168.1.20:32400" || updated.PollIntervalSec != 20 {
		t.Fatalf("unexpected updated config: %+v", updated)
	}
}

func TestSingleInstanceUnixSocket(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "plextray.sock")
	ln, already, err := acquireSingleInstance(sock, false)
	if err != nil || already || ln == nil {
		t.Fatalf("first acquireSingleInstance=(%v, %v, %v)", ln, already, err)
	}
	defer ln.Close()

	done := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		b, _ := io.ReadAll(c)
		done <- strings.TrimSpace(string(b))
	}()

	ln2, already2, err2 := acquireSingleInstance(sock, true)
	if err2 != nil || !already2 || ln2 != nil {
		t.Fatalf("second acquireSingleInstance=(%v, %v, %v), want (nil, true, nil)", ln2, already2, err2)
	}
	if msg := <-done; msg != "settings" {
		t.Fatalf("got socket wake msg=%q, want settings", msg)
	}
}
