//go:build windows

package winui

import (
	"github.com/carlso70/PlexTray/internal/plex"

	"fmt"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

// ---------------------------------------------------------------------------
// Palette (COLORREF = 0x00BBGGRR)
// ---------------------------------------------------------------------------

var (
	clrBg        = winRGB(0x14, 0x17, 0x1D)
	clrCard      = winRGB(0x1C, 0x20, 0x29)
	clrCardEdge  = winRGB(0x2B, 0x31, 0x40)
	clrDivider   = winRGB(0x24, 0x29, 0x36)
	clrFooter    = winRGB(0x10, 0x13, 0x18)
	clrGold      = winRGB(0xE5, 0xA0, 0x0D)
	clrText      = winRGB(0xF3, 0xF4, 0xF6)
	clrText2     = winRGB(0x9C, 0xA3, 0xAF)
	clrMuted     = winRGB(0x6B, 0x72, 0x80)
	clrGreen     = winRGB(0x22, 0xC5, 0x5E)
	clrAmber     = winRGB(0xF5, 0x9E, 0x0B)
	clrRed       = winRGB(0xEF, 0x44, 0x44)
	clrSky       = winRGB(0x38, 0xBD, 0xF8)
	clrHover     = winRGB(0x26, 0x2B, 0x37)
	clrTrack     = winRGB(0x2B, 0x31, 0x40)
	clrGoldHover = winRGB(0xF2, 0xB4, 0x2E)
	clrTipBg     = winRGB(0x0D, 0x10, 0x16)
	clrTipEdge   = winRGB(0x3F, 0x48, 0x5E)
	clrTipShadow = winRGB(0x08, 0x0A, 0x0E)
)

// blendColor mixes COLORREF a toward b by t (0..1).
func blendColor(a, b uint32, t float64) uint32 {
	if t < 0 {
		t = 0
	}
	if t > 1 {
		t = 1
	}
	mix := func(sh uint) uint32 {
		ca := float64((a >> sh) & 0xFF)
		cb := float64((b >> sh) & 0xFF)
		return uint32(ca+(cb-ca)*t+0.5) & 0xFF
	}
	return mix(0) | mix(8)<<8 | mix(16)<<16
}

// ---------------------------------------------------------------------------
// Layout constants (logical 96-DPI pixels)
// ---------------------------------------------------------------------------

const (
	wgtClassName      = "PlexTrayWidgetWnd"
	wgtTimerID        = 0x5701
	wgtTooltipTimerID = 0x5702
	wgtTooltipDelayMs = 900

	lyWidth        = 376
	lyPad          = 12
	lyGap          = 10
	lyHeaderH      = 52
	lyFooterH      = 34
	lyBannerH      = 116
	lyStripH       = 76
	lyCardHead     = 34 // top padding + caps label + gap
	lyMetricH      = 36
	lyNoteH        = 26
	lyStreamRowH   = 42
	lyMoreH        = 24
	lyMaxStreams   = 4
	lyCardBottom   = 4
	lyStreamBottom = 6
)

// Hit-test targets.
const (
	hitNone = iota
	hitRefresh
	hitSettings
	hitBannerPrimary
	hitBannerSecondary
	hitOpenPlex
)

type hitRect struct {
	id int
	rc RECT
}

type widgetFonts struct {
	dpi    uint32
	title  uintptr
	body   uintptr
	semi   uintptr
	bold   uintptr
	small  uintptr
	label  uintptr
	big    uintptr
	pill   uintptr
	icon   uintptr
	iconSm uintptr
	glyph  uintptr
}

func (f *widgetFonts) release() {
	for _, h := range []uintptr{f.title, f.body, f.semi, f.bold, f.small, f.label, f.big, f.pill, f.icon, f.iconSm, f.glyph} {
		if h != 0 {
			deleteObject(h)
		}
	}
	*f = widgetFonts{}
}

func (f *widgetFonts) ensure(dpi uint32) {
	if f.dpi == dpi && f.body != 0 {
		return
	}
	f.release()
	f.dpi = dpi
	s := func(v int32) int32 { return scaleDPI(v, dpi) }
	const ui = "Segoe UI"
	f.title = createFont(s(15), FW_BOLD, ui)
	f.body = createFont(s(12), FW_NORMAL, ui)
	f.semi = createFont(s(12), FW_SEMIBOLD, ui)
	f.bold = createFont(s(13), FW_SEMIBOLD, ui)
	f.small = createFont(s(11), FW_NORMAL, ui)
	f.label = createFont(s(10), FW_BOLD, ui)
	f.big = createFont(s(22), FW_BOLD, ui)
	f.pill = createFont(s(10), FW_SEMIBOLD, ui)
	f.icon = createFont(s(15), FW_NORMAL, "Segoe MDL2 Assets")
	f.iconSm = createFont(s(10), FW_NORMAL, "Segoe MDL2 Assets")
	f.glyph = createFont(s(14), FW_BOLD, ui)
}

// MDL2 glyphs (present on Windows 10 & 11).
const (
	glyphRefresh  = "\uE72C"
	glyphSettings = "\uE713"
	glyphOpenNew  = "\uE8A7"
)

// ---------------------------------------------------------------------------
// WidgetWindow
// ---------------------------------------------------------------------------

// WidgetWindow is the floating dark popup bar shown from the tray icon.
type WidgetWindow struct {
	app  *App
	hwnd uintptr

	dpi    uint32
	width  int32 // physical px
	height int32 // physical px

	visible        bool
	timerOn        bool
	tooltipTimerOn bool
	tracking       bool
	anchorBottom   bool
	hover          int
	tooltipTarget  int
	pressed        int
	hits           []hitRect

	fonts       widgetFonts
	cursorArrow uintptr
	cursorHand  uintptr
}

var (
	activeWidget      *WidgetWindow
	widgetWndProcPtr  uintptr
	widgetClassAtomOK bool
)

// NewWidgetWindow registers the widget class and creates the hidden popup.
func NewWidgetWindow(app *App) (*WidgetWindow, error) {
	w := &WidgetWindow{app: app, anchorBottom: true, dpi: 96}
	activeWidget = w

	hInst := getModuleHandle()
	w.cursorArrow = loadCursor(IDC_ARROW)
	w.cursorHand = loadCursor(IDC_HAND)

	if !widgetClassAtomOK {
		if widgetWndProcPtr == 0 {
			widgetWndProcPtr = syscall.NewCallback(widgetWndProc)
		}
		wc := WNDCLASSEXW{
			CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
			Style:         CS_HREDRAW | CS_VREDRAW,
			LpfnWndProc:   widgetWndProcPtr,
			HInstance:     hInst,
			HCursor:       w.cursorArrow,
			LpszClassName: utf16Ptr(wgtClassName),
		}
		if _, err := registerClassEx(&wc); err != nil {
			return nil, fmt.Errorf("RegisterClassExW failed for widget window: %w", err)
		}
		widgetClassAtomOK = true
	}

	hwnd := createWindowEx(
		WS_EX_TOOLWINDOW|WS_EX_TOPMOST,
		wgtClassName, "PlexTray",
		WS_POPUP|WS_CLIPSIBLINGS,
		0, 0, scaleDPI(lyWidth, 96), scaleDPI(200, 96),
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return nil, fmt.Errorf("CreateWindowExW failed for widget window")
	}
	w.hwnd = hwnd
	applyDarkWindowChrome(hwnd, true)
	w.dpi = w.currentDPI()
	w.fonts.ensure(w.dpi)
	w.width, w.height = w.computeSize()
	return w, nil
}

func (w *WidgetWindow) currentDPI() uint32 {
	d := getWindowDPI(w.hwnd)
	if d == 0 {
		d = 96
	}
	return d
}

func (w *WidgetWindow) s(v int32) int32 { return scaleDPI(v, w.dpi) }

func (w *WidgetWindow) status() (plex.ServerStatus, bool) {
	if w.app == nil {
		return plex.ServerStatus{}, false
	}
	return w.app.GetStatus()
}

// computeSize returns the physical window size for the current status & DPI.
func (w *WidgetWindow) computeSize() (int32, int32) {
	st, _ := w.status()
	return w.s(lyWidth), w.s(contentHeight(st))
}

// contentHeight computes the logical height of the widget for a status snapshot.
func contentHeight(st plex.ServerStatus) int32 {
	h := int32(lyHeaderH + lyPad)
	if !st.Configured || !st.Online {
		h += lyBannerH + lyPad
	} else {
		h += lyStripH + lyGap
		h += usageCardHeight(st)
		if len(st.Streams) > 0 {
			h += lyGap + streamsCardHeight(st)
		}
		h += lyPad
	}
	h += lyFooterH
	return h
}

func usageCardHeight(st plex.ServerStatus) int32 {
	h := int32(lyCardHead)
	if st.HasResourceStats {
		h += 2 * lyMetricH
	} else {
		h += lyNoteH
	}
	h += lyMetricH + lyCardBottom
	return h
}

func streamsCardHeight(st plex.ServerStatus) int32 {
	n := len(st.Streams)
	shown := n
	if shown > lyMaxStreams {
		shown = lyMaxStreams
	}
	h := int32(lyCardHead-4) + int32(shown)*lyStreamRowH
	if n > lyMaxStreams {
		h += lyMoreH
	}
	return h + lyStreamBottom
}

// ShowNearCursor positions the widget above the taskbar near the cursor and shows it.
func (w *WidgetWindow) ShowNearCursor() {
	if w.hwnd == 0 {
		return
	}
	pt := getCursorPos()
	w.placeNear(pt)
	// If the window landed on a monitor with a different DPI, re-measure and re-place.
	if d := w.currentDPI(); d != w.dpi {
		w.dpi = d
		w.fonts.ensure(d)
		w.placeNear(pt)
	}
	w.hover, w.pressed = hitNone, hitNone
	w.clearTooltip()
	showWindow(w.hwnd, SW_SHOW)
	setForegroundWindow(w.hwnd)
	w.visible = true
	w.startTimer()
	invalidateRect(w.hwnd, nil, false)
}

func (w *WidgetWindow) placeNear(pt POINT) {
	w.width, w.height = w.computeSize()
	work := getWorkAreaForPoint(pt)
	m := w.s(10)
	ww, hh := w.width, w.height

	var x, y int32
	switch {
	case pt.Y >= work.Bottom: // taskbar at bottom
		x, y = pt.X-ww/2, work.Bottom-hh-m
		w.anchorBottom = true
	case pt.Y < work.Top: // taskbar at top
		x, y = pt.X-ww/2, work.Top+m
		w.anchorBottom = false
	case pt.X < work.Left: // taskbar at left
		x, y = work.Left+m, work.Bottom-hh-m
		w.anchorBottom = true
	case pt.X >= work.Right: // taskbar at right
		x, y = work.Right-ww-m, work.Bottom-hh-m
		w.anchorBottom = true
	default: // invoked from inside the work area (menu, second instance, ...)
		x, y = pt.X-ww/2, pt.Y-hh-m
		w.anchorBottom = true
		if y < work.Top+m {
			y = pt.Y + m
			w.anchorBottom = false
		}
	}
	x, y = clampToWork(x, y, ww, hh, work, m)
	setWindowPos(w.hwnd, HWND_TOPMOST, x, y, ww, hh, SWP_NOACTIVATE)
}

func clampToWork(x, y, ww, hh int32, work RECT, m int32) (int32, int32) {
	if x+ww > work.Right-m {
		x = work.Right - m - ww
	}
	if x < work.Left+m {
		x = work.Left + m
	}
	if y+hh > work.Bottom-m {
		y = work.Bottom - m - hh
	}
	if y < work.Top+m {
		y = work.Top + m
	}
	return x, y
}

// Hide hides the widget; autoHide=true means it was dismissed by focus loss.
func (w *WidgetWindow) Hide(autoHide bool) {
	if w.hwnd == 0 {
		return
	}
	wasVisible := w.visible || isWindowVisible(w.hwnd)
	w.stopTimer()
	w.clearTooltip()
	w.visible = false
	w.hover, w.pressed = hitNone, hitNone
	if wasVisible {
		showWindow(w.hwnd, SW_HIDE)
	}
	if autoHide && w.app != nil {
		w.app.NoteAutoHide()
	}
}

// IsVisible reports whether the widget is currently shown.
func (w *WidgetWindow) IsVisible() bool {
	return w.hwnd != 0 && w.visible && isWindowVisible(w.hwnd)
}

// RefreshLayoutAndRepaint recomputes height from the latest status and repaints.
// While visible, the bottom edge stays anchored so the widget grows upward.
func (w *WidgetWindow) RefreshLayoutAndRepaint() {
	if w.hwnd == 0 {
		return
	}
	if !w.IsVisible() {
		w.width, w.height = w.computeSize()
		return
	}
	newW, newH := w.computeSize()
	if newH != w.height || newW != w.width {
		wr := getWindowRect(w.hwnd)
		pt := POINT{X: wr.Left + (wr.Right-wr.Left)/2, Y: wr.Top + (wr.Bottom-wr.Top)/2}
		work := getWorkAreaForPoint(pt)
		x := wr.Left
		y := wr.Top
		if w.anchorBottom {
			y = wr.Bottom - newH
		}
		x, y = clampToWork(x, y, newW, newH, work, w.s(10))
		w.width, w.height = newW, newH
		setWindowPos(w.hwnd, HWND_TOPMOST, x, y, newW, newH, SWP_NOACTIVATE)
	}
	invalidateRect(w.hwnd, nil, false)
}

// Destroy tears down the window and releases all GDI resources.
func (w *WidgetWindow) Destroy() {
	w.stopTimer()
	w.clearTooltip()
	if w.hwnd != 0 {
		h := w.hwnd
		w.hwnd = 0
		w.visible = false
		destroyWindow(h)
	}
	w.fonts.release()
	if activeWidget == w {
		activeWidget = nil
	}
}

func (w *WidgetWindow) startTimer() {
	if !w.timerOn && w.hwnd != 0 {
		setTimer(w.hwnd, wgtTimerID, 1000)
		w.timerOn = true
	}
}

func (w *WidgetWindow) stopTimer() {
	if w.timerOn && w.hwnd != 0 {
		killTimer(w.hwnd, wgtTimerID)
	}
	w.timerOn = false
}

func (w *WidgetWindow) startTooltipTimer() {
	if w.hwnd == 0 {
		return
	}
	w.stopTooltipTimer()
	setTimer(w.hwnd, wgtTooltipTimerID, wgtTooltipDelayMs)
	w.tooltipTimerOn = true
}

func (w *WidgetWindow) stopTooltipTimer() {
	if w.tooltipTimerOn && w.hwnd != 0 {
		killTimer(w.hwnd, wgtTooltipTimerID)
	}
	w.tooltipTimerOn = false
}

func (w *WidgetWindow) clearTooltip() {
	w.stopTooltipTimer()
	w.tooltipTarget = hitNone
}

// ---------------------------------------------------------------------------
// Window procedure & input
// ---------------------------------------------------------------------------

func widgetWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	w := activeWidget
	if w == nil || (w.hwnd != 0 && w.hwnd != hwnd) {
		return defWindowProc(hwnd, msg, wParam, lParam)
	}
	switch msg {
	case WM_ERASEBKGND:
		return 1
	case WM_PAINT:
		w.paint(hwnd)
		return 0
	case WM_ACTIVATE:
		if loWord(wParam) == WA_INACTIVE && w.visible {
			if w.app == nil || w.app.settings == nil || !w.app.settings.IsOpen() {
				w.Hide(true)
			}
		}
		return 0
	case WM_KEYDOWN:
		switch wParam {
		case VK_ESCAPE:
			w.Hide(false)
			return 0
		case VK_F5:
			if w.app != nil {
				w.app.TriggerRefresh()
				invalidateRect(hwnd, nil, false)
			}
			return 0
		}
	case WM_TIMER:
		switch wParam {
		case wgtTimerID:
			if w.visible {
				invalidateRect(hwnd, nil, false)
			} else {
				w.stopTimer()
			}
			return 0
		case wgtTooltipTimerID:
			w.stopTooltipTimer()
			if w.visible && w.hover != hitNone {
				w.tooltipTarget = w.hover
				invalidateRect(hwnd, nil, false)
			}
			return 0
		}
	case WM_MOUSEMOVE:
		if !w.tracking {
			trackMouseLeave(hwnd)
			w.tracking = true
		}
		w.setHover(w.hitTest(getXLParam(lParam), getYLParam(lParam)))
		return 0
	case WM_MOUSELEAVE:
		w.tracking = false
		w.pressed = hitNone
		w.setHover(hitNone)
		return 0
	case WM_LBUTTONDOWN:
		w.clearTooltip()
		w.pressed = w.hitTest(getXLParam(lParam), getYLParam(lParam))
		invalidateRect(hwnd, nil, false)
		return 0
	case WM_LBUTTONUP:
		id := w.hitTest(getXLParam(lParam), getYLParam(lParam))
		p := w.pressed
		w.pressed = hitNone
		if id != hitNone && id == p {
			w.activate(id)
		}
		return 0
	case WM_SETCURSOR:
		if loWord(lParam) == HTCLIENT {
			if w.hover != hitNone {
				setCursor(w.cursorHand)
			} else {
				setCursor(w.cursorArrow)
			}
			return 1
		}
	case WM_DPICHANGED:
		w.dpi = uint32(loWord(wParam))
		if w.dpi == 0 {
			w.dpi = 96
		}
		w.fonts.ensure(w.dpi)
		if lParam != 0 {
			suggested := (*RECT)(*(*unsafe.Pointer)(unsafe.Pointer(&lParam)))
			newW, newH := w.computeSize()
			x, y := suggested.Left, suggested.Top
			if w.anchorBottom {
				y = suggested.Bottom - newH
			}
			work := getWorkAreaForPoint(POINT{X: suggested.Left + (suggested.Right-suggested.Left)/2, Y: suggested.Top + (suggested.Bottom-suggested.Top)/2})
			x, y = clampToWork(x, y, newW, newH, work, w.s(10))
			w.width, w.height = newW, newH
			setWindowPos(hwnd, HWND_TOPMOST, x, y, newW, newH, SWP_NOACTIVATE)
		}
		invalidateRect(hwnd, nil, false)
		return 0
	case WM_CLOSE:
		w.Hide(false)
		return 0
	case WM_DESTROY:
		w.stopTimer()
		w.clearTooltip()
		w.fonts.release()
		w.hwnd = 0
		w.visible = false
		return 0
	}
	return defWindowProc(hwnd, msg, wParam, lParam)
}

func (w *WidgetWindow) hitTest(x, y int32) int {
	for _, h := range w.hits {
		if x >= h.rc.Left && x < h.rc.Right && y >= h.rc.Top && y < h.rc.Bottom {
			return h.id
		}
	}
	return hitNone
}

func (w *WidgetWindow) setHover(id int) {
	if id == w.hover {
		return
	}
	w.hover = id
	w.clearTooltip()
	if id != hitNone {
		setCursor(w.cursorHand)
		w.startTooltipTimer()
	} else {
		setCursor(w.cursorArrow)
	}
	invalidateRect(w.hwnd, nil, false)
}

func (w *WidgetWindow) activate(id int) {
	if w.app == nil {
		return
	}
	st, _ := w.status()
	switch id {
	case hitRefresh:
		w.app.TriggerRefresh()
		invalidateRect(w.hwnd, nil, false)
	case hitSettings:
		w.Hide(false)
		w.app.ShowSettings()
	case hitBannerPrimary:
		if !st.Configured {
			w.Hide(false)
			w.app.ShowSettings()
		} else {
			w.app.TriggerRefresh()
			invalidateRect(w.hwnd, nil, false)
		}
	case hitBannerSecondary:
		w.Hide(false)
		w.app.ShowSettings()
	case hitOpenPlex:
		w.Hide(false)
		w.app.OpenPlexWeb()
	}
}

// ---------------------------------------------------------------------------
// Painting
// ---------------------------------------------------------------------------

// painter wraps a memory DC with DPI-aware drawing helpers. Every GDI object it
// creates is selected out and deleted before the helper returns.
type painter struct {
	hdc uintptr
	dpi uint32
	w   *WidgetWindow
}

func (p *painter) s(v int32) int32 { return scaleDPI(v, p.dpi) }

func (p *painter) rc(x, y, wd, ht int32) RECT {
	return RECT{Left: p.s(x), Top: p.s(y), Right: p.s(x + wd), Bottom: p.s(y + ht)}
}

func (p *painter) fill(r RECT, color uint32) {
	br := createSolidBrush(color)
	fillRect(p.hdc, &r, br)
	deleteObject(br)
}

// round draws a rounded rectangle (physical rect) with fill and optional border.
func (p *painter) round(r RECT, radius int32, fillColor uint32, border uint32, hasBorder bool) {
	br := createSolidBrush(fillColor)
	var pen uintptr
	if hasBorder {
		pen = createPen(PS_SOLID, 1, border)
	} else {
		pen = createPen(PS_SOLID, 1, fillColor)
	}
	oldBr := selectObject(p.hdc, br)
	oldPen := selectObject(p.hdc, pen)
	d := radius * 2
	roundRect(p.hdc, r.Left, r.Top, r.Right, r.Bottom, d, d)
	selectObject(p.hdc, oldPen)
	selectObject(p.hdc, oldBr)
	deleteObject(pen)
	deleteObject(br)
}

func (p *painter) dot(cx, cy, radius int32, color uint32) {
	br := createSolidBrush(color)
	pen := createPen(PS_SOLID, 1, color)
	oldBr := selectObject(p.hdc, br)
	oldPen := selectObject(p.hdc, pen)
	ellipse(p.hdc, cx-radius, cy-radius, cx+radius+1, cy+radius+1)
	selectObject(p.hdc, oldPen)
	selectObject(p.hdc, oldBr)
	deleteObject(pen)
	deleteObject(br)
}

func (p *painter) hline(x1, x2, y int32, color uint32) {
	p.fill(RECT{Left: x1, Top: y, Right: x2, Bottom: y + maxI32(1, p.s(1))}, color)
}

func (p *painter) text(s string, r RECT, font uintptr, color uint32, flags uint32) {
	old := selectObject(p.hdc, font)
	setTextColor(p.hdc, color)
	drawText(p.hdc, s, &r, flags|DT_NOPREFIX)
	selectObject(p.hdc, old)
}

func (p *painter) measure(s string, font uintptr) int32 {
	if s == "" {
		return 0
	}
	old := selectObject(p.hdc, font)
	r := RECT{Right: 10000, Bottom: 1000}
	drawText(p.hdc, s, &r, DT_CALCRECT|DT_SINGLELINE|DT_NOPREFIX)
	selectObject(p.hdc, old)
	return r.Right - r.Left
}

// bar draws a rounded horizontal progress bar (physical coordinates).
func (p *painter) bar(x, y, wd, ht int32, frac float64, color uint32) {
	if frac < 0 {
		frac = 0
	}
	if frac > 1 {
		frac = 1
	}
	rad := ht / 2
	p.round(RECT{Left: x, Top: y, Right: x + wd, Bottom: y + ht}, rad, clrTrack, 0, false)
	if frac > 0 {
		fw := int32(float64(wd)*frac + 0.5)
		if fw < ht {
			fw = ht
		}
		if fw > wd {
			fw = wd
		}
		p.round(RECT{Left: x, Top: y, Right: x + fw, Bottom: y + ht}, rad, color, 0, false)
	}
}

const (
	dtLeftLine  = DT_LEFT | DT_VCENTER | DT_SINGLELINE | DT_END_ELLIPSIS
	dtRightLine = DT_RIGHT | DT_VCENTER | DT_SINGLELINE
	dtCenter    = DT_CENTER | DT_VCENTER | DT_SINGLELINE
)

func (w *WidgetWindow) paint(hwnd uintptr) {
	var ps PAINTSTRUCT
	hdc := beginPaint(hwnd, &ps)
	if hdc == 0 {
		return
	}
	defer endPaint(hwnd, &ps)

	cr := getClientRect(hwnd)
	cw, ch := cr.Right-cr.Left, cr.Bottom-cr.Top
	if cw <= 0 || ch <= 0 {
		return
	}

	memDC := createCompatibleDC(hdc)
	if memDC == 0 {
		return
	}
	bmp := createCompatibleBitmap(hdc, cw, ch)
	if bmp == 0 {
		deleteDC(memDC)
		return
	}
	oldBmp := selectObject(memDC, bmp)

	w.fonts.ensure(w.dpi)
	setBkMode(memDC, TRANSPARENT)
	p := &painter{hdc: memDC, dpi: w.dpi, w: w}
	w.hits = w.hits[:0]
	w.render(p, cw, ch)

	bitBlt(hdc, 0, 0, cw, ch, memDC, 0, 0, SRCCOPY)

	selectObject(memDC, oldBmp)
	deleteObject(bmp)
	deleteDC(memDC)
}

func (w *WidgetWindow) addHit(id int, r RECT) {
	w.hits = append(w.hits, hitRect{id: id, rc: r})
}

func (w *WidgetWindow) render(p *painter, cw, ch int32) {
	st, refreshing := w.status()
	f := &w.fonts

	p.fill(RECT{Right: cw, Bottom: ch}, clrBg)

	w.renderHeader(p, st, refreshing, cw)

	y := int32(lyHeaderH + lyPad)
	if !st.Configured || !st.Online {
		w.renderBanner(p, st, refreshing, y)
	} else {
		y = w.renderStrip(p, st, y)
		y += lyGap
		y = w.renderUsage(p, st, y)
		if len(st.Streams) > 0 {
			y += lyGap
			w.renderStreams(p, st, y)
		}
	}

	// Footer, anchored to the client bottom.
	fh := p.s(lyFooterH)
	ftop := ch - fh
	p.fill(RECT{Top: ftop, Right: cw, Bottom: ch}, clrFooter)
	p.hline(0, cw, ftop, clrDivider)

	left := w.footerText(st, refreshing)
	linkTxt := "Open Plex"
	linkW := p.measure(linkTxt, f.semi)
	iconW := p.s(14)
	padR := p.s(lyPad)
	linkRight := cw - padR
	linkLeft := linkRight - linkW - p.s(4) - iconW
	hitR := RECT{Left: linkLeft - p.s(6), Top: ftop + p.s(4), Right: cw - p.s(6), Bottom: ch - p.s(4)}
	linkColor := clrGold
	if w.hover == hitOpenPlex {
		p.round(hitR, p.s(6), clrHover, 0, false)
		linkColor = clrGoldHover
	}
	p.text(linkTxt, RECT{Left: linkLeft, Top: ftop, Right: linkLeft + linkW + p.s(2), Bottom: ch}, f.semi, linkColor, dtLeftLine)
	p.text(glyphOpenNew, RECT{Left: linkRight - iconW, Top: ftop + p.s(1), Right: linkRight, Bottom: ch}, f.iconSm, linkColor, dtCenter)
	w.addHit(hitOpenPlex, hitR)

	ltColor := clrMuted
	if refreshing {
		ltColor = clrText2
	}
	p.text(left, RECT{Left: padR, Top: ftop, Right: linkLeft - p.s(12), Bottom: ch}, f.small, ltColor, dtLeftLine)

	w.renderTooltip(p, st, cw, ch)
}

func (w *WidgetWindow) tooltipText(id int, st plex.ServerStatus) string {
	switch id {
	case hitRefresh:
		return "Refresh status (F5)"
	case hitSettings:
		return "Open Settings"
	case hitOpenPlex:
		return "Open Plex Web in browser"
	case hitBannerPrimary:
		if !st.Configured {
			return "Configure Plex server"
		}
		return "Retry connection now"
	case hitBannerSecondary:
		return "Open Settings"
	default:
		return ""
	}
}

func (w *WidgetWindow) renderTooltip(p *painter, st plex.ServerStatus, cw, ch int32) {
	if w.tooltipTarget == hitNone || w.tooltipTarget != w.hover {
		return
	}
	label := w.tooltipText(w.tooltipTarget, st)
	if label == "" {
		return
	}
	var anchor RECT
	found := false
	for _, h := range w.hits {
		if h.id == w.tooltipTarget {
			anchor = h.rc
			found = true
			break
		}
	}
	if !found {
		return
	}

	f := &w.fonts
	padX := p.s(9)
	tipW := p.measure(label, f.small) + padX*2
	tipH := p.s(24)
	margin := p.s(8)
	gap := p.s(6)

	// Center horizontally over the button, clamped inside the widget bounds.
	cx := (anchor.Left + anchor.Right) / 2
	left := cx - tipW/2
	if left+tipW > cw-margin {
		left = cw - margin - tipW
	}
	if left < margin {
		left = margin
	}

	// Place below upper-half buttons (e.g. header icons) and above lower-half buttons (e.g. footer link).
	var top int32
	if (anchor.Top+anchor.Bottom)/2 < ch/2 {
		top = anchor.Bottom + gap
		if top+tipH > ch-margin {
			top = anchor.Top - gap - tipH
		}
	} else {
		top = anchor.Top - gap - tipH
		if top < margin {
			top = anchor.Bottom + gap
		}
	}

	r := RECT{Left: left, Top: top, Right: left + tipW, Bottom: top + tipH}
	shadow := RECT{Left: r.Left, Top: r.Top + p.s(2), Right: r.Right, Bottom: r.Bottom + p.s(2)}
	p.round(shadow, p.s(6), clrTipShadow, 0, false)
	p.round(r, p.s(6), clrTipBg, clrTipEdge, true)
	p.text(label, r, f.small, clrText, dtCenter)
}

func (w *WidgetWindow) footerText(st plex.ServerStatus, refreshing bool) string {
	if refreshing {
		return "Refreshing…"
	}
	interval := 0
	if w.app != nil {
		interval = w.app.GetConfig().PollIntervalSec
	}
	suffix := ""
	if interval > 0 {
		suffix = fmt.Sprintf(" · %ds", interval)
	}
	if st.FetchedAt.IsZero() {
		return "Connecting…"
	}
	return "Updated " + humanAgo(time.Since(st.FetchedAt)) + suffix
}

func humanAgo(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	sec := int(d / time.Second)
	switch {
	case sec < 2:
		return "just now"
	case sec < 60:
		return fmt.Sprintf("%ds ago", sec)
	case sec < 3600:
		return fmt.Sprintf("%dm ago", sec/60)
	default:
		return fmt.Sprintf("%dh ago", sec/3600)
	}
}

func (w *WidgetWindow) renderHeader(p *painter, st plex.ServerStatus, refreshing bool, cw int32) {
	f := &w.fonts

	// Plex gold badge with a crisp drawn chevron.
	bx, by, bs := int32(lyPad), int32(12), int32(28)
	p.round(p.rc(bx, by, bs, bs), p.s(8), clrGold, 0, false)
	pen := createPen(PS_SOLID, maxI32(2, p.s(3)), clrBg)
	oldPen := selectObject(p.hdc, pen)
	moveToEx(p.hdc, p.s(bx+11), p.s(by+8))
	lineTo(p.hdc, p.s(bx+18), p.s(by+14))
	lineTo(p.hdc, p.s(bx+11), p.s(by+20))
	selectObject(p.hdc, oldPen)
	deleteObject(pen)

	// Icon buttons (right side).
	btn := int32(30)
	setX := int32(lyWidth - lyPad - btn)
	refX := setX - 4 - btn
	w.iconButton(p, hitRefresh, glyphRefresh, refX, 11, btn, refreshing)
	w.iconButton(p, hitSettings, glyphSettings, setX, 11, btn, false)

	// Server name + version badge.
	name := strings.TrimSpace(st.ServerName)
	if name == "" {
		if st.Configured {
			name = "Plex Media Server"
		} else {
			name = "PlexTray"
		}
	}
	nameX := p.s(bx + bs + 10)
	availRight := p.s(refX - 8)
	ver := strings.TrimSpace(st.Version)
	if ver != "" && !strings.HasPrefix(ver, "v") && !strings.HasPrefix(ver, "V") {
		ver = plex.ShortVersion(ver)
	}
	verW := int32(0)
	if ver != "" {
		verW = p.measure(ver, f.pill) + p.s(12)
	}
	maxName := availRight - nameX
	if verW > 0 {
		maxName -= verW + p.s(8)
	}
	nameW := p.measure(name, f.title)
	if nameW > maxName {
		nameW = maxName
	}
	if nameW < 0 {
		nameW = 0
	}
	p.text(name, RECT{Left: nameX, Top: p.s(8), Right: nameX + nameW, Bottom: p.s(28)}, f.title, clrText, dtLeftLine)
	if verW > 0 {
		vx := nameX + nameW + p.s(8)
		vr := RECT{Left: vx, Top: p.s(11), Right: vx + verW, Bottom: p.s(26)}
		p.round(vr, p.s(5), clrCard, clrCardEdge, true)
		p.text(ver, vr, f.pill, clrText2, dtCenter)
	}

	// Sub line: status dot + state + platform.
	var dotC uint32
	var sub string
	switch {
	case !st.Configured:
		dotC, sub = clrAmber, "Not configured"
	case !st.Online:
		dotC, sub = clrRed, "Offline"
	default:
		dotC, sub = clrGreen, "Online"
		if st.Platform != "" {
			sub += " · " + st.Platform
		}
	}
	if st.FetchedAt.IsZero() && st.Configured {
		dotC, sub = clrMuted, "Connecting…"
	}
	p.dot(nameX+p.s(3), p.s(37), p.s(3), dotC)
	p.text(sub, RECT{Left: nameX + p.s(11), Top: p.s(29), Right: availRight, Bottom: p.s(45)}, f.small, clrText2, dtLeftLine)

	p.hline(0, cw, p.s(lyHeaderH)-1, clrDivider)
}

func (w *WidgetWindow) iconButton(p *painter, id int, glyph string, x, y, size int32, active bool) {
	r := p.rc(x, y, size, size)
	color := clrText2
	if w.hover == id {
		p.round(r, p.s(7), clrHover, 0, false)
		color = clrText
	}
	if active {
		color = clrGold
	}
	p.text(glyph, r, w.fonts.icon, color, dtCenter)
	w.addHit(id, r)
}

// pillButton draws a clickable button and returns its physical width.
func (w *WidgetWindow) pillButton(p *painter, id int, label string, x, y int32, primary bool) int32 {
	f := &w.fonts
	tw := p.measure(label, f.semi)
	r := RECT{Left: x, Top: y, Right: x + tw + p.s(28), Bottom: y + p.s(28)}
	hov := w.hover == id
	if primary {
		bg := clrGold
		if hov {
			bg = clrGoldHover
		}
		p.round(r, p.s(7), bg, 0, false)
		p.text(label, r, f.semi, clrBg, dtCenter)
	} else {
		bg := clrCard
		if hov {
			bg = clrHover
		}
		p.round(r, p.s(7), bg, clrCardEdge, true)
		p.text(label, r, f.semi, clrText, dtCenter)
	}
	w.addHit(id, r)
	return r.Right - r.Left
}

func (w *WidgetWindow) renderBanner(p *painter, st plex.ServerStatus, refreshing bool, y int32) {
	f := &w.fonts
	accent := clrRed
	badgeGlyph := "!"
	title := "Plex server unreachable"
	msg := st.Error
	if msg == "" {
		msg = "Could not connect to Plex Media Server."
	}
	detail := ""
	if w.app != nil {
		detail = "Server: " + w.app.GetConfig().ServerURL
	}
	if st.FetchedAt.IsZero() && st.Configured {
		accent = clrSky
		badgeGlyph = "…"
		title = "Connecting to Plex…"
		msg = "Fetching server status and metrics."
	} else if !st.Configured {
		accent = clrAmber
		title = "Setup required"
		msg = "Connect PlexTray to your Plex Media Server."
		detail = "Auto-detect locally or enter Server URL + X-Plex-Token."
	}

	x := int32(lyPad)
	wd := int32(lyWidth - 2*lyPad)
	card := p.rc(x, y, wd, lyBannerH)
	p.round(card, p.s(10), blendColor(clrBg, accent, 0.10), blendColor(clrBg, accent, 0.38), true)

	// Alert icon.
	p.dot(p.s(x+23), p.s(y+23), p.s(11), accent)
	p.text(badgeGlyph, p.rc(x+12, y+12, 23, 23), f.glyph, clrBg, dtCenter)

	tx := x + 44
	tw := wd - 44 - 12
	p.text(title, p.rc(tx, y+12, tw, 20), f.bold, clrText, dtLeftLine)
	p.text(msg, p.rc(tx, y+34, tw, 18), f.body, blendColor(clrText2, accent, 0.25), dtLeftLine)
	p.text(detail, p.rc(tx, y+52, tw, 16), f.small, clrMuted, dtLeftLine)

	bx := p.s(tx)
	by := p.s(y + 76)
	if !st.Configured {
		w.pillButton(p, hitBannerPrimary, "Open Settings", bx, by, true)
	} else {
		bw := w.pillButton(p, hitBannerPrimary, "Retry Now", bx, by, true)
		w.pillButton(p, hitBannerSecondary, "Settings", bx+bw+p.s(8), by, false)
	}
}

func (w *WidgetWindow) card(p *painter, x, y, wd, ht int32) {
	p.round(p.rc(x, y, wd, ht), p.s(10), clrCard, clrCardEdge, true)
}

func (w *WidgetWindow) renderStrip(p *painter, st plex.ServerStatus, y int32) int32 {
	f := &w.fonts
	gap := int32(8)
	cardW := (lyWidth - 2*lyPad - gap) / 2
	lx := int32(lyPad)
	rx := lx + cardW + gap

	// Remote access card.
	w.card(p, lx, y, cardW, lyStripH)
	p.text("REMOTE ACCESS", p.rc(lx+12, y+10, cardW-24, 14), f.label, clrMuted, dtLeftLine)
	var rc uint32
	var rtxt string
	switch st.RemoteState {
	case plex.RemoteAccessible:
		rc, rtxt = clrGreen, "Accessible"
	case plex.RemoteLocalOnly:
		rc, rtxt = clrAmber, "Local Only"
	case plex.RemoteOffline:
		rc, rtxt = clrRed, "Offline"
	default:
		rc, rtxt = clrMuted, "Unknown"
	}
	p.dot(p.s(lx+16), p.s(y+37), p.s(4), rc)
	p.text(rtxt, p.rc(lx+26, y+27, cardW-38, 20), f.bold, rc, dtLeftLine)
	detail := st.RemoteDetail
	if detail == "" {
		detail = "—"
	}
	p.text(detail, p.rc(lx+12, y+50, cardW-24, 16), f.small, clrText2, dtLeftLine)

	// Active streams card.
	w.card(p, rx, y, cardW, lyStripH)
	p.text("ACTIVE STREAMS", p.rc(rx+12, y+10, cardW-24, 14), f.label, clrMuted, dtLeftLine)
	n := st.ActiveStreams
	if n < len(st.Streams) {
		n = len(st.Streams)
	}
	cc := clrText
	if n > 0 {
		cc = clrGold
	}
	countTxt := fmt.Sprintf("%d", n)
	p.text(countTxt, p.rc(rx+12, y+23, cardW-24, 28), f.big, cc, dtLeftLine)
	if n > 0 {
		cwid := p.measure(countTxt, f.big)
		unit := "streams"
		if n == 1 {
			unit = "stream"
		}
		ux := p.s(rx+12) + cwid + p.s(6)
		p.text(unit, RECT{Left: ux, Top: p.s(y + 29), Right: p.s(rx + cardW - 12), Bottom: p.s(y + 47)}, f.small, clrText2, dtLeftLine)
	}
	p.text(streamSummary(st, n), p.rc(rx+12, y+50, cardW-24, 16), f.small, clrText2, dtLeftLine)
	return y + lyStripH
}

func streamSummary(st plex.ServerStatus, n int) string {
	if n == 0 {
		return "Idle — no playback"
	}
	direct := st.DirectPlayCount + st.DirectStreamCnt
	var parts []string
	if direct > 0 {
		parts = append(parts, fmt.Sprintf("%d Direct", direct))
	}
	if st.TranscodeCount > 0 {
		parts = append(parts, fmt.Sprintf("%d Transcode", st.TranscodeCount))
	}
	if len(parts) == 0 {
		return "Playback active"
	}
	return strings.Join(parts, " · ")
}

func thresholdColor(pct float64) uint32 {
	switch {
	case pct >= 85:
		return clrRed
	case pct >= 60:
		return clrAmber
	default:
		return clrGreen
	}
}

func bandwidthScale(mbps float64) float64 {
	for _, s := range []float64{10, 25, 50, 100, 250, 500, 1000, 2500, 10000} {
		if mbps <= s*0.9 {
			return s
		}
	}
	return mbps * 1.1
}

func fmtMbps(v float64) string {
	switch {
	case v >= 100:
		return fmt.Sprintf("%.0f", v)
	case v >= 0.05:
		return fmt.Sprintf("%.1f", v)
	default:
		return "0"
	}
}

// metricRow draws "LABEL ......... primary · subtle" with a progress bar beneath.
func (w *WidgetWindow) metricRow(p *painter, x, y, wd int32, label, primary, subtle string, frac float64, color uint32) {
	f := &w.fonts
	p.text(label, p.rc(x, y, 90, 16), f.semi, clrText2, dtLeftLine)
	right := p.s(x + wd)
	subW := p.measure(subtle, f.small)
	if subtle != "" {
		p.text(subtle, RECT{Left: right - subW - p.s(2), Top: p.s(y), Right: right, Bottom: p.s(y + 16)}, f.small, clrMuted, dtRightLine)
		right -= subW + p.s(10)
	}
	p.text(primary, RECT{Left: p.s(x + 90), Top: p.s(y), Right: right, Bottom: p.s(y + 16)}, f.semi, clrText, dtRightLine)
	p.bar(p.s(x), p.s(y+22), p.s(wd), maxI32(4, p.s(6)), frac, color)
}

func (w *WidgetWindow) renderUsage(p *painter, st plex.ServerStatus, y int32) int32 {
	f := &w.fonts
	x := int32(lyPad)
	wd := int32(lyWidth - 2*lyPad)
	ht := usageCardHeight(st)
	w.card(p, x, y, wd, ht)
	p.text("SERVER USAGE", p.rc(x+12, y+12, wd-24, 14), f.label, clrMuted, dtLeftLine)

	ix, iw := x+12, wd-24
	ry := y + lyCardHead
	if st.HasResourceStats {
		w.metricRow(p, ix, ry, iw, "CPU",
			fmt.Sprintf("Host %.0f%%", st.HostCPUPct), fmt.Sprintf("Plex %.0f%%", st.PlexCPUPct),
			st.HostCPUPct/100, thresholdColor(st.HostCPUPct))
		ry += lyMetricH
		w.metricRow(p, ix, ry, iw, "Memory",
			fmt.Sprintf("Host %.0f%%", st.HostMemPct), fmt.Sprintf("Plex %.0f%%", st.PlexMemPct),
			st.HostMemPct/100, thresholdColor(st.HostMemPct))
		ry += lyMetricH
	} else {
		p.text("CPU · Memory", p.rc(ix, ry, 110, 16), f.semi, clrText2, dtLeftLine)
		p.text("Resource metrics unavailable", RECT{Left: p.s(ix + 110), Top: p.s(ry), Right: p.s(ix + iw), Bottom: p.s(ry + 16)}, f.small, clrMuted, dtRightLine|DT_END_ELLIPSIS)
		ry += lyNoteH
	}
	total := st.TotalBandwidthMbps()
	sub := fmt.Sprintf("WAN %s · LAN %s", fmtMbps(st.BandwidthWANMbps), fmtMbps(st.BandwidthLANMbps))
	w.metricRow(p, ix, ry, iw, "Bandwidth", fmtMbps(total)+" Mbps", sub, total/bandwidthScale(total), clrSky)
	return y + ht
}

func decisionColor(d string) uint32 {
	switch d {
	case "Transcode":
		return clrAmber
	case "Direct Stream":
		return clrSky
	default:
		return clrGreen
	}
}

func streamDetail(s plex.StreamInfo) string {
	var parts []string
	switch s.State {
	case "paused":
		parts = append(parts, "Paused")
	case "buffering":
		parts = append(parts, "Buffering")
	}
	for _, v := range []string{s.User, s.Player, s.Resolution} {
		if strings.TrimSpace(v) != "" {
			parts = append(parts, v)
		}
	}
	if s.BandwidthMbps > 0 {
		parts = append(parts, fmtMbps(s.BandwidthMbps)+" Mbps")
	}
	if s.Location != "" {
		parts = append(parts, strings.ToUpper(s.Location))
	}
	return strings.Join(parts, " · ")
}

func (w *WidgetWindow) renderStreams(p *painter, st plex.ServerStatus, y int32) {
	f := &w.fonts
	x := int32(lyPad)
	wd := int32(lyWidth - 2*lyPad)
	ht := streamsCardHeight(st)
	w.card(p, x, y, wd, ht)
	p.text("NOW PLAYING", p.rc(x+12, y+12, wd-24, 14), f.label, clrMuted, dtLeftLine)

	ry := y + lyCardHead - 4
	shown := len(st.Streams)
	if shown > lyMaxStreams {
		shown = lyMaxStreams
	}
	for i := 0; i < shown; i++ {
		s := st.Streams[i]
		if i > 0 {
			p.hline(p.s(x+12), p.s(x+wd-12), p.s(ry), clrDivider)
		}
		// Decision pill (right aligned).
		dec := s.Decision
		if dec == "" {
			dec = "Direct Play"
		}
		dc := decisionColor(dec)
		pw := p.measure(dec, f.pill) + p.s(14)
		pr := RECT{Left: p.s(x+wd-12) - pw, Top: p.s(ry + 7), Right: p.s(x + wd - 12), Bottom: p.s(ry + 23)}
		p.round(pr, p.s(8), blendColor(clrCard, dc, 0.18), blendColor(clrCard, dc, 0.40), true)
		p.text(dec, pr, f.pill, dc, dtCenter)

		title := s.Title
		if title == "" {
			title = "Unknown title"
		}
		p.text(title, RECT{Left: p.s(x + 12), Top: p.s(ry + 5), Right: pr.Left - p.s(8), Bottom: p.s(ry + 24)}, f.semi, clrText, dtLeftLine)
		p.text(streamDetail(s), p.rc(x+12, ry+23, wd-24, 15), f.small, clrText2, dtLeftLine)
		ry += lyStreamRowH
	}
	if extra := len(st.Streams) - shown; extra > 0 {
		p.hline(p.s(x+12), p.s(x+wd-12), p.s(ry), clrDivider)
		label := fmt.Sprintf("+%d more active streams", extra)
		if extra == 1 {
			label = "+1 more active stream"
		}
		p.text(label, p.rc(x+12, ry+2, wd-24, lyMoreH-2), f.small, clrGold, dtLeftLine)
	}
}

func maxI32(a, b int32) int32 {
	if a > b {
		return a
	}
	return b
}
