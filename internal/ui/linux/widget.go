//go:build linux

package linuxui

import (
	"github.com/carlso70/PlexTray/internal/config"
	"github.com/carlso70/PlexTray/internal/platform"
	"github.com/carlso70/PlexTray/internal/plex"

	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

const widgetCookieName = "plextray_session"

// LinuxWidgetServer serves the dark PlexTray popup widget and Settings UI on a
// loopback-only ephemeral port guarded by a per-launch random session token.
type LinuxWidgetServer struct {
	app      *LinuxApp
	srv      *http.Server
	addr     string
	token    string
	listener net.Listener
}

func NewLinuxWidgetServer(app *LinuxApp) (*LinuxWidgetServer, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	var rawTok [32]byte
	if _, err := rand.Read(rawTok[:]); err != nil {
		_ = ln.Close()
		return nil, err
	}
	s := &LinuxWidgetServer{
		app:      app,
		addr:     ln.Addr().String(),
		token:    hex.EncodeToString(rawTok[:]),
		listener: ln,
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/auth", s.handleAuth)
	mux.HandleFunc("/", s.withAuth(s.handleIndex))
	mux.HandleFunc("/api/status", s.withAuth(s.handleStatus))
	mux.HandleFunc("/api/refresh", s.withAuth(s.withPostGuard(s.handleRefresh)))
	mux.HandleFunc("/api/config", s.withAuth(s.handleConfig))
	mux.HandleFunc("/api/test", s.withAuth(s.withPostGuard(s.handleTest)))
	mux.HandleFunc("/api/autodetect", s.withAuth(s.withPostGuard(s.handleAutoDetect)))
	mux.HandleFunc("/api/open-plex", s.withAuth(s.withPostGuard(s.handleOpenPlex)))
	mux.HandleFunc("/api/quit", s.withAuth(s.withPostGuard(s.handleQuit)))

	s.srv = &http.Server{
		Handler:           s.withSecurityHeaders(mux),
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		_ = s.srv.Serve(ln)
	}()
	return s, nil
}

func (s *LinuxWidgetServer) LaunchURL(openSettings bool) string {
	u := fmt.Sprintf("http://%s/auth?token=%s", s.addr, s.token)
	if openSettings {
		u += "&view=settings"
	}
	return u
}

func (s *LinuxWidgetServer) Close() {
	if s == nil || s.srv == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = s.srv.Shutdown(ctx)
}

// OpenWindow launches the compact dark widget bar in a frameless Chromium-based
// app window when available, falling back to xdg-open.
func (s *LinuxWidgetServer) OpenWindow(openSettings bool) {
	target := s.LaunchURL(openSettings)
	browsers := []string{
		"google-chrome",
		"google-chrome-stable",
		"chromium",
		"chromium-browser",
		"brave-browser",
		"microsoft-edge",
		"vivaldi",
	}
	for _, bin := range browsers {
		if path, err := exec.LookPath(bin); err == nil {
			cmd := exec.Command(path,
				"--app="+target,
				"--window-size=404,560",
				"--class=PlexTray",
			)
			if cmd.Start() == nil {
				return
			}
		}
	}
	cmd := exec.Command("xdg-open", target)
	_ = cmd.Start()
}

func (s *LinuxWidgetServer) withSecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Prevent DNS rebinding by enforcing exact loopback Host.
		if r.Host != s.addr {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Content-Security-Policy", "default-src 'self' 'unsafe-inline'; img-src 'self' data:; frame-ancestors 'none'")
		next.ServeHTTP(w, r)
	})
}

func (s *LinuxWidgetServer) tokenMatches(candidate string) bool {
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(s.token)) == 1
}

func (s *LinuxWidgetServer) handleAuth(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !s.tokenMatches(r.URL.Query().Get("token")) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     widgetCookieName,
		Value:    s.token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
	})
	dest := "/"
	if r.URL.Query().Get("view") == "settings" {
		dest = "/#settings"
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

func (s *LinuxWidgetServer) withAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(widgetCookieName)
		if err != nil || !s.tokenMatches(c.Value) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}

func (s *LinuxWidgetServer) withPostGuard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if r.Header.Get("X-PlexTray-Request") != "1" {
			http.Error(w, "missing request header", http.StatusForbidden)
			return
		}
		if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+s.addr {
			http.Error(w, "forbidden origin", http.StatusForbidden)
			return
		}
		next(w, r)
	}
}

func (s *LinuxWidgetServer) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write([]byte(linuxWidgetHTML))
}

type apiStream struct {
	Title         string  `json:"title"`
	User          string  `json:"user"`
	Player        string  `json:"player"`
	State         string  `json:"state"`
	Decision      string  `json:"decision"`
	Resolution    string  `json:"resolution"`
	BandwidthMbps float64 `json:"bandwidth_mbps"`
	Location      string  `json:"location"`
}

type apiStatusResp struct {
	Configured       bool        `json:"configured"`
	Online           bool        `json:"online"`
	Refreshing       bool        `json:"refreshing"`
	Error            string      `json:"error"`
	ServerName       string      `json:"server_name"`
	ServerURL        string      `json:"server_url"`
	Version          string      `json:"version"`
	Platform         string      `json:"platform"`
	RemoteState      string      `json:"remote_state"`
	RemoteDetail     string      `json:"remote_detail"`
	ActiveStreams    int         `json:"active_streams"`
	DirectPlayCount  int         `json:"direct_play_count"`
	DirectStreamCnt  int         `json:"direct_stream_count"`
	TranscodeCount   int         `json:"transcode_count"`
	Streams          []apiStream `json:"streams"`
	HasResourceStats bool        `json:"has_resource_stats"`
	HostCPUPct       float64     `json:"host_cpu_pct"`
	PlexCPUPct       float64     `json:"plex_cpu_pct"`
	HostMemPct       float64     `json:"host_mem_pct"`
	PlexMemPct       float64     `json:"plex_mem_pct"`
	BandwidthLANMbps float64     `json:"bandwidth_lan_mbps"`
	BandwidthWANMbps float64     `json:"bandwidth_wan_mbps"`
	TotalBandwidth   float64     `json:"total_bandwidth_mbps"`
	PollIntervalSec  int         `json:"poll_interval_sec"`
	FetchedAtUnix    int64       `json:"fetched_at_unix"`
}

func remoteStateString(r plex.RemoteState) string {
	switch r {
	case plex.RemoteAccessible:
		return "accessible"
	case plex.RemoteLocalOnly:
		return "local_only"
	case plex.RemoteOffline:
		return "offline"
	default:
		return "unknown"
	}
}

func buildAPIStatus(st plex.ServerStatus, cfg config.Config, refreshing bool) apiStatusResp {
	streams := make([]apiStream, 0, len(st.Streams))
	for _, item := range st.Streams {
		streams = append(streams, apiStream{
			Title:         item.Title,
			User:          item.User,
			Player:        item.Player,
			State:         item.State,
			Decision:      item.Decision,
			Resolution:    item.Resolution,
			BandwidthMbps: item.BandwidthMbps,
			Location:      item.Location,
		})
	}
	var fetched int64
	if !st.FetchedAt.IsZero() {
		fetched = st.FetchedAt.Unix()
	}
	return apiStatusResp{
		Configured:       st.Configured,
		Online:           st.Online,
		Refreshing:       refreshing,
		Error:            st.Error,
		ServerName:       st.ServerName,
		ServerURL:        cfg.ServerURL,
		Version:          st.Version,
		Platform:         st.Platform,
		RemoteState:      remoteStateString(st.RemoteState),
		RemoteDetail:     st.RemoteDetail,
		ActiveStreams:    st.ActiveStreams,
		DirectPlayCount:  st.DirectPlayCount,
		DirectStreamCnt:  st.DirectStreamCnt,
		TranscodeCount:   st.TranscodeCount,
		Streams:          streams,
		HasResourceStats: st.HasResourceStats,
		HostCPUPct:       st.HostCPUPct,
		PlexCPUPct:       st.PlexCPUPct,
		HostMemPct:       st.HostMemPct,
		PlexMemPct:       st.PlexMemPct,
		BandwidthLANMbps: st.BandwidthLANMbps,
		BandwidthWANMbps: st.BandwidthWANMbps,
		TotalBandwidth:   st.TotalBandwidthMbps(),
		PollIntervalSec:  cfg.PollIntervalSec,
		FetchedAtUnix:    fetched,
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *LinuxWidgetServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	st, refreshing := s.app.GetStatus()
	cfg := s.app.GetConfig()
	writeJSON(w, http.StatusOK, buildAPIStatus(st, cfg, refreshing))
}

func (s *LinuxWidgetServer) handleRefresh(w http.ResponseWriter, r *http.Request) {
	s.app.TriggerRefresh()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

type apiConfigGetResp struct {
	ServerURL          string `json:"server_url"`
	HasToken           bool   `json:"has_token"`
	PollIntervalSec    int    `json:"poll_interval_sec"`
	InsecureSkipVerify bool   `json:"insecure_skip_verify"`
	StartupEnabled     bool   `json:"startup_enabled"`
}

type apiConfigPostReq struct {
	ServerURL          string `json:"server_url"`
	Token              string `json:"token"`
	KeepExistingToken  bool   `json:"keep_existing_token"`
	PollIntervalSec    int    `json:"poll_interval_sec"`
	InsecureSkipVerify bool   `json:"insecure_skip_verify"`
	StartupEnabled     bool   `json:"startup_enabled"`
}

func (s *LinuxWidgetServer) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cfg := s.app.GetConfig()
		// Never return the raw X-Plex-Token to the browser.
		writeJSON(w, http.StatusOK, apiConfigGetResp{
			ServerURL:          cfg.ServerURL,
			HasToken:           cfg.Token != "",
			PollIntervalSec:    cfg.PollIntervalSec,
			InsecureSkipVerify: cfg.InsecureSkipVerify,
			StartupEnabled:     platform.IsStartupEnabled(),
		})
	case http.MethodPost:
		s.withPostGuard(func(w http.ResponseWriter, r *http.Request) {
			var req apiConfigPostReq
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON payload"})
				return
			}
			cur := s.app.GetConfig()
			tok := strings.TrimSpace(req.Token)
			if tok == "" && req.KeepExistingToken {
				tok = cur.Token
			}
			cfg := config.Config{
				ServerURL:          req.ServerURL,
				Token:              tok,
				PollIntervalSec:    req.PollIntervalSec,
				InsecureSkipVerify: req.InsecureSkipVerify,
			}
			if err := s.app.UpdateConfig(cfg); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
				return
			}
			if err := platform.SetStartupEnabled(req.StartupEnabled); err != nil {
				writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "saved config, but failed to update autostart: " + err.Error()})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true})
		})(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *LinuxWidgetServer) handleTest(w http.ResponseWriter, r *http.Request) {
	var req apiConfigPostReq
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid JSON payload"})
		return
	}
	cur := s.app.GetConfig()
	tok := strings.TrimSpace(req.Token)
	if tok == "" && req.KeepExistingToken {
		tok = cur.Token
	}
	cfg := config.Config{
		ServerURL:          req.ServerURL,
		Token:              tok,
		PollIntervalSec:    req.PollIntervalSec,
		InsecureSkipVerify: req.InsecureSkipVerify,
	}
	ctx, cancel := context.WithTimeout(r.Context(), 6*time.Second)
	defer cancel()
	st := plex.NewClient(cfg).FetchStatus(ctx)
	if !st.Online {
		writeJSON(w, http.StatusOK, map[string]any{"ok": false, "message": st.Error})
		return
	}
	remote := "Local Only"
	if st.RemoteState == plex.RemoteAccessible {
		remote = "Accessible"
	}
	msg := fmt.Sprintf("Connected to %q (%s) — Remote: %s", st.ServerName, st.Version, remote)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": msg})
}

func (s *LinuxWidgetServer) handleAutoDetect(w http.ResponseWriter, r *http.Request) {
	u, tok, ok := platform.DetectLocalPlex()
	if !ok {
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":      false,
			"message": "No readable local Plex Preferences.xml found.",
		})
		return
	}
	// Save directly into config so token does not need to round-trip through the DOM.
	cur := s.app.GetConfig()
	cur.ServerURL = u
	cur.Token = tok
	if err := s.app.UpdateConfig(cur); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"server_url": u,
		"message":    "Detected local Plex server and saved token.",
	})
}

func (s *LinuxWidgetServer) handleOpenPlex(w http.ResponseWriter, r *http.Request) {
	s.app.OpenPlexWeb()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *LinuxWidgetServer) handleQuit(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	go s.app.Quit()
}

const linuxWidgetHTML = `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>PlexTray</title>
<style>
  :root {
    --bg: #14171D;
    --card: #1C2029;
    --edge: #2B3140;
    --div: #242936;
    --foot: #101318;
    --gold: #E5A00D;
    --gold-h: #F2B42E;
    --text: #F3F4F6;
    --text2: #9CA3AF;
    --muted: #6B7280;
    --green: #22C55E;
    --amber: #F59E0B;
    --red: #EF4444;
    --sky: #38BDF8;
    --hover: #262B37;
    --track: #2B3140;
    --tip-bg: #0D1016;
    --tip-edge: #3F485E;
  }
  * { box-sizing: border-box; margin: 0; padding: 0; }
  html, body {
    background: var(--bg);
    color: var(--text);
    font-family: -apple-system, BlinkMacSystemFont, "Segoe UI", Roboto, Ubuntu, Cantarell, sans-serif;
    font-size: 13px;
    line-height: 1.35;
    user-select: none;
    overflow-x: hidden;
  }
  .app { min-height: 100vh; display: flex; flex-direction: column; }
  .header {
    display: flex; align-items: center; gap: 10px;
    padding: 11px 12px; border-bottom: 1px solid var(--div);
  }
  .emblem {
    width: 28px; height: 28px; border-radius: 8px; background: var(--gold);
    display: grid; place-items: center; flex-shrink: 0;
  }
  .emblem svg { width: 14px; height: 14px; stroke: var(--bg); stroke-width: 3; fill: none; stroke-linecap: round; stroke-linejoin: round; }
  .hinfo { flex: 1; min-width: 0; }
  .hrow { display: flex; align-items: center; gap: 8px; }
  .sname { font-size: 15px; font-weight: 700; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .ver {
    font-size: 10px; font-weight: 600; color: var(--text2);
    background: var(--card); border: 1px solid var(--edge);
    border-radius: 5px; padding: 1px 6px; flex-shrink: 0;
  }
  .sub { display: flex; align-items: center; gap: 6px; font-size: 11px; color: var(--text2); margin-top: 2px; }
  .dot { width: 7px; height: 7px; border-radius: 50%; flex-shrink: 0; }
  .actions { display: flex; gap: 4px; }
  .icon-btn {
    width: 30px; height: 30px; border-radius: 7px; border: none;
    background: transparent; color: var(--text2); cursor: pointer;
    display: grid; place-items: center; font-size: 15px;
  }
  .icon-btn:hover { background: var(--hover); color: var(--text); }
  .icon-btn.active { color: var(--gold); }
  .main { flex: 1; padding: 12px; display: flex; flex-direction: column; gap: 10px; }
  .strip { display: grid; grid-template-columns: 1fr 1fr; gap: 8px; }
  .card {
    background: var(--card); border: 1px solid var(--edge);
    border-radius: 10px; padding: 11px 12px;
  }
  .cap { font-size: 10px; font-weight: 700; letter-spacing: .04em; color: var(--muted); text-transform: uppercase; margin-bottom: 6px; }
  .val-row { display: flex; align-items: center; gap: 7px; }
  .val-bold { font-size: 14px; font-weight: 600; }
  .big-num { font-size: 22px; font-weight: 700; line-height: 1.1; }
  .unit { font-size: 11px; color: var(--text2); align-self: flex-end; margin-bottom: 2px; }
  .detail { font-size: 11px; color: var(--text2); margin-top: 5px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .metric { margin-top: 10px; }
  .metric:first-of-type { margin-top: 4px; }
  .mrow { display: flex; align-items: baseline; justify-content: space-between; gap: 8px; margin-bottom: 5px; }
  .mlabel { font-size: 12px; font-weight: 600; color: var(--text2); }
  .mvals { display: flex; gap: 8px; align-items: baseline; }
  .mprim { font-size: 12px; font-weight: 600; color: var(--text); }
  .msub { font-size: 11px; color: var(--muted); }
  .track { height: 6px; border-radius: 99px; background: var(--track); overflow: hidden; }
  .fill { height: 100%; border-radius: 99px; transition: width .25s ease; }
  .srow { padding: 8px 0; border-top: 1px solid var(--div); }
  .srow:first-of-type { border-top: none; padding-top: 2px; }
  .srow:last-of-type { padding-bottom: 0; }
  .stop { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
  .stitle { font-size: 12px; font-weight: 600; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .pill {
    font-size: 10px; font-weight: 600; padding: 2px 8px; border-radius: 99px; flex-shrink: 0;
    border: 1px solid transparent;
  }
  .banner { border-radius: 10px; padding: 12px; border: 1px solid; }
  .btitle { font-size: 13px; font-weight: 600; }
  .bmsg { font-size: 12px; margin-top: 3px; }
  .bsub { font-size: 11px; color: var(--muted); margin-top: 2px; word-break: break-all; }
  .bactions { display: flex; gap: 8px; margin-top: 10px; }
  .btn {
    border-radius: 7px; padding: 6px 12px; font-size: 12px; font-weight: 600;
    cursor: pointer; border: 1px solid var(--edge); background: var(--card); color: var(--text);
  }
  .btn:hover { background: var(--hover); }
  .btn-gold { background: var(--gold); color: var(--bg); border-color: transparent; }
  .btn-gold:hover { background: var(--gold-h); }
  .footer {
    background: var(--foot); border-top: 1px solid var(--div);
    padding: 8px 12px; display: flex; align-items: center; justify-content: space-between; gap: 8px;
  }
  .ftime { font-size: 11px; color: var(--muted); }
  .flink {
    border: none; background: transparent; color: var(--gold); font-size: 12px; font-weight: 600;
    cursor: pointer; padding: 3px 7px; border-radius: 6px;
  }
  .flink:hover { background: var(--hover); color: var(--gold-h); }
  .form { display: flex; flex-direction: column; gap: 10px; }
  .field label { display: block; font-size: 11px; font-weight: 600; color: var(--text2); margin-bottom: 4px; }
  .field input[type="text"], .field input[type="password"], .field input[type="number"] {
    width: 100%; background: var(--bg); color: var(--text);
    border: 1px solid var(--edge); border-radius: 7px; padding: 7px 9px; font-size: 12px;
    user-select: text;
  }
  .field input:focus { outline: none; border-color: var(--gold); }
  .hint { font-size: 11px; color: var(--muted); margin-top: 4px; }
  .check { display: flex; align-items: center; gap: 8px; font-size: 12px; color: var(--text2); cursor: pointer; }
  .status-msg { font-size: 11px; min-height: 16px; color: var(--text2); }
  .row-btns { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 2px; }
  .tooltip {
    position: fixed; z-index: 999; pointer-events: none;
    background: var(--tip-bg); color: var(--text);
    border: 1px solid var(--tip-edge); border-radius: 6px;
    padding: 4px 9px; font-size: 11px; white-space: nowrap;
    box-shadow: 0 3px 10px rgba(0,0,0,.55);
    opacity: 0; transition: opacity .12s ease;
  }
  .tooltip.show { opacity: 1; }
  .hidden { display: none !important; }
</style>
</head>
<body>
<div class="app">
  <div class="header">
    <div class="emblem"><svg viewBox="0 0 16 16"><polyline points="5,3 11,8 5,13"/></svg></div>
    <div class="hinfo">
      <div class="hrow">
        <div id="sname" class="sname">PlexTray</div>
        <div id="ver" class="ver hidden"></div>
      </div>
      <div class="sub"><span id="sdot" class="dot" style="background:var(--muted)"></span><span id="ssub">Connecting…</span></div>
    </div>
    <div class="actions">
      <button id="btn-refresh" class="icon-btn" data-tip="Refresh status (F5)" aria-label="Refresh">↻</button>
      <button id="btn-settings" class="icon-btn" data-tip="Open Settings" aria-label="Settings">⚙</button>
    </div>
  </div>

  <div id="view-dashboard" class="main"></div>

  <div id="view-settings" class="main hidden">
    <div class="card form">
      <div class="cap">Settings</div>
      <div class="field">
        <label for="f-url">Server URL</label>
        <input id="f-url" type="text" placeholder="http://127.0.0.1:32400">
      </div>
      <div class="field">
        <label for="f-token">Plex Token (X-Plex-Token)</label>
        <input id="f-token" type="password" placeholder="Paste your X-Plex-Token">
        <div id="f-token-hint" class="hint">In Plex Web: item → Get Info → View XML → copy X-Plex-Token from URL.</div>
      </div>
      <div class="field">
        <label for="f-interval">Refresh Interval (seconds)</label>
        <input id="f-interval" type="number" min="3" max="300" value="10">
      </div>
      <label class="check"><input id="f-insecure" type="checkbox"> Allow self-signed HTTPS certificates</label>
      <label class="check"><input id="f-startup" type="checkbox"> Run at Linux startup (~/.config/autostart)</label>
      <div id="f-status" class="status-msg"></div>
      <div class="row-btns">
        <button id="btn-detect" class="btn" data-tip="Read local Plex Preferences.xml">Auto-Detect Local</button>
        <button id="btn-test" class="btn" data-tip="Verify URL and token">Test Connection</button>
        <button id="btn-save" class="btn btn-gold" data-tip="Save settings and refresh">Save</button>
        <button id="btn-cancel" class="btn" data-tip="Close Settings">Cancel</button>
      </div>
    </div>
  </div>

  <div class="footer">
    <div id="ftime" class="ftime">Connecting…</div>
    <button id="btn-open-plex" class="flink" data-tip="Open Plex Web in browser">Open Plex ↗</button>
  </div>
</div>
<div id="tooltip" class="tooltip"></div>

<script>
let lastStatus = null;
let settingsOpen = false;
let hasSavedToken = false;

const apiPost = (path, body) => fetch(path, {
  method: "POST",
  headers: { "Content-Type": "application/json", "X-PlexTray-Request": "1" },
  body: body ? JSON.stringify(body) : "{}"
}).then(r => r.json());

const esc = s => String(s || "").replace(/[&<>"']/g, c => ({ "&":"&amp;","<":"&lt;",">":"&gt;",'"':"&quot;","'":"&#39;" }[c]));
const fmtMbps = v => v >= 100 ? v.toFixed(0) : (v >= 0.05 ? v.toFixed(1) : "0");
const pctColor = p => p >= 85 ? "var(--red)" : (p >= 60 ? "var(--amber)" : "var(--green)");
const bwScale = v => { for (const s of [10,25,50,100,250,500,1000,2500]) if (v <= s * 0.9) return s; return v * 1.1; };
const ago = unix => {
  if (!unix) return "Connecting…";
  const sec = Math.max(0, Math.floor(Date.now()/1000 - unix));
  if (sec < 2) return "Updated just now";
  if (sec < 60) return "Updated " + sec + "s ago";
  if (sec < 3600) return "Updated " + Math.floor(sec/60) + "m ago";
  return "Updated " + Math.floor(sec/3600) + "h ago";
};

function renderDashboard(st) {
  const sname = document.getElementById("sname");
  const ver = document.getElementById("ver");
  const sdot = document.getElementById("sdot");
  const ssub = document.getElementById("ssub");
  const ftime = document.getElementById("ftime");
  const refBtn = document.getElementById("btn-refresh");

  sname.textContent = st.server_name || (st.configured ? "Plex Media Server" : "PlexTray");
  if (st.version) { ver.textContent = st.version; ver.classList.remove("hidden"); }
  else { ver.classList.add("hidden"); }

  refBtn.classList.toggle("active", !!st.refreshing);
  if (!st.configured) { sdot.style.background = "var(--amber)"; ssub.textContent = "Not configured"; }
  else if (!st.online && !st.fetched_at_unix) { sdot.style.background = "var(--muted)"; ssub.textContent = "Connecting…"; }
  else if (!st.online) { sdot.style.background = "var(--red)"; ssub.textContent = "Offline"; }
  else { sdot.style.background = "var(--green)"; ssub.textContent = "Online" + (st.platform ? " · " + st.platform : ""); }

  const suffix = st.poll_interval_sec ? " · " + st.poll_interval_sec + "s" : "";
  ftime.textContent = st.refreshing ? "Refreshing…" : (ago(st.fetched_at_unix) + suffix);

  const root = document.getElementById("view-dashboard");
  if (!st.configured || !st.online) {
    const accent = !st.configured ? "var(--amber)" : (!st.fetched_at_unix ? "var(--sky)" : "var(--red)");
    const bgTint = !st.configured ? "rgba(245,158,11,.10)" : (!st.fetched_at_unix ? "rgba(56,189,248,.10)" : "rgba(239,68,68,.10)");
    const title = !st.configured ? "Setup required" : (!st.fetched_at_unix ? "Connecting to Plex…" : "Plex server unreachable");
    const msg = !st.configured ? "Connect PlexTray to your Plex Media Server." : (st.error || "Fetching server status and metrics.");
    const detail = !st.configured ? "Auto-detect locally or enter Server URL + X-Plex-Token." : ("Server: " + (st.server_url || ""));
    root.innerHTML = '<div class="banner" style="background:' + bgTint + ';border-color:' + accent + '">' +
      '<div class="btitle">' + esc(title) + '</div>' +
      '<div class="bmsg" style="color:var(--text2)">' + esc(msg) + '</div>' +
      '<div class="bsub">' + esc(detail) + '</div>' +
      '<div class="bactions">' +
      (!st.configured
        ? '<button class="btn btn-gold" id="b-setup" data-tip="Configure Plex server">Open Settings</button>'
        : '<button class="btn btn-gold" id="b-retry" data-tip="Retry connection now">Retry Now</button><button class="btn" id="b-set" data-tip="Open Settings">Settings</button>') +
      '</div></div>';
    const bSetup = document.getElementById("b-setup");
    if (bSetup) bSetup.onclick = () => showSettings(true);
    const bRetry = document.getElementById("b-retry");
    if (bRetry) bRetry.onclick = () => doRefresh();
    const bSet = document.getElementById("b-set");
    if (bSet) bSet.onclick = () => showSettings(true);
    return;
  }

  const rColor = st.remote_state === "accessible" ? "var(--green)" : (st.remote_state === "local_only" ? "var(--amber)" : "var(--red)");
  const rText = st.remote_state === "accessible" ? "Accessible" : (st.remote_state === "local_only" ? "Local Only" : "Offline");
  const n = Math.max(st.active_streams || 0, (st.streams || []).length);
  const direct = (st.direct_play_count || 0) + (st.direct_stream_count || 0);
  let summary = "Idle — no playback";
  if (n > 0) {
    const parts = [];
    if (direct > 0) parts.push(direct + " Direct");
    if (st.transcode_count > 0) parts.push(st.transcode_count + " Transcode");
    summary = parts.length ? parts.join(" · ") : "Playback active";
  }

  const bwPct = Math.min(100, Math.max(0, (st.total_bandwidth_mbps / bwScale(st.total_bandwidth_mbps)) * 100));
  let usageRows = "";
  if (st.has_resource_stats) {
    usageRows += '<div class="metric"><div class="mrow"><span class="mlabel">CPU</span><span class="mvals"><span class="mprim">Host ' + Math.round(st.host_cpu_pct) + '%</span><span class="msub">Plex ' + Math.round(st.plex_cpu_pct) + '%</span></span></div><div class="track"><div class="fill" style="width:' + Math.min(100, st.host_cpu_pct) + '%;background:' + pctColor(st.host_cpu_pct) + '"></div></div></div>';
    usageRows += '<div class="metric"><div class="mrow"><span class="mlabel">Memory</span><span class="mvals"><span class="mprim">Host ' + Math.round(st.host_mem_pct) + '%</span><span class="msub">Plex ' + Math.round(st.plex_mem_pct) + '%</span></span></div><div class="track"><div class="fill" style="width:' + Math.min(100, st.host_mem_pct) + '%;background:' + pctColor(st.host_mem_pct) + '"></div></div></div>';
  } else {
    usageRows += '<div class="mrow" style="margin-top:4px"><span class="mlabel">CPU · Memory</span><span class="msub">Resource metrics unavailable</span></div>';
  }
  usageRows += '<div class="metric"><div class="mrow"><span class="mlabel">Bandwidth</span><span class="mvals"><span class="mprim">' + fmtMbps(st.total_bandwidth_mbps) + ' Mbps</span><span class="msub">WAN ' + fmtMbps(st.bandwidth_wan_mbps) + ' · LAN ' + fmtMbps(st.bandwidth_lan_mbps) + '</span></span></div><div class="track"><div class="fill" style="width:' + bwPct + '%;background:var(--sky)"></div></div></div>';

  let streamsHTML = "";
  if (st.streams && st.streams.length > 0) {
    const shown = st.streams.slice(0, 4);
    const rows = shown.map(s => {
      const dec = s.decision || "Direct Play";
      const dc = dec === "Transcode" ? "var(--amber)" : (dec === "Direct Stream" ? "var(--sky)" : "var(--green)");
      const dbg = dec === "Transcode" ? "rgba(245,158,11,.15)" : (dec === "Direct Stream" ? "rgba(56,189,248,.15)" : "rgba(34,197,94,.15)");
      const meta = [];
      if (s.state === "paused") meta.push("Paused");
      if (s.state === "buffering") meta.push("Buffering");
      if (s.user) meta.push(s.user);
      if (s.player) meta.push(s.player);
      if (s.resolution) meta.push(s.resolution);
      if (s.bandwidth_mbps > 0) meta.push(fmtMbps(s.bandwidth_mbps) + " Mbps");
      if (s.location) meta.push(s.location.toUpperCase());
      return '<div class="srow"><div class="stop"><div class="stitle">' + esc(s.title || "Unknown title") + '</div><span class="pill" style="color:' + dc + ';background:' + dbg + ';border-color:' + dc + '44">' + esc(dec) + '</span></div><div class="detail">' + esc(meta.join(" · ")) + '</div></div>';
    }).join("");
    const extra = st.streams.length > 4 ? '<div class="srow" style="color:var(--gold);font-size:11px">+' + (st.streams.length - 4) + ' more active stream' + (st.streams.length - 4 === 1 ? '' : 's') + '</div>' : '';
    streamsHTML = '<div class="card"><div class="cap">Now Playing</div>' + rows + extra + '</div>';
  }

  root.innerHTML =
    '<div class="strip">' +
      '<div class="card"><div class="cap">Remote Access</div><div class="val-row"><span class="dot" style="background:' + rColor + '"></span><span class="val-bold" style="color:' + rColor + '">' + rText + '</span></div><div class="detail">' + esc(st.remote_detail || "—") + '</div></div>' +
      '<div class="card"><div class="cap">Active Streams</div><div class="val-row"><span class="big-num" style="color:' + (n > 0 ? "var(--gold)" : "var(--text)") + '">' + n + '</span>' + (n > 0 ? '<span class="unit">' + (n === 1 ? "stream" : "streams") + '</span>' : '') + '</div><div class="detail">' + esc(summary) + '</div></div>' +
    '</div>' +
    '<div class="card"><div class="cap">Server Usage</div>' + usageRows + '</div>' +
    streamsHTML;
}

async function poll() {
  try {
    const r = await fetch("/api/status");
    if (!r.ok) return;
    lastStatus = await r.json();
    renderDashboard(lastStatus);
  } catch (_) {}
}

async function doRefresh() {
  await apiPost("/api/refresh");
  setTimeout(poll, 350);
}

async function showSettings(open) {
  settingsOpen = open;
  document.getElementById("view-dashboard").classList.toggle("hidden", open);
  document.getElementById("view-settings").classList.toggle("hidden", !open);
  document.getElementById("btn-settings").classList.toggle("active", open);
  if (open) {
    const r = await fetch("/api/config");
    if (r.ok) {
      const c = await r.json();
      hasSavedToken = !!c.has_token;
      document.getElementById("f-url").value = c.server_url || "";
      document.getElementById("f-token").value = "";
      document.getElementById("f-token").placeholder = hasSavedToken ? "(Saved — leave blank to keep)" : "Paste your X-Plex-Token";
      document.getElementById("f-interval").value = c.poll_interval_sec || 10;
      document.getElementById("f-insecure").checked = !!c.insecure_skip_verify;
      document.getElementById("f-startup").checked = !!c.startup_enabled;
      document.getElementById("f-status").textContent = "";
    }
  }
}

document.getElementById("btn-refresh").onclick = doRefresh;
document.getElementById("btn-settings").onclick = () => showSettings(!settingsOpen);
document.getElementById("btn-open-plex").onclick = () => apiPost("/api/open-plex");
document.getElementById("btn-cancel").onclick = () => showSettings(false);
document.getElementById("btn-detect").onclick = async () => {
  const stEl = document.getElementById("f-status");
  stEl.textContent = "Checking local Plex Preferences.xml…";
  const res = await apiPost("/api/autodetect");
  stEl.textContent = res.message || "";
  stEl.style.color = res.ok ? "var(--green)" : "var(--amber)";
  if (res.ok) {
    hasSavedToken = true;
    document.getElementById("f-url").value = res.server_url || "";
    document.getElementById("f-token").value = "";
    document.getElementById("f-token").placeholder = "(Saved — leave blank to keep)";
    poll();
  }
};
document.getElementById("btn-test").onclick = async () => {
  const stEl = document.getElementById("f-status");
  stEl.style.color = "var(--text2)";
  stEl.textContent = "Testing connection…";
  const res = await apiPost("/api/test", {
    server_url: document.getElementById("f-url").value,
    token: document.getElementById("f-token").value,
    keep_existing_token: hasSavedToken,
    poll_interval_sec: parseInt(document.getElementById("f-interval").value, 10) || 10,
    insecure_skip_verify: document.getElementById("f-insecure").checked
  });
  stEl.textContent = res.message || res.error || "";
  stEl.style.color = res.ok ? "var(--green)" : "var(--red)";
};
document.getElementById("btn-save").onclick = async () => {
  const stEl = document.getElementById("f-status");
  const res = await apiPost("/api/config", {
    server_url: document.getElementById("f-url").value,
    token: document.getElementById("f-token").value,
    keep_existing_token: hasSavedToken,
    poll_interval_sec: parseInt(document.getElementById("f-interval").value, 10) || 10,
    insecure_skip_verify: document.getElementById("f-insecure").checked,
    startup_enabled: document.getElementById("f-startup").checked
  });
  if (res.ok) {
    showSettings(false);
    setTimeout(poll, 350);
  } else {
    stEl.style.color = "var(--red)";
    stEl.textContent = res.error || "Failed to save settings";
  }
};

// Hover tooltips (~900ms delay) on all buttons matching Windows widget behavior.
const tipEl = document.getElementById("tooltip");
let tipTimer = null;
let tipTarget = null;
function hideTip() {
  clearTimeout(tipTimer);
  tipTimer = null;
  tipTarget = null;
  tipEl.classList.remove("show");
}
document.addEventListener("mouseover", e => {
  const el = e.target.closest("[data-tip]");
  if (el === tipTarget) return;
  hideTip();
  if (!el) return;
  tipTarget = el;
  tipTimer = setTimeout(() => {
    if (tipTarget !== el) return;
    tipEl.textContent = el.getAttribute("data-tip") || "";
    tipEl.classList.add("show");
    const r = el.getBoundingClientRect();
    const tw = tipEl.offsetWidth;
    const th = tipEl.offsetHeight;
    let left = r.left + r.width/2 - tw/2;
    left = Math.max(8, Math.min(window.innerWidth - tw - 8, left));
    let top = (r.top + r.bottom)/2 < window.innerHeight/2 ? r.bottom + 6 : r.top - th - 6;
    top = Math.max(8, Math.min(window.innerHeight - th - 8, top));
    tipEl.style.left = left + "px";
    tipEl.style.top = top + "px";
  }, 900);
});
document.addEventListener("mouseout", e => {
  if (tipTarget && !tipTarget.contains(e.relatedTarget)) hideTip();
});
document.addEventListener("mousedown", hideTip);
document.addEventListener("keydown", e => {
  if (e.key === "F5") { e.preventDefault(); doRefresh(); }
  if (e.key === "Escape" && settingsOpen) showSettings(false);
});

if (location.hash === "#settings") showSettings(true);
poll();
setInterval(poll, 1500);
</script>
</body>
</html>
`
