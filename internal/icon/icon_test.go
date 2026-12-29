package icon

import (
	"bytes"
	"testing"

	"github.com/carlso70/PlexTray/internal/plex"
)

func TestRenderTrayIconAndConversions(t *testing.T) {
	green := RenderRGBA(plex.RemoteAccessible, 0)
	amber := RenderRGBA(plex.RemoteLocalOnly, 0)
	red := RenderRGBA(plex.RemoteOffline, 0)
	withStream := RenderRGBA(plex.RemoteAccessible, 2)

	wantLen := Size * Size * 4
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

	sample := []byte{0x11, 0x22, 0x33, 0xFF}
	bgra := ToBGRA(sample)
	if !bytes.Equal(bgra, []byte{0x33, 0x22, 0x11, 0xFF}) {
		t.Fatalf("ToBGRA=%x, want 332211ff", bgra)
	}
	argb := ToARGB(sample)
	if !bytes.Equal(argb, []byte{0xFF, 0x11, 0x22, 0x33}) {
		t.Fatalf("ToARGB=%x, want ff112233", argb)
	}
}
