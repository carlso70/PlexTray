package main

import (
	"bytes"
	"testing"
)

func TestRenderTrayIconAndConversions(t *testing.T) {
	green := renderTrayIconRGBA(RemoteAccessible, 0)
	amber := renderTrayIconRGBA(RemoteLocalOnly, 0)
	red := renderTrayIconRGBA(RemoteOffline, 0)
	withStream := renderTrayIconRGBA(RemoteAccessible, 2)

	wantLen := trayIconSize * trayIconSize * 4
	for name, buf := range map[string][]byte{
		"green":      green,
		"amber":      amber,
		"red":        red,
		"withStream": withStream,
	} {
		if len(buf) != wantLen {
			t.Fatalf("%s icon len=%d, want %d", name, len(buf), wantLen)
		}
	}

	if bytes.Equal(green, amber) || bytes.Equal(green, red) || bytes.Equal(amber, red) {
		t.Fatalf("expected distinct tray icons for accessible, local-only, and offline states")
	}
	if bytes.Equal(green, withStream) {
		t.Fatalf("expected active-stream pip to differ from idle tray icon")
	}

	// Verify BGRA & ARGB channel conversions on a known RGBA pixel.
	sample := []byte{0x11, 0x22, 0x33, 0xFF}
	bgra := rgbaToBGRA(sample)
	if !bytes.Equal(bgra, []byte{0x33, 0x22, 0x11, 0xFF}) {
		t.Fatalf("rgbaToBGRA=%x, want 332211ff", bgra)
	}
	argb := rgbaToARGB(sample)
	if !bytes.Equal(argb, []byte{0xFF, 0x11, 0x22, 0x33}) {
		t.Fatalf("rgbaToARGB=%x, want ff112233", argb)
	}
}
