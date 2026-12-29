//go:build windows

package winui

import (
	"github.com/carlso70/PlexTray/internal/config"
	"github.com/carlso70/PlexTray/internal/platform"
	"github.com/carlso70/PlexTray/internal/plex"

	"context"
	"net/url"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

// ---------------------------------------------------------------------------
// Native Win32 Settings window.
//
// All methods except the Test Connection goroutine run on the UI thread (the
// thread that owns the message loop). The goroutine only touches s.mu-guarded
// fields and wakes the UI thread with postMessage(hwnd, wmTestResult, 0, 0).
// ---------------------------------------------------------------------------

const settingsClassName = "PlexTraySettingsWnd"

// Control IDs. Save/Cancel use IDOK/IDCANCEL so IsDialogMessageW maps
// Enter -> Save and Esc -> Cancel.
const (
	sidSave        = 1 // IDOK
	sidCancel      = 2 // IDCANCEL
	sidServer      = 101
	sidToken       = 102
	sidInterval    = 103
	sidInsecure    = 104
	sidStartup     = 105
	sidInsecureLbl = 106
	sidStartupLbl  = 107
	sidDetect      = 108
	sidTest        = 109
	sidStatus      = 110
	sidTip         = 111
	sidLabel       = 112
)

// Messages / styles used only by this window (private names, so they never
// collide with the shared constants in win32_windows.go).
const (
	swWM_SETICON          = 0x0080
	swWM_ERASEBKGND       = 0x0014
	swWM_CTLCOLOREDIT     = 0x0133
	swWM_CTLCOLORBTN      = 0x0135
	swWM_CTLCOLORSTATIC   = 0x0138
	swWM_DPICHANGED       = 0x02E0
	swWS_MINIMIZEBOX      = 0x00020000
	swWS_EX_CONTROLPARENT = 0x00010000
	swEM_SETMARGINS       = 0x00D3
	swEC_LEFTRIGHT        = 0x0003
	swSTN_CLICKED         = 0
	swICON_SMALL          = 0
	swICON_BIG            = 1
	swSW_RESTORE          = 9
	swACTCTX_FLAGS        = 0
	swICC_STANDARD        = 0x00004000
)

var (
	swUser32   = syscall.NewLazyDLL("user32.dll")
	swGdi32    = syscall.NewLazyDLL("gdi32.dll")
	swKernel32 = syscall.NewLazyDLL("kernel32.dll")
	swUxtheme  = syscall.NewLazyDLL("uxtheme.dll")
	swComctl32 = syscall.NewLazyDLL("comctl32.dll")

	swProcIsIconic                 = swUser32.NewProc("IsIconic")
	swProcAdjustWindowRectEx       = swUser32.NewProc("AdjustWindowRectEx")
	swProcAdjustWindowRectExForDpi = swUser32.NewProc("AdjustWindowRectExForDpi")
	swProcSetBkColor               = swGdi32.NewProc("SetBkColor")
	swProcSetWindowTheme           = swUxtheme.NewProc("SetWindowTheme")
	swProcCreateActCtxW            = swKernel32.NewProc("CreateActCtxW")
	swProcActivateActCtx           = swKernel32.NewProc("ActivateActCtx")
	swProcDeactivateActCtx         = swKernel32.NewProc("DeactivateActCtx")
	swProcInitCommonControlsEx     = swComctl32.NewProc("InitCommonControlsEx")
)

// Dark palette matching the widget / Windows 11 dark mode.
var (
	swColBg        = winRGB(0x20, 0x20, 0x20)
	swColEditBg    = winRGB(0x2C, 0x2C, 0x2C)
	swColText      = winRGB(0xF0, 0xF0, 0xF0)
	swColLabel     = winRGB(0xD6, 0xD6, 0xD6)
	swColSecondary = winRGB(0x9A, 0x9A, 0x9A)
	swColOK        = winRGB(0x6C, 0xCB, 0x5F)
	swColErr       = winRGB(0xFF, 0x6B, 0x6B)
	swColBusy      = winRGB(0xE5, 0xA0, 0x0D) // Plex gold
)

type settingsStatusKind int

const (
	statusInfo settingsStatusKind = iota
	statusOK
	statusErr
	statusBusy
)

// SettingsWindow is the single-instance native settings dialog.
type SettingsWindow struct {
	app *App

	hwnd uintptr
	dpi  uint32

	// GDI resources owned by the window (released on WM_DESTROY).
	font      uintptr
	fontLabel uintptr
	fontSmall uintptr
	bgBrush   uintptr
	editBrush uintptr
	icon      uintptr

	// Child controls.
	hLblServer, hServer     uintptr
	hLblToken, hToken, hTip uintptr
	hLblInterval, hInterval uintptr
	hInsecure, hInsecureLbl uintptr
	hStartup, hStartupLbl   uintptr
	hStatus                 uintptr
	hDetect, hTest          uintptr
	hSave, hCancel          uintptr

	statusKind settingsStatusKind

	// Guarded by mu: written by the Test Connection goroutine.
	mu         sync.Mutex
	testSeq    int
	testResult *plex.ServerStatus
}

var (
	settingsActive     *SettingsWindow
	settingsClassOnce  sync.Once
	settingsClassOK    bool
	settingsWndProcPtr = syscall.NewCallback(settingsWndProc)

	swActCtxOnce sync.Once
	swActCtx     uintptr // comctl32 v6 activation context (process lifetime)
)

// NewSettingsWindow prepares (but does not create) the settings window.
func NewSettingsWindow(app *App) *SettingsWindow {
	return &SettingsWindow{app: app}
}

// IsOpen reports whether the settings window currently exists.
func (s *SettingsWindow) IsOpen() bool {
	return s != nil && s.hwnd != 0
}

// Destroy closes the settings window (if open) without saving.
func (s *SettingsWindow) Destroy() {
	if s != nil && s.hwnd != 0 {
		destroyWindow(s.hwnd)
	}
}

// Show opens the settings window, or brings the existing one to the front.
func (s *SettingsWindow) Show() {
	if s == nil {
		return
	}
	if s.hwnd != 0 {
		if r, _, _ := swProcIsIconic.Call(s.hwnd); r != 0 {
			showWindow(s.hwnd, swSW_RESTORE)
		} else {
			showWindow(s.hwnd, SW_SHOW)
		}
		setForegroundWindow(s.hwnd)
		return
	}
	s.create()
}

// ---------------------------------------------------------------------------
// Creation & layout
// ---------------------------------------------------------------------------

func settingsRegisterClass() bool {
	settingsClassOnce.Do(func() {
		wc := WNDCLASSEXW{
			Style:         CS_HREDRAW | CS_VREDRAW,
			LpfnWndProc:   settingsWndProcPtr,
			HInstance:     getModuleHandle(),
			HCursor:       loadCursor(IDC_ARROW),
			LpszClassName: utf16Ptr(settingsClassName),
		}
		wc.CbSize = uint32(unsafe.Sizeof(wc))
		_, err := registerClassEx(&wc)
		settingsClassOK = err == nil
	})
	return settingsClassOK
}

const (
	settingsStyle   = WS_OVERLAPPED | WS_CAPTION | WS_SYSMENU | swWS_MINIMIZEBOX
	settingsExStyle = swWS_EX_CONTROLPARENT
)

// Layout metrics at 96 DPI.
const (
	slClientW = 480
	slClientH = 372
	slMargin  = 18
)

func (s *SettingsWindow) create() {
	if !settingsRegisterClass() {
		return
	}

	// Open on the monitor under the cursor.
	work := getWorkAreaForPoint(getCursorPos())

	settingsActive = s
	hwnd := createWindowEx(settingsExStyle, settingsClassName, "PlexTray Settings",
		settingsStyle, work.Left, work.Top, 200, 200, 0, 0, getModuleHandle(), 0)
	if hwnd == 0 {
		settingsActive = nil
		return
	}
	s.hwnd = hwnd
	s.dpi = getWindowDPI(hwnd)
	if s.dpi == 0 {
		s.dpi = 96
	}

	applyDarkWindowChrome(hwnd, false)

	s.bgBrush = createSolidBrush(swColBg)
	s.editBrush = createSolidBrush(swColEditBg)
	s.createFonts()

	// Window icon: current remote state, freed on WM_DESTROY.
	st, _ := s.app.GetStatus()
	s.icon = createTrayIcon(st.RemoteState, st.ActiveStreams)
	if s.icon != 0 {
		sendMessage(hwnd, swWM_SETICON, swICON_SMALL, s.icon)
		sendMessage(hwnd, swWM_SETICON, swICON_BIG, s.icon)
	}

	s.createControls()
	s.loadValues()
	s.layout()

	// Size & center the window in the work area for the current DPI.
	w, h := s.windowSizeForDPI(s.dpi)
	x := work.Left + (work.Right-work.Left-w)/2
	y := work.Top + (work.Bottom-work.Top-h)/2
	if x < work.Left {
		x = work.Left
	}
	if y < work.Top {
		y = work.Top
	}
	setWindowPos(hwnd, 0, x, y, w, h, SWP_NOZORDER|SWP_NOACTIVATE)

	registerDialogWindow(hwnd)

	showWindow(hwnd, SW_SHOW)
	setForegroundWindow(hwnd)
	setFocus(s.hServer)
	sendMessage(s.hServer, EM_SETSEL, 0, ^uintptr(0))
}

func (s *SettingsWindow) windowSizeForDPI(dpi uint32) (int32, int32) {
	rc := RECT{Right: scaleDPI(slClientW, dpi), Bottom: scaleDPI(slClientH, dpi)}
	ok := false
	if swProcAdjustWindowRectExForDpi.Find() == nil {
		r, _, _ := swProcAdjustWindowRectExForDpi.Call(uintptr(unsafe.Pointer(&rc)),
			uintptr(settingsStyle), 0, uintptr(settingsExStyle), uintptr(dpi))
		ok = r != 0
	}
	if !ok {
		swProcAdjustWindowRectEx.Call(uintptr(unsafe.Pointer(&rc)),
			uintptr(settingsStyle), 0, uintptr(settingsExStyle))
	}
	return rc.Right - rc.Left, rc.Bottom - rc.Top
}

func (s *SettingsWindow) createFonts() {
	s.font = createFont(scaleDPI(15, s.dpi), FW_NORMAL, "Segoe UI")
	s.fontLabel = createFont(scaleDPI(15, s.dpi), FW_SEMIBOLD, "Segoe UI")
	s.fontSmall = createFont(scaleDPI(13, s.dpi), FW_NORMAL, "Segoe UI")
}

func (s *SettingsWindow) freeFonts() {
	for _, f := range []*uintptr{&s.font, &s.fontLabel, &s.fontSmall} {
		if *f != 0 {
			deleteObject(*f)
			*f = 0
		}
	}
}

// swEnsureActCtx builds a Common Controls v6 activation context so the child
// controls get modern visual styles (and dark themes) even if the executable
// has no embedded manifest. Failure is harmless: classic controls are used.
func swEnsureActCtx() uintptr {
	swActCtxOnce.Do(func() {
		if swProcCreateActCtxW.Find() != nil {
			return
		}
		const manifest = `<?xml version="1.0" encoding="UTF-8" standalone="yes"?>
<assembly xmlns="urn:schemas-microsoft-com:asm.v1" manifestVersion="1.0">
  <dependency>
    <dependentAssembly>
      <assemblyIdentity type="win32" name="Microsoft.Windows.Common-Controls" version="6.0.0.0" processorArchitecture="*" publicKeyToken="6595b64144ccf1df" language="*"/>
    </dependentAssembly>
  </dependency>
</assembly>
`
		f, err := os.CreateTemp("", "PlexTray-*.manifest")
		if err != nil {
			return
		}
		path := f.Name()
		defer os.Remove(path)
		if _, err := f.WriteString(manifest); err != nil {
			_ = f.Close()
			return
		}
		if err := f.Close(); err != nil {
			return
		}
		src, err := syscall.UTF16PtrFromString(path)
		if err != nil {
			return
		}
		// ACTCTXW (x64): cbSize, dwFlags, lpSource, wProcessorArchitecture,
		// wLangId, lpAssemblyDirectory, lpResourceName, lpApplicationName, hModule.
		type actCtxW struct {
			CbSize                 uint32
			DwFlags                uint32
			LpSource               *uint16
			WProcessorArchitecture uint16
			WLangID                uint16
			LpAssemblyDirectory    *uint16
			LpResourceName         *uint16
			LpApplicationName      *uint16
			HModule                uintptr
		}
		ac := actCtxW{DwFlags: swACTCTX_FLAGS, LpSource: src}
		ac.CbSize = uint32(unsafe.Sizeof(ac))
		h, _, _ := swProcCreateActCtxW.Call(uintptr(unsafe.Pointer(&ac)))
		if h != 0 && h != ^uintptr(0) { // INVALID_HANDLE_VALUE
			swActCtx = h
		}
	})
	return swActCtx
}

func (s *SettingsWindow) createControls() {
	// Activate comctl32 v6 for the duration of child-control creation.
	var cookie uintptr
	activated := false
	if ctx := swEnsureActCtx(); ctx != 0 {
		if r, _, _ := swProcActivateActCtx.Call(ctx, uintptr(unsafe.Pointer(&cookie))); r != 0 {
			activated = true
			if swProcInitCommonControlsEx.Find() == nil {
				icc := struct{ DwSize, DwICC uint32 }{8, swICC_STANDARD}
				swProcInitCommonControlsEx.Call(uintptr(unsafe.Pointer(&icc)))
			}
		}
	}
	defer func() {
		if activated {
			swProcDeactivateActCtx.Call(0, cookie)
		}
	}()

	inst := getModuleHandle()
	child := func(class, text string, style uint32, id uintptr) uintptr {
		h := createWindowEx(0, class, text, WS_CHILD|WS_VISIBLE|style,
			0, 0, 10, 10, s.hwnd, id, inst, 0)
		return h
	}
	const label = SS_LEFT | SS_NOPREFIX
	const edit = WS_TABSTOP | WS_BORDER | ES_AUTOHSCROLL

	s.hLblServer = child("STATIC", "Server URL", label, sidLabel)
	s.hServer = child("EDIT", "", edit|WS_GROUP, sidServer)

	s.hLblToken = child("STATIC", "Plex Token (X-Plex-Token)", label, sidLabel)
	s.hToken = child("EDIT", "", edit|ES_PASSWORD, sidToken)
	s.hTip = child("STATIC",
		"Tip: In Plex Web open any item -> Get Info -> View XML -> copy X-Plex-Token from URL.",
		label, sidTip)

	s.hLblInterval = child("STATIC", "Refresh Interval (seconds)", label, sidLabel)
	s.hInterval = child("EDIT", "", edit|ES_NUMBER, sidInterval)

	// Checkboxes are drawn without text and paired with a clickable STATIC
	// label so the caption follows our dark palette (themed checkbox text
	// ignores WM_CTLCOLORSTATIC text colour).
	s.hInsecure = child("BUTTON", "", WS_TABSTOP|BS_AUTOCHECKBOX, sidInsecure)
	s.hInsecureLbl = child("STATIC", "Allow self-signed HTTPS certificates", label|SS_NOTIFY, sidInsecureLbl)
	s.hStartup = child("BUTTON", "", WS_TABSTOP|BS_AUTOCHECKBOX, sidStartup)
	s.hStartupLbl = child("STATIC", "Run at Windows Startup", label|SS_NOTIFY, sidStartupLbl)

	s.hStatus = child("STATIC", "", label, sidStatus)

	s.hDetect = child("BUTTON", "Auto-Detect Local", WS_TABSTOP|WS_GROUP|BS_PUSHBUTTON, sidDetect)
	s.hTest = child("BUTTON", "Test Connection", WS_TABSTOP|BS_PUSHBUTTON, sidTest)
	s.hSave = child("BUTTON", "Save", WS_TABSTOP|BS_DEFPUSHBUTTON, sidSave)
	s.hCancel = child("BUTTON", "Cancel", WS_TABSTOP|BS_PUSHBUTTON, sidCancel)

	// Dark themes (no-ops on systems without them).
	if swProcSetWindowTheme.Find() == nil {
		for _, h := range []uintptr{s.hServer, s.hToken, s.hInterval} {
			swSetTheme(h, "DarkMode_CFD")
		}
		for _, h := range []uintptr{s.hInsecure, s.hStartup, s.hDetect, s.hTest, s.hSave, s.hCancel} {
			swSetTheme(h, "DarkMode_Explorer")
		}
	}

	sendMessage(s.hInterval, EM_SETLIMITTEXT, 3, 0)
	cueServer := utf16Ptr(config.DefaultServerURL)
	sendMessage(s.hServer, EM_SETCUEBANNER, 1, uintptr(unsafe.Pointer(cueServer)))
	runtime.KeepAlive(cueServer)
	cueToken := utf16Ptr("Paste your X-Plex-Token")
	sendMessage(s.hToken, EM_SETCUEBANNER, 1, uintptr(unsafe.Pointer(cueToken)))
	runtime.KeepAlive(cueToken)
}

func swSetTheme(hwnd uintptr, name string) {
	if hwnd == 0 {
		return
	}
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return
	}
	swProcSetWindowTheme.Call(hwnd, uintptr(unsafe.Pointer(p)), 0)
}

// layout positions every control and applies fonts for the current DPI.
func (s *SettingsWindow) layout() {
	d := s.dpi
	sc := func(v int32) int32 { return scaleDPI(v, d) }
	place := func(h uintptr, x, y, w, ht int32, font uintptr) {
		if h == 0 {
			return
		}
		setWindowPos(h, 0, sc(x), sc(y), sc(w), sc(ht), SWP_NOZORDER|SWP_NOACTIVATE)
		if font != 0 {
			setFont(h, font)
		}
	}
	const m, fullW = slMargin, slClientW - 2*slMargin

	place(s.hLblServer, m, 14, fullW, 20, s.fontLabel)
	place(s.hServer, m, 36, fullW, 26, s.font)

	place(s.hLblToken, m, 74, fullW, 20, s.fontLabel)
	place(s.hToken, m, 96, fullW, 26, s.font)
	place(s.hTip, m, 126, fullW, 34, s.fontSmall)

	place(s.hLblInterval, m, 164, fullW, 20, s.fontLabel)
	place(s.hInterval, m, 186, 90, 26, s.font)

	place(s.hInsecure, m, 224, 20, 22, s.font)
	place(s.hInsecureLbl, m+24, 226, fullW-24, 20, s.font)
	place(s.hStartup, m, 252, 20, 22, s.font)
	place(s.hStartupLbl, m+24, 254, fullW-24, 20, s.font)

	place(s.hStatus, m, 284, fullW, 38, s.font)

	const by, bh = 326, 30
	place(s.hDetect, m, by, 128, bh, s.font)
	place(s.hTest, m+136, by, 120, bh, s.font)
	place(s.hCancel, slClientW-m-84, by, 84, bh, s.font)
	place(s.hSave, slClientW-m-84-8-84, by, 84, bh, s.font)

	// Comfortable inner padding for the edit boxes.
	pad := uintptr(sc(5))
	for _, h := range []uintptr{s.hServer, s.hToken, s.hInterval} {
		sendMessage(h, swEM_SETMARGINS, swEC_LEFTRIGHT, pad|pad<<16)
	}
	invalidateRect(s.hwnd, nil, true)
}

func (s *SettingsWindow) loadValues() {
	cfg := s.app.GetConfig()
	setWindowText(s.hServer, cfg.ServerURL)
	setWindowText(s.hToken, cfg.Token)
	interval := cfg.PollIntervalSec
	if interval <= 0 {
		interval = config.DefaultPollInterval
	}
	setWindowText(s.hInterval, strconv.Itoa(interval))
	setCheckbox(s.hInsecure, cfg.InsecureSkipVerify)
	setCheckbox(s.hStartup, platform.IsStartupEnabled())

	if strings.TrimSpace(cfg.Token) == "" {
		s.setStatus("No token configured. Click Auto-Detect Local or paste your X-Plex-Token.", statusInfo)
	} else {
		s.setStatus("Edit settings, then Test Connection or Save.", statusInfo)
	}
}

// ---------------------------------------------------------------------------
// Form handling
// ---------------------------------------------------------------------------

func (s *SettingsWindow) setStatus(text string, kind settingsStatusKind) {
	s.statusKind = kind
	if s.hStatus != 0 {
		setWindowText(s.hStatus, text)
		invalidateRect(s.hStatus, nil, true)
	}
}

// readForm validates the form and returns a normalized config. On error it
// reports the problem in the status line, focuses the offending field and
// returns ok=false.
func (s *SettingsWindow) readForm() (config.Config, bool) {
	cfg := s.app.GetConfig()

	server := strings.TrimSpace(getWindowText(s.hServer))
	if server == "" {
		server = config.DefaultServerURL
	}
	cfg.ServerURL = server
	cfg.Token = strings.TrimSpace(getWindowText(s.hToken))
	cfg.InsecureSkipVerify = getCheckbox(s.hInsecure)

	intervalText := strings.TrimSpace(getWindowText(s.hInterval))
	interval := config.DefaultPollInterval
	if intervalText != "" {
		n, err := strconv.Atoi(intervalText)
		if err != nil || n < config.MinPollInterval || n > config.MaxPollInterval {
			s.setStatus("Refresh interval must be a number between "+strconv.Itoa(config.MinPollInterval)+
				" and "+strconv.Itoa(config.MaxPollInterval)+" seconds.", statusErr)
			s.focusField(s.hInterval)
			return cfg, false
		}
		interval = n
	}
	cfg.PollIntervalSec = interval

	cfg.Normalize()
	u, err := url.Parse(cfg.ServerURL)
	if err != nil || u.Hostname() == "" || strings.ContainsAny(cfg.ServerURL, " \t") {
		s.setStatus("Server URL is not valid. Example: http://192.168.1.50:32400", statusErr)
		s.focusField(s.hServer)
		return cfg, false
	}
	return cfg, true
}

func (s *SettingsWindow) focusField(h uintptr) {
	setFocus(h)
	sendMessage(h, EM_SETSEL, 0, ^uintptr(0))
}

func (s *SettingsWindow) onAutoDetect() {
	serverURL, token, ok := platform.DetectLocalPlex()
	if !ok {
		s.setStatus("No local Plex Media Server found in Registry.", statusErr)
		return
	}
	setWindowText(s.hServer, serverURL)
	setWindowText(s.hToken, token)
	s.setStatus("Found local Plex Media Server; URL and token filled in. Click Test Connection or Save.", statusOK)
}

func (s *SettingsWindow) onTest() {
	cfg, ok := s.readForm()
	if !ok {
		return
	}
	if cfg.Token == "" {
		s.setStatus("Enter your X-Plex-Token (or click Auto-Detect Local) before testing.", statusErr)
		s.focusField(s.hToken)
		return
	}

	s.mu.Lock()
	s.testSeq++
	seq := s.testSeq
	s.testResult = nil
	s.mu.Unlock()

	enableWindow(s.hTest, false)
	s.setStatus("Testing connection to "+cfg.ServerURL+" ...", statusBusy)

	hwnd := s.hwnd
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
		defer cancel()
		client := plex.NewClient(cfg)
		st := client.FetchStatus(ctx)
		client.CloseIdleConnections()

		s.mu.Lock()
		current := seq == s.testSeq
		if current {
			s.testResult = &st
		}
		s.mu.Unlock()
		if current {
			postMessage(hwnd, wmTestResult, 0, 0)
		}
	}()
}

func (s *SettingsWindow) onTestResult() {
	s.mu.Lock()
	res := s.testResult
	s.testResult = nil
	s.mu.Unlock()

	enableWindow(s.hTest, true)
	if res == nil {
		return
	}
	if !res.Online || res.Error != "" {
		msg := res.Error
		if msg == "" {
			msg = "server did not respond"
		}
		s.setStatus("Connection failed: "+msg, statusErr)
		return
	}

	name := res.ServerName
	if name == "" {
		name = "Plex Media Server"
	}
	version := res.Version
	if version == "" {
		version = "unknown version"
	}
	streams := strconv.Itoa(res.ActiveStreams) + " active stream"
	if res.ActiveStreams != 1 {
		streams += "s"
	}
	s.setStatus("Connected to \""+name+"\" ("+version+") — Remote: "+settingsRemoteText(*res)+
		" · "+streams, statusOK)
}

func settingsRemoteText(st plex.ServerStatus) string {
	var label string
	switch st.RemoteState {
	case plex.RemoteAccessible:
		label = "Accessible"
	case plex.RemoteLocalOnly:
		label = "Local only"
	case plex.RemoteOffline:
		label = "Offline"
	default:
		label = "Unknown"
	}
	if d := strings.TrimSpace(st.RemoteDetail); d != "" && st.RemoteState != plex.RemoteOffline {
		label += " (" + d + ")"
	}
	return label
}

func (s *SettingsWindow) onSave() {
	cfg, ok := s.readForm()
	if !ok {
		return
	}
	if err := s.app.UpdateConfig(cfg); err != nil {
		s.setStatus("Could not save settings: "+err.Error(), statusErr)
		return
	}
	want := getCheckbox(s.hStartup)
	if err := platform.SetStartupEnabled(want); err != nil {
		s.setStatus("Settings saved, but Windows Startup could not be changed: "+err.Error(), statusErr)
		return
	}
	destroyWindow(s.hwnd)
}

// ---------------------------------------------------------------------------
// Window procedure
// ---------------------------------------------------------------------------

func settingsWndProc(hwnd, msg, wParam, lParam uintptr) uintptr {
	s := settingsActive
	if s == nil || (s.hwnd != 0 && s.hwnd != hwnd) {
		return defWindowProc(hwnd, uint32(msg), wParam, lParam)
	}
	return s.wndProc(hwnd, uint32(msg), wParam, lParam)
}

func (s *SettingsWindow) wndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case WM_COMMAND:
		id := loWord(wParam)
		code := hiWord(wParam)
		switch id {
		case sidSave:
			if code == BN_CLICKED {
				s.onSave()
			}
			return 0
		case sidCancel:
			if code == BN_CLICKED {
				destroyWindow(hwnd)
			}
			return 0
		case sidDetect:
			if code == BN_CLICKED {
				s.onAutoDetect()
			}
			return 0
		case sidTest:
			if code == BN_CLICKED {
				s.onTest()
			}
			return 0
		case sidInsecureLbl:
			if code == swSTN_CLICKED {
				setCheckbox(s.hInsecure, !getCheckbox(s.hInsecure))
				setFocus(s.hInsecure)
			}
			return 0
		case sidStartupLbl:
			if code == swSTN_CLICKED {
				setCheckbox(s.hStartup, !getCheckbox(s.hStartup))
				setFocus(s.hStartup)
			}
			return 0
		}

	case wmTestResult:
		s.onTestResult()
		return 0

	case swWM_ERASEBKGND:
		if s.bgBrush != 0 {
			rc := getClientRect(hwnd)
			fillRect(wParam, &rc, s.bgBrush)
			return 1
		}

	case swWM_CTLCOLORSTATIC:
		hdc, ctl := wParam, lParam
		color := swColLabel
		switch ctl {
		case s.hTip:
			color = swColSecondary
		case s.hInsecureLbl, s.hStartupLbl:
			color = swColText
		case s.hStatus:
			switch s.statusKind {
			case statusOK:
				color = swColOK
			case statusErr:
				color = swColErr
			case statusBusy:
				color = swColBusy
			default:
				color = swColSecondary
			}
		}
		setTextColor(hdc, color)
		swProcSetBkColor.Call(hdc, uintptr(swColBg))
		return s.bgBrush

	case swWM_CTLCOLOREDIT:
		hdc := wParam
		setTextColor(hdc, swColText)
		swProcSetBkColor.Call(hdc, uintptr(swColEditBg))
		return s.editBrush

	case swWM_CTLCOLORBTN:
		swProcSetBkColor.Call(wParam, uintptr(swColBg))
		return s.bgBrush

	case swWM_DPICHANGED:
		newDPI := uint32(loWord(wParam))
		if newDPI == 0 || newDPI == s.dpi {
			break
		}
		oldFont, oldLabel, oldSmall := s.font, s.fontLabel, s.fontSmall
		s.dpi = newDPI
		s.createFonts()
		s.layout()
		for _, f := range []uintptr{oldFont, oldLabel, oldSmall} {
			if f != 0 {
				deleteObject(f)
			}
		}
		// Use the suggested position, but our own exact size for the new DPI.
		if lParam != 0 {
			suggested := (*RECT)(*(*unsafe.Pointer)(unsafe.Pointer(&lParam)))
			w, h := s.windowSizeForDPI(newDPI)
			setWindowPos(hwnd, 0, suggested.Left, suggested.Top, w, h, SWP_NOZORDER|SWP_NOACTIVATE)
		}
		return 0

	case WM_CLOSE:
		destroyWindow(hwnd)
		return 0

	case WM_DESTROY:
		unregisterDialogWindow(hwnd)
		s.mu.Lock()
		s.testSeq++ // invalidate any in-flight Test Connection
		s.testResult = nil
		s.mu.Unlock()
		s.freeFonts()
		for _, b := range []*uintptr{&s.bgBrush, &s.editBrush} {
			if *b != 0 {
				deleteObject(*b)
				*b = 0
			}
		}
		if s.icon != 0 {
			destroyIcon(s.icon)
			s.icon = 0
		}
		s.hLblServer, s.hServer, s.hLblToken, s.hToken, s.hTip = 0, 0, 0, 0, 0
		s.hLblInterval, s.hInterval, s.hInsecure, s.hInsecureLbl = 0, 0, 0, 0
		s.hStartup, s.hStartupLbl, s.hStatus = 0, 0, 0
		s.hDetect, s.hTest, s.hSave, s.hCancel = 0, 0, 0, 0
		s.hwnd = 0
		if settingsActive == s {
			settingsActive = nil
		}
		return 0
	}
	return defWindowProc(hwnd, msg, wParam, lParam)
}
