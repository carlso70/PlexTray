//go:build linux

package platform

import (
	"encoding/xml"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/carlso70/PlexTray/internal/config"
)

type plexPreferencesXML struct {
	XMLName         xml.Name `xml:"Preferences"`
	PlexOnlineToken string   `xml:"PlexOnlineToken,attr"`
}

func parsePlexPreferencesXML(r io.Reader) (string, bool) {
	var prefs plexPreferencesXML
	dec := xml.NewDecoder(io.LimitReader(r, 1<<20))
	if err := dec.Decode(&prefs); err != nil {
		return "", false
	}
	tok := strings.TrimSpace(prefs.PlexOnlineToken)
	if tok == "" {
		return "", false
	}
	return tok, true
}

func plexPreferenceCandidates() []string {
	candidates := []string{
		"/var/lib/plexmediaserver/Library/Application Support/Plex Media Server/Preferences.xml",
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, ".local", "share", "plexmediaserver", "Library", "Application Support", "Plex Media Server", "Preferences.xml"),
			filepath.Join(home, "snap", "plexmediaserver", "common", "Library", "Application Support", "Plex Media Server", "Preferences.xml"),
		)
	}
	return candidates
}

// DetectLocalPlex checks common Linux Plex Media Server Preferences.xml files
// for a local PlexOnlineToken.
func DetectLocalPlex() (serverURL string, token string, ok bool) {
	for _, path := range plexPreferenceCandidates() {
		f, err := os.Open(path)
		if err != nil {
			continue
		}
		tok, found := parsePlexPreferencesXML(f)
		_ = f.Close()
		if found {
			return config.DefaultServerURL, tok, true
		}
	}
	return "", "", false
}

func autostartDesktopPath() (string, error) {
	cfgDir, err := os.UserConfigDir()
	if err != nil || cfgDir == "" {
		home, herr := os.UserHomeDir()
		if herr != nil || home == "" {
			return "", fmt.Errorf("cannot determine config directory")
		}
		cfgDir = filepath.Join(home, ".config")
	}
	return filepath.Join(cfgDir, "autostart", "plextray.desktop"), nil
}

// IsStartupEnabled reports whether the XDG autostart desktop file exists.
func IsStartupEnabled() bool {
	p, err := autostartDesktopPath()
	if err != nil {
		return false
	}
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// SetStartupEnabled creates or removes ~/.config/autostart/plextray.desktop.
func SetStartupEnabled(enable bool) error {
	p, err := autostartDesktopPath()
	if err != nil {
		return err
	}
	if !enable {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	if resolved, rerr := filepath.EvalSymlinks(exe); rerr == nil {
		exe = resolved
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	escaped := strings.NewReplacer(
		`\`, `\\`,
		`"`, `\"`,
		"`", "\\`",
		"$", `\$`,
		"%", "%%",
	).Replace(exe)
	content := fmt.Sprintf(`[Desktop Entry]
Type=Application
Version=1.0
Name=PlexTray
Comment=Plex Media Server status tray widget
Exec="%s"
Terminal=false
Categories=Network;AudioVideo;Utility;
X-GNOME-Autostart-enabled=true
`, escaped)
	return os.WriteFile(p, []byte(content), 0o644)
}

// OpenBrowserURL safely validates an http(s) URL and opens it via xdg-open.
func OpenBrowserURL(raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, " \t\r\n\"<>") {
		return
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return
	}
	cmd := exec.Command("xdg-open", u.String())
	_ = cmd.Start()
}
