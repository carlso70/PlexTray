//go:build linux

package linuxui

import (
	"github.com/carlso70/PlexTray/internal/config"
	"github.com/carlso70/PlexTray/internal/platform"
	"github.com/carlso70/PlexTray/internal/plex"

	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

// LinuxApp coordinates polling, StatusNotifierItem tray, and the floating widget server.
type LinuxApp struct {
	mu         sync.RWMutex
	cfg        config.Config
	cfgPath    string
	status     plex.ServerStatus
	refreshing bool

	pollWake chan struct{}
	stopCh   chan struct{}
	stopOnce sync.Once

	tray   *LinuxTray
	widget *LinuxWidgetServer
}

func NewLinuxApp(cfg config.Config, cfgPath string) *LinuxApp {
	cfg.Normalize()
	return &LinuxApp{
		cfg:     cfg,
		cfgPath: cfgPath,
		status: plex.ServerStatus{
			Configured: cfg.Token != "",
			ServerName: "Plex Media Server",
		},
		pollWake: make(chan struct{}, 1),
		stopCh:   make(chan struct{}),
	}
}

func (a *LinuxApp) GetStatus() (plex.ServerStatus, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.status, a.refreshing
}

func (a *LinuxApp) GetConfig() config.Config {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg
}

func (a *LinuxApp) UpdateConfig(cfg config.Config) error {
	cfg.Normalize()
	if err := config.Save(a.cfgPath, cfg); err != nil {
		return err
	}
	a.mu.Lock()
	a.cfg = cfg
	a.status.Configured = cfg.Token != ""
	a.mu.Unlock()
	a.TriggerRefresh()
	return nil
}

func (a *LinuxApp) TriggerRefresh() {
	select {
	case a.pollWake <- struct{}{}:
	default:
	}
}

func (a *LinuxApp) OpenPlexWeb() {
	cfg := a.GetConfig()
	if cfg.ServerURL == "" {
		return
	}
	platform.OpenBrowserURL(strings.TrimRight(cfg.ServerURL, "/") + "/web")
}

func (a *LinuxApp) OpenWidget(openSettings bool) {
	if a.widget != nil {
		a.widget.OpenWindow(openSettings)
	}
}

func (a *LinuxApp) Quit() {
	a.stopOnce.Do(func() {
		close(a.stopCh)
	})
}

func (a *LinuxApp) pollLoop() {
	var client *plex.Client
	var lastURL, lastToken string
	var lastInsecure bool

	fetchOnce := func() {
		cfg := a.GetConfig()
		if client == nil || cfg.ServerURL != lastURL || cfg.Token != lastToken || cfg.InsecureSkipVerify != lastInsecure {
			client = plex.NewClient(cfg)
			lastURL = cfg.ServerURL
			lastToken = cfg.Token
			lastInsecure = cfg.InsecureSkipVerify
		}

		a.mu.Lock()
		a.refreshing = true
		a.mu.Unlock()

		ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
		done := make(chan struct{})
		go func() {
			select {
			case <-a.stopCh:
				cancel()
			case <-done:
			}
		}()

		st := client.FetchStatus(ctx)
		close(done)
		cancel()

		a.mu.Lock()
		a.status = st
		a.refreshing = false
		a.mu.Unlock()

		if a.tray != nil {
			a.tray.Update(st)
		}
	}

	fetchOnce()

	for {
		interval := time.Duration(a.GetConfig().PollIntervalSec) * time.Second
		if interval < config.MinPollInterval*time.Second {
			interval = config.DefaultPollInterval * time.Second
		}
		timer := time.NewTimer(interval)
		select {
		case <-a.stopCh:
			timer.Stop()
			return
		case <-a.pollWake:
			timer.Stop()
			fetchOnce()
		case <-timer.C:
			fetchOnce()
		}
	}
}

func singleInstanceSocketPath() string {
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		return filepath.Join(dir, "plextray.sock")
	}
	dir := filepath.Join(os.TempDir(), fmt.Sprintf("plextray-%d", os.Getuid()))
	_ = os.MkdirAll(dir, 0o700)
	return filepath.Join(dir, "plextray.sock")
}

// acquireSingleInstance returns a listener if this is the primary instance, or
// signals the running instance to open its widget and returns (nil, true, nil).
func acquireSingleInstance(sockPath string, openSettings bool) (net.Listener, bool, error) {
	if conn, err := net.DialTimeout("unix", sockPath, 500*time.Millisecond); err == nil {
		cmd := "show\n"
		if openSettings {
			cmd = "settings\n"
		}
		_, _ = conn.Write([]byte(cmd))
		_ = conn.Close()
		return nil, true, nil
	}
	_ = os.Remove(sockPath)
	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, false, err
	}
	_ = os.Chmod(sockPath, 0o600)
	return ln, false, nil
}

func Run() {
	flagWidget := flag.Bool("widget", false, "Open the floating widget window immediately on startup")
	flagSettings := flag.Bool("settings", false, "Open the Settings view immediately on startup")
	flagStatus := flag.Bool("status", false, "Print current server status and exit")
	flagJSON := flag.Bool("json", false, "Format --status output as JSON")
	flag.Parse()

	cfgPath := config.Path()
	cfg, exists, err := config.Load(cfgPath)
	if err != nil {
		cfg = config.Default()
	}
	if !exists || cfg.Token == "" {
		if url, tok, ok := platform.DetectLocalPlex(); ok {
			cfg.ServerURL = url
			cfg.Token = tok
			_ = config.Save(cfgPath, cfg)
		}
	}

	if *flagStatus {
		ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
		defer cancel()
		st := plex.NewClient(cfg).FetchStatus(ctx)
		if *flagJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(buildAPIStatus(st, cfg, false))
		} else {
			printHumanStatus(st)
		}
		if !st.Online {
			os.Exit(1)
		}
		return
	}

	sockPath := singleInstanceSocketPath()
	instLn, alreadyRunning, err := acquireSingleInstance(sockPath, *flagSettings)
	if alreadyRunning {
		return
	}
	if err == nil && instLn != nil {
		defer func() {
			_ = instLn.Close()
			_ = os.Remove(sockPath)
		}()
	}

	app := NewLinuxApp(cfg, cfgPath)

	widget, err := NewLinuxWidgetServer(app)
	if err != nil {
		fmt.Fprintf(os.Stderr, "PlexTray: failed to start local widget server: %v\n", err)
		os.Exit(1)
	}
	app.widget = widget
	defer widget.Close()

	tray, trayErr := NewLinuxTray(app)
	if trayErr != nil {
		fmt.Fprintf(os.Stderr, "PlexTray: system tray unavailable (%v); widget running at %s\n", trayErr, widget.LaunchURL(false))
	} else {
		app.tray = tray
		defer tray.Close()
	}

	if instLn != nil {
		go func() {
			for {
				c, err := instLn.Accept()
				if err != nil {
					return
				}
				line, _ := bufio.NewReader(c).ReadString('\n')
				_ = c.Close()
				app.OpenWidget(strings.TrimSpace(line) == "settings")
			}
		}()
	}

	go app.pollLoop()

	if *flagWidget || *flagSettings || trayErr != nil {
		app.OpenWidget(*flagSettings)
	}

	sigCh := make(chan os.Signal, 2)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	select {
	case <-sigCh:
		app.Quit()
	case <-app.stopCh:
	}
}

func printHumanStatus(st plex.ServerStatus) {
	if !st.Configured {
		fmt.Println("PlexTray: not configured (run plextray --settings)")
		return
	}
	if !st.Online {
		fmt.Printf("%s: Offline (%s)\n", st.ServerName, st.Error)
		return
	}
	remote := "Local Only"
	if st.RemoteState == plex.RemoteAccessible {
		remote = "Accessible"
	}
	fmt.Printf("%s (%s) — Online\n", st.ServerName, st.Version)
	fmt.Printf("Remote Access: %s", remote)
	if st.RemoteDetail != "" {
		fmt.Printf(" (%s)", st.RemoteDetail)
	}
	fmt.Println()
	fmt.Printf("Active Streams: %d (Direct: %d, Transcode: %d)\n",
		st.ActiveStreams, st.DirectPlayCount+st.DirectStreamCnt, st.TranscodeCount)
	if st.HasResourceStats {
		fmt.Printf("CPU: Host %.0f%% (Plex %.0f%%) | Memory: Host %.0f%% (Plex %.0f%%)\n",
			st.HostCPUPct, st.PlexCPUPct, st.HostMemPct, st.PlexMemPct)
	}
	fmt.Printf("Bandwidth: %.1f Mbps (WAN %.1f · LAN %.1f)\n",
		st.TotalBandwidthMbps(), st.BandwidthWANMbps, st.BandwidthLANMbps)
}
