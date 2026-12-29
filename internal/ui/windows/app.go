//go:build windows

package winui

import (
	"github.com/carlso70/PlexTray/internal/config"
	"github.com/carlso70/PlexTray/internal/platform"
	"github.com/carlso70/PlexTray/internal/plex"

	"context"
	"fmt"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

const (
	trayHostClassName = "PlexTrayHostWnd"
	trayIconID        = 1

	cmdOpenWidget  = 1001
	cmdRefreshNow  = 1002
	cmdOpenPlexWeb = 1003
	cmdSettings    = 1004
	cmdStartup     = 1005
	cmdQuit        = 1006
)

// App coordinates the tray icon, hidden host window, polling loop, widget popup, and settings dialog.
type App struct {
	hInstance         uintptr
	trayHwnd          uintptr
	mu                sync.RWMutex
	cfg               config.Config
	cfgPath           string
	status            plex.ServerStatus
	refreshing        bool
	pollWake          chan struct{}
	stopCh            chan struct{}
	lastAutoHide      time.Time
	widget            *WidgetWindow
	settings          *SettingsWindow
	trayIcon          uintptr
	taskbarCreatedMsg uint32

	trayAdded       bool
	lastIconState   plex.RemoteState
	lastIconStreams bool
	stopOnce        sync.Once
	quitOnce        sync.Once
}

var activeTrayApp *App

// NewApp registers and creates the hidden Win32 tray host window.
func NewApp(cfg config.Config, cfgPath string) (*App, error) {
	cfg.Normalize()
	app := &App{
		hInstance: getModuleHandle(),
		cfg:       cfg,
		cfgPath:   cfgPath,
		status: plex.ServerStatus{
			Configured:  cfg.Token != "",
			ServerName:  "Plex Media Server",
			RemoteState: plex.RemoteUnknown,
		},
		pollWake: make(chan struct{}, 1),
		stopCh:   make(chan struct{}),
	}
	if cfg.Token == "" {
		app.status.RemoteState = plex.RemoteOffline
		app.status.Error = "No Plex token configured — open Settings"
	}

	app.taskbarCreatedMsg = registerWindowMessage("TaskbarCreated")
	activeTrayApp = app

	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		LpfnWndProc:   syscall.NewCallback(trayWndProc),
		HInstance:     app.hInstance,
		LpszClassName: utf16Ptr(trayHostClassName),
	}
	if _, err := registerClassEx(&wc); err != nil {
		return nil, fmt.Errorf("register tray host class: %w", err)
	}

	hwnd := createWindowEx(
		0,
		trayHostClassName,
		"PlexTray",
		WS_OVERLAPPED,
		0, 0, 0, 0,
		0, 0, app.hInstance, 0,
	)
	if hwnd == 0 {
		return nil, fmt.Errorf("create tray host window failed")
	}
	app.trayHwnd = hwnd
	return app, nil
}

// GetStatus returns the latest server snapshot and whether a refresh is currently in flight.
func (a *App) GetStatus() (plex.ServerStatus, bool) {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.status, a.refreshing
}

// GetConfig returns a copy of the current configuration.
func (a *App) GetConfig() config.Config {
	a.mu.RLock()
	defer a.mu.RUnlock()
	return a.cfg
}

// UpdateConfig validates, persists, and activates a new configuration, then triggers a refresh.
func (a *App) UpdateConfig(cfg config.Config) error {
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

// TriggerRefresh wakes the background poller for an immediate status check.
func (a *App) TriggerRefresh() {
	select {
	case a.pollWake <- struct{}{}:
	default:
	}
}

// OpenPlexWeb opens the configured Plex Web interface in the default browser.
func (a *App) OpenPlexWeb() {
	cfg := a.GetConfig()
	base := strings.TrimRight(cfg.ServerURL, "/")
	if base == "" {
		base = config.DefaultServerURL
	}
	platform.OpenBrowserURL(base + "/web")
}

// ShowSettings closes the floating widget and opens (or focuses) the Settings window.
func (a *App) ShowSettings() {
	a.HideWidget(false)
	if a.settings != nil {
		a.settings.Show()
	}
}

// ToggleWidget shows or hides the floating widget popup near the cursor/tray icon.
func (a *App) ToggleWidget() {
	if a.widget == nil {
		return
	}
	if a.widget.IsVisible() {
		a.HideWidget(false)
		return
	}
	a.mu.RLock()
	recentlyAutoHidden := time.Since(a.lastAutoHide) < 250*time.Millisecond
	a.mu.RUnlock()
	if recentlyAutoHidden {
		return
	}
	a.ShowWidget()
}

// ShowWidget displays the floating widget near the cursor.
func (a *App) ShowWidget() {
	if a.widget != nil {
		a.widget.ShowNearCursor()
	}
}

// HideWidget hides the floating widget.
func (a *App) HideWidget(autoHide bool) {
	if a.widget != nil {
		a.widget.Hide(autoHide)
	}
}

// NoteAutoHide records when the widget auto-hid on focus loss so an immediate tray click doesn't reopen it.
func (a *App) NoteAutoHide() {
	a.mu.Lock()
	a.lastAutoHide = time.Now()
	a.mu.Unlock()
}

// Quit cleanly tears down UI windows, tray icon, and exits the message loop.
func (a *App) Quit() {
	a.quitOnce.Do(func() {
		a.stopPolling()
		if a.settings != nil {
			a.settings.Destroy()
		}
		if a.widget != nil {
			a.widget.Destroy()
		}
		a.removeTrayIcon()
		a.mu.Lock()
		hwnd := a.trayHwnd
		a.trayHwnd = 0
		a.mu.Unlock()
		if hwnd != 0 {
			destroyWindow(hwnd)
		} else {
			postQuitMessage(0)
		}
	})
}

func (a *App) stopPolling() {
	a.stopOnce.Do(func() {
		close(a.stopCh)
	})
}

// AddTrayIcon registers the notification icon in the Windows system tray.
func (a *App) AddTrayIcon() {
	st, _ := a.GetStatus()
	a.ensureTrayIconHandle(st.RemoteState, st.ActiveStreams > 0)

	nid := a.buildNotifyIconData(st, NIF_MESSAGE|NIF_ICON|NIF_TIP)
	r, _, _ := procShellNotifyIconW.Call(NIM_ADD, uintptr(unsafe.Pointer(&nid)))
	a.trayAdded = r != 0
}

func (a *App) updateTrayIconAndTip() {
	st, _ := a.GetStatus()
	oldIcon := a.trayIcon
	hasStreams := st.ActiveStreams > 0
	var newIcon uintptr
	if a.trayIcon == 0 || st.RemoteState != a.lastIconState || hasStreams != a.lastIconStreams {
		newIcon = createTrayIcon(st.RemoteState, st.ActiveStreams)
		if newIcon != 0 {
			a.trayIcon = newIcon
			a.lastIconState = st.RemoteState
			a.lastIconStreams = hasStreams
		}
	}

	if !a.trayAdded {
		nid := a.buildNotifyIconData(st, NIF_MESSAGE|NIF_ICON|NIF_TIP)
		r, _, _ := procShellNotifyIconW.Call(NIM_ADD, uintptr(unsafe.Pointer(&nid)))
		a.trayAdded = r != 0
	} else {
		nid := a.buildNotifyIconData(st, NIF_ICON|NIF_TIP)
		procShellNotifyIconW.Call(NIM_MODIFY, uintptr(unsafe.Pointer(&nid)))
	}

	// Destroy previous icon only after Explorer has been handed the replacement icon.
	if newIcon != 0 && oldIcon != 0 && oldIcon != newIcon {
		destroyIcon(oldIcon)
	}
}

func (a *App) removeTrayIcon() {
	if a.trayAdded && a.trayHwnd != 0 {
		var nid NOTIFYICONDATAW
		nid.CbSize = uint32(unsafe.Sizeof(nid))
		nid.HWnd = a.trayHwnd
		nid.UID = trayIconID
		procShellNotifyIconW.Call(NIM_DELETE, uintptr(unsafe.Pointer(&nid)))
		a.trayAdded = false
	}
	if a.trayIcon != 0 {
		destroyIcon(a.trayIcon)
		a.trayIcon = 0
	}
}

func (a *App) ensureTrayIconHandle(state plex.RemoteState, hasStreams bool) {
	if a.trayIcon != 0 {
		return
	}
	streams := 0
	if hasStreams {
		streams = 1
	}
	a.trayIcon = createTrayIcon(state, streams)
	a.lastIconState = state
	a.lastIconStreams = hasStreams
}

func (a *App) buildNotifyIconData(st plex.ServerStatus, flags uint32) NOTIFYICONDATAW {
	var nid NOTIFYICONDATAW
	nid.CbSize = uint32(unsafe.Sizeof(nid))
	nid.HWnd = a.trayHwnd
	nid.UID = trayIconID
	nid.UFlags = flags
	nid.UCallbackMessage = wmTrayCallback
	nid.HIcon = a.trayIcon
	copyUTF16Fixed(nid.SzTip[:], formatTrayTooltip(st))
	return nid
}

func copyUTF16Fixed(dst []uint16, s string) {
	if len(dst) == 0 {
		return
	}
	u16, err := syscall.UTF16FromString(s)
	if err != nil {
		u16, _ = syscall.UTF16FromString(strings.ReplaceAll(s, "\x00", ""))
	}
	maxLen := len(dst) - 1
	if len(u16)-1 > maxLen {
		u16 = u16[:maxLen]
	} else if len(u16) > 0 {
		u16 = u16[:len(u16)-1]
	}
	copy(dst, u16)
	dst[len(u16)] = 0
}

func formatTrayTooltip(st plex.ServerStatus) string {
	server := st.ServerName
	if server == "" {
		server = "Plex Media Server"
	}
	if !st.Configured {
		return "PlexTray — Setup Required\nClick tray icon to open Settings"
	}
	if !st.Online {
		errText := st.Error
		if errText == "" {
			errText = "Server unreachable"
		}
		return truncateTooltip(fmt.Sprintf("PlexTray — %s\nOffline: %s", server, errText))
	}

	remoteLabel := "Local Only"
	if st.RemoteState == plex.RemoteAccessible {
		remoteLabel = "Accessible"
	}

	line1 := fmt.Sprintf("PlexTray — %s", server)
	line2 := fmt.Sprintf("Remote: %s | Streams: %d", remoteLabel, st.ActiveStreams)
	var line3 string
	if st.HasResourceStats {
		line3 = fmt.Sprintf("CPU: %.0f%% | RAM: %.0f%% | %.1f Mbps", st.HostCPUPct, st.HostMemPct, st.TotalBandwidthMbps())
	} else {
		line3 = fmt.Sprintf("Bandwidth: %.1f Mbps", st.TotalBandwidthMbps())
	}

	tip := line1 + "\n" + line2 + "\n" + line3
	if len([]rune(tip)) <= 127 {
		return tip
	}
	// Trim server name first so the metrics stay intact.
	overhead := len([]rune("PlexTray — \n" + line2 + "\n" + line3))
	avail := 127 - overhead
	if avail > 4 {
		sr := []rune(server)
		if len(sr) > avail {
			server = string(sr[:avail-1]) + "…"
		}
		return fmt.Sprintf("PlexTray — %s\n%s\n%s", server, line2, line3)
	}
	return truncateTooltip(tip)
}

func truncateTooltip(s string) string {
	r := []rune(s)
	if len(r) <= 127 {
		return s
	}
	return string(r[:126]) + "…"
}

func (a *App) showContextMenu() {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	appendMenuItem(hMenu, MF_STRING, cmdOpenWidget, "Open Widget")
	appendMenuItem(hMenu, MF_STRING, cmdRefreshNow, "Refresh Now")
	appendMenuItem(hMenu, MF_STRING, cmdOpenPlexWeb, "Open Plex Web")
	appendMenuItem(hMenu, MF_SEPARATOR, 0, "")
	appendMenuItem(hMenu, MF_STRING, cmdSettings, "Settings...")

	startupFlags := uint32(MF_STRING)
	if platform.IsStartupEnabled() {
		startupFlags |= MF_CHECKED
	}
	appendMenuItem(hMenu, startupFlags, cmdStartup, "Run at Windows Startup")
	appendMenuItem(hMenu, MF_SEPARATOR, 0, "")
	appendMenuItem(hMenu, MF_STRING, cmdQuit, "Quit")

	pt := getCursorPos()
	// Required by Win32 so clicking outside the popup menu dismisses it immediately.
	setForegroundWindow(a.trayHwnd)
	cmd, _, _ := procTrackPopupMenu.Call(
		hMenu,
		TPM_LEFTALIGN|TPM_BOTTOMALIGN|TPM_RIGHTBUTTON|TPM_RETURNCMD,
		uintptr(pt.X),
		uintptr(pt.Y),
		0,
		a.trayHwnd,
		0,
	)
	postMessage(a.trayHwnd, WM_NULL, 0, 0)

	if cmd != 0 {
		a.handleMenuCommand(uint16(cmd))
	}
}

func appendMenuItem(hMenu uintptr, flags uint32, id uintptr, label string) {
	var textPtr *uint16
	if label != "" {
		textPtr = utf16Ptr(label)
	}
	procAppendMenuW.Call(hMenu, uintptr(flags), id, uintptr(unsafe.Pointer(textPtr)))
}

func (a *App) handleMenuCommand(id uint16) {
	switch id {
	case cmdOpenWidget:
		a.ShowWidget()
	case cmdRefreshNow:
		a.TriggerRefresh()
	case cmdOpenPlexWeb:
		a.OpenPlexWeb()
	case cmdSettings:
		a.ShowSettings()
	case cmdStartup:
		enabled := platform.IsStartupEnabled()
		_ = platform.SetStartupEnabled(!enabled)
	case cmdQuit:
		a.Quit()
	}
}

// pollLoop runs in a background goroutine, fetching Plex status on startup,
// on manual refresh, and at the configured interval.
func (a *App) pollLoop() {
	baseCtx, cancelBase := context.WithCancel(context.Background())
	defer cancelBase()

	go func() {
		<-a.stopCh
		cancelBase()
	}()

	var (
		client    *plex.Client
		clientCfg config.Config
		hasClient bool
	)

	fetchOnce := func() time.Duration {
		cfg := a.GetConfig()
		cfg.Normalize()

		if !hasClient || cfg != clientCfg {
			if client != nil {
				client.CloseIdleConnections()
			}
			client = plex.NewClient(cfg)
			clientCfg = cfg
			hasClient = true
		}

		a.mu.Lock()
		a.refreshing = true
		a.mu.Unlock()
		a.notifyStatusUpdated()

		ctx, cancel := context.WithTimeout(baseCtx, 8*time.Second)
		st := client.FetchStatus(ctx)
		cancel()

		if baseCtx.Err() != nil {
			return time.Duration(cfg.PollIntervalSec) * time.Second
		}

		a.mu.Lock()
		a.status = st
		a.refreshing = false
		a.mu.Unlock()
		a.notifyStatusUpdated()

		return time.Duration(cfg.PollIntervalSec) * time.Second
	}

	interval := fetchOnce()
	timer := time.NewTimer(interval)
	defer timer.Stop()

	for {
		select {
		case <-a.stopCh:
			if client != nil {
				client.CloseIdleConnections()
			}
			return
		case <-a.pollWake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			interval = fetchOnce()
			timer.Reset(interval)
		case <-timer.C:
			interval = fetchOnce()
			timer.Reset(interval)
		}
	}
}

func (a *App) notifyStatusUpdated() {
	a.mu.RLock()
	hwnd := a.trayHwnd
	a.mu.RUnlock()
	if hwnd != 0 {
		postMessage(hwnd, wmStatusUpdated, 0, 0)
	}
}

func trayWndProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	a := activeTrayApp
	if a == nil {
		return defWindowProc(hwnd, msg, wp, lp)
	}

	if a.taskbarCreatedMsg != 0 && msg == a.taskbarCreatedMsg {
		a.trayAdded = false
		a.AddTrayIcon()
		return 0
	}

	switch msg {
	case wmTrayCallback:
		event := uint32(lp & 0xFFFF)
		switch event {
		case WM_LBUTTONUP:
			a.ToggleWidget()
		case WM_RBUTTONUP, WM_CONTEXTMENU:
			a.showContextMenu()
		}
		return 0

	case wmStatusUpdated:
		a.updateTrayIconAndTip()
		if a.widget != nil {
			a.widget.RefreshLayoutAndRepaint()
		}
		return 0

	case wmShowWidget:
		a.ShowWidget()
		return 0

	case WM_COMMAND:
		a.handleMenuCommand(loWord(wp))
		return 0

	case WM_CLOSE:
		a.Quit()
		return 0

	case WM_DESTROY:
		a.removeTrayIcon()
		postQuitMessage(0)
		return 0
	}

	return defWindowProc(hwnd, msg, wp, lp)
}
