//go:build windows

package main

import (
	"math"
	"net/url"
	"runtime"
	"strings"
	"syscall"
	"unsafe"
)

// Application-defined window messages shared across tray, widget, and settings windows.
const (
	wmTrayCallback  = 0x8001
	wmStatusUpdated = 0x8002
	wmShowWidget    = 0x8003
	wmTestResult    = 0x8004
)

// Win32 constants (untyped so callers can combine them cleanly across uint32/int32/uintptr).
const (
	// Window styles
	WS_OVERLAPPED       = 0x00000000
	WS_POPUP            = 0x80000000
	WS_CHILD            = 0x40000000
	WS_MINIMIZE         = 0x20000000
	WS_VISIBLE          = 0x10000000
	WS_DISABLED         = 0x08000000
	WS_CLIPSIBLINGS     = 0x04000000
	WS_CLIPCHILDREN     = 0x02000000
	WS_MAXIMIZE         = 0x01000000
	WS_CAPTION          = 0x00C00000
	WS_BORDER           = 0x00800000
	WS_DLGFRAME         = 0x00400000
	WS_VSCROLL          = 0x00200000
	WS_HSCROLL          = 0x00100000
	WS_SYSMENU          = 0x00080000
	WS_THICKFRAME       = 0x00040000
	WS_GROUP            = 0x00020000
	WS_TABSTOP          = 0x00010000
	WS_MINIMIZEBOX      = 0x00020000
	WS_MAXIMIZEBOX      = 0x00010000
	WS_OVERLAPPEDWINDOW = WS_OVERLAPPED | WS_CAPTION | WS_SYSMENU | WS_THICKFRAME | WS_MINIMIZEBOX | WS_MAXIMIZEBOX

	// Extended window styles
	WS_EX_DLGMODALFRAME = 0x00000001
	WS_EX_TOPMOST       = 0x00000008
	WS_EX_TOOLWINDOW    = 0x00000080
	WS_EX_WINDOWEDGE    = 0x00000100
	WS_EX_CLIENTEDGE    = 0x00000200
	WS_EX_CONTROLPARENT = 0x00010000
	WS_EX_APPWINDOW     = 0x00040000
	WS_EX_LAYERED       = 0x00080000
	WS_EX_NOACTIVATE    = 0x08000000

	// Window messages
	WM_NULL          = 0x0000
	WM_CREATE        = 0x0001
	WM_DESTROY       = 0x0002
	WM_MOVE          = 0x0003
	WM_SIZE          = 0x0005
	WM_ACTIVATE      = 0x0006
	WM_SETFOCUS      = 0x0007
	WM_KILLFOCUS     = 0x0008
	WM_PAINT         = 0x000F
	WM_CLOSE         = 0x0010
	WM_QUIT          = 0x0012
	WM_ERASEBKGND    = 0x0014
	WM_SHOWWINDOW    = 0x0018
	WM_SETCURSOR     = 0x0020
	WM_MOUSEACTIVATE = 0x0021
	WM_GETMINMAXINFO = 0x0024
	WM_SETFONT       = 0x0030
	WM_GETFONT       = 0x0031
	WM_CONTEXTMENU   = 0x007B
	WM_KEYDOWN       = 0x0100
	WM_KEYUP         = 0x0101
	WM_CHAR          = 0x0102
	WM_COMMAND       = 0x0111
	WM_SYSCOMMAND    = 0x0112
	WM_TIMER         = 0x0113
	WM_CTLCOLOREDIT  = 0x0133
	WM_CTLCOLORBTN   = 0x0135
	WM_CTLCOLORDLG   = 0x0136
	WM_CTLCOLORSTATIC = 0x0138
	WM_MOUSEMOVE     = 0x0200
	WM_LBUTTONDOWN   = 0x0201
	WM_LBUTTONUP     = 0x0202
	WM_LBUTTONDBLCLK = 0x0203
	WM_RBUTTONDOWN   = 0x0204
	WM_RBUTTONUP     = 0x0205
	WM_RBUTTONDBLCLK = 0x0206
	WM_MOUSELEAVE    = 0x02A3
	WM_DPICHANGED    = 0x02E0
	WM_USER          = 0x0400
	WM_APP           = 0x8000

	// ShowWindow commands
	SW_HIDE            = 0
	SW_SHOWNORMAL      = 1
	SW_SHOWMINIMIZED   = 2
	SW_SHOWMAXIMIZED   = 3
	SW_SHOWNOACTIVATE  = 4
	SW_SHOW            = 5
	SW_MINIMIZE        = 6
	SW_SHOWMINNOACTIVE = 7
	SW_SHOWNA          = 8
	SW_RESTORE         = 9

	// SetWindowPos flags & insert-after handles
	SWP_NOSIZE       = 0x0001
	SWP_NOMOVE       = 0x0002
	SWP_NOZORDER     = 0x0004
	SWP_NOREDRAW     = 0x0008
	SWP_NOACTIVATE   = 0x0010
	SWP_FRAMECHANGED = 0x0020
	SWP_SHOWWINDOW   = 0x0040
	SWP_HIDEWINDOW   = 0x0080

	HWND_TOP       = 0
	HWND_BOTTOM    = 1
	HWND_TOPMOST   = ^uintptr(0) // -1
	HWND_NOTOPMOST = ^uintptr(1) // -2

	// DrawText flags
	DT_TOP           = 0x00000000
	DT_LEFT          = 0x00000000
	DT_CENTER        = 0x00000001
	DT_RIGHT         = 0x00000002
	DT_VCENTER       = 0x00000004
	DT_BOTTOM        = 0x00000008
	DT_WORDBREAK     = 0x00000010
	DT_SINGLELINE    = 0x00000020
	DT_NOCLIP        = 0x00000100
	DT_CALCRECT      = 0x00000400
	DT_NOPREFIX      = 0x00000800
	DT_END_ELLIPSIS  = 0x00008000
	DT_WORD_ELLIPSIS = 0x00040000

	// Button styles, states, messages, notifications
	BS_PUSHBUTTON    = 0x00000000
	BS_DEFPUSHBUTTON = 0x00000001
	BS_CHECKBOX      = 0x00000002
	BS_AUTOCHECKBOX  = 0x00000003
	BS_GROUPBOX      = 0x00000007
	BST_UNCHECKED    = 0x0000
	BST_CHECKED      = 0x0001
	BM_GETCHECK      = 0x00F0
	BM_SETCHECK      = 0x00F1
	BN_CLICKED       = 0

	// Edit styles, messages, notifications
	ES_LEFT         = 0x0000
	ES_CENTER       = 0x0001
	ES_RIGHT        = 0x0002
	ES_MULTILINE    = 0x0004
	ES_PASSWORD     = 0x0020
	ES_AUTOVSCROLL  = 0x0040
	ES_AUTOHSCROLL  = 0x0080
	ES_READONLY     = 0x0800
	ES_NUMBER       = 0x2000
	EM_SETSEL       = 0x00B1
	EM_SETLIMITTEXT = 0x00C5
	EM_SETCUEBANNER = 0x1501
	EN_SETFOCUS     = 0x0100
	EN_KILLFOCUS    = 0x0200
	EN_CHANGE       = 0x0300

	// Static styles
	SS_LEFT        = 0x00000000
	SS_CENTER      = 0x00000001
	SS_RIGHT       = 0x00000002
	SS_NOPREFIX    = 0x00000080
	SS_NOTIFY      = 0x00000100
	SS_CENTERIMAGE = 0x00000200
	SS_ENDELLIPSIS = 0x00004000

	// WM_ACTIVATE states
	WA_INACTIVE    = 0
	WA_ACTIVE      = 1
	WA_CLICKACTIVE = 2

	// Standard cursors
	IDC_ARROW = 32512
	IDC_IBEAM = 32513
	IDC_WAIT  = 32514
	IDC_HAND  = 32649

	// GDI drawing modes, pens, stock objects, ROPs
	TRANSPARENT      = 1
	OPAQUE           = 2
	PS_SOLID         = 0
	PS_DASH          = 1
	PS_DOT           = 2
	PS_NULL          = 5
	WHITE_BRUSH      = 0
	BLACK_BRUSH      = 4
	NULL_BRUSH       = 5
	NULL_PEN         = 8
	DEFAULT_GUI_FONT = 17
	SRCCOPY          = 0x00CC0020

	// TrackMouseEvent flags
	TME_HOVER  = 0x00000001
	TME_LEAVE  = 0x00000002
	TME_CANCEL = 0x80000000

	// Font weights & qualities
	FW_THIN             = 100
	FW_LIGHT            = 300
	FW_NORMAL           = 400
	FW_MEDIUM           = 500
	FW_SEMIBOLD         = 600
	FW_BOLD             = 700
	FW_EXTRABOLD        = 800
	DEFAULT_CHARSET     = 1
	OUT_DEFAULT_PRECIS  = 0
	CLIP_DEFAULT_PRECIS = 0
	DEFAULT_QUALITY     = 0
	ANTIALIASED_QUALITY = 4
	CLEARTYPE_QUALITY   = 5
	DEFAULT_PITCH       = 0
	FF_DONTCARE         = 0

	// MonitorFromPoint flags
	MONITOR_DEFAULTTONULL    = 0
	MONITOR_DEFAULTTOPRIMARY = 1
	MONITOR_DEFAULTTONEAREST = 2

	// Window long indices
	GWL_STYLE     = -16
	GWL_EXSTYLE   = -20
	GWLP_USERDATA = -21

	// Virtual keys
	VK_BACK   = 0x08
	VK_TAB    = 0x09
	VK_RETURN = 0x0D
	VK_ESCAPE = 0x1B
	VK_SPACE  = 0x20
	VK_F5     = 0x74

	// Class styles
	CS_VREDRAW    = 0x0001
	CS_HREDRAW    = 0x0002
	CS_DBLCLKS    = 0x0008
	CS_DROPSHADOW = 0x00020000

	// MessageBox & dialog IDs
	MB_OK              = 0x00000000
	MB_OKCANCEL        = 0x00000001
	MB_YESNO           = 0x00000004
	MB_ICONERROR       = 0x00000010
	MB_ICONWARNING     = 0x00000030
	MB_ICONINFORMATION = 0x00000040
	IDOK               = 1
	IDCANCEL           = 2

	// System metrics, hit tests, colors, misc
	SM_CXSCREEN    = 0
	SM_CYSCREEN    = 1
	SM_CXSMICON    = 49
	SM_CYSMICON    = 50
	HTCLIENT       = 1
	HTCAPTION      = 2
	MA_ACTIVATE    = 1
	MA_NOACTIVATE  = 3
	COLOR_WINDOW   = 5
	COLOR_BTNFACE  = 15
	COLOR_3DFACE   = 15
	CW_USEDEFAULT  = -0x80000000
	LOGPIXELSX     = 88
	SPI_GETWORKAREA = 0x0030

	// Tray / Shell_NotifyIconW constants
	NIM_ADD     = 0x00000000
	NIM_MODIFY  = 0x00000001
	NIM_DELETE  = 0x00000002
	NIF_MESSAGE = 0x00000001
	NIF_ICON    = 0x00000002
	NIF_TIP     = 0x00000004

	// Popup menu constants
	MF_STRING       = 0x00000000
	MF_ENABLED      = 0x00000000
	MF_GRAYED       = 0x00000001
	MF_UNCHECKED    = 0x00000000
	MF_CHECKED      = 0x00000008
	MF_SEPARATOR    = 0x00000800
	TPM_LEFTALIGN   = 0x0000
	TPM_RIGHTBUTTON = 0x0002
	TPM_BOTTOMALIGN = 0x0020
	TPM_RETURNCMD   = 0x0100

	// DIB & Win32 error constants
	BI_RGB               = 0
	DIB_RGB_COLORS       = 0
	ERROR_ALREADY_EXISTS = 183

	// DWM attributes
	dwmwaUseImmersiveDarkModeBefore20H1 = 19
	dwmwaUseImmersiveDarkMode           = 20
	dwmwaWindowCornerPreference         = 33
	dwmwaBorderColor                    = 34
	dwmwcpRound                         = 2
)

// Win32 structs with exact 64-bit Windows ABI layout.

type POINT struct {
	X int32
	Y int32
}

type RECT struct {
	Left   int32
	Top    int32
	Right  int32
	Bottom int32
}

type SIZE struct {
	CX int32
	CY int32
}

// MSG is 48 bytes on windows/amd64.
type MSG struct {
	HWnd    uintptr
	Message uint32
	WParam  uintptr
	LParam  uintptr
	Time    uint32
	Pt      POINT
}

// WNDCLASSEXW is 80 bytes on windows/amd64.
type WNDCLASSEXW struct {
	CbSize        uint32
	Style         uint32
	LpfnWndProc   uintptr
	CbClsExtra    int32
	CbWndExtra    int32
	HInstance     uintptr
	HIcon         uintptr
	HCursor       uintptr
	HbrBackground uintptr
	LpszMenuName  *uint16
	LpszClassName *uint16
	HIconSm       uintptr
}

// PAINTSTRUCT is 72 bytes on windows/amd64.
type PAINTSTRUCT struct {
	Hdc         uintptr
	FErase      int32
	RcPaint     RECT
	FRestore    int32
	FIncUpdate  int32
	RgbReserved [32]byte
}

// LOGFONTW is 92 bytes on windows/amd64.
type LOGFONTW struct {
	LfHeight         int32
	LfWidth          int32
	LfEscapement     int32
	LfOrientation    int32
	LfWeight         int32
	LfItalic         byte
	LfUnderline      byte
	LfStrikeOut      byte
	LfCharSet        byte
	LfOutPrecision   byte
	LfClipPrecision  byte
	LfQuality        byte
	LfPitchAndFamily byte
	LfFaceName       [32]uint16
}

// MONITORINFO is 40 bytes on windows/amd64.
type MONITORINFO struct {
	CbSize    uint32
	RcMonitor RECT
	RcWork    RECT
	DwFlags   uint32
}

// TRACKMOUSEEVENT is 24 bytes on windows/amd64.
type TRACKMOUSEEVENT struct {
	CbSize      uint32
	DwFlags     uint32
	HwndTrack   uintptr
	DwHoverTime uint32
}

// GUID is 16 bytes.
type GUID struct {
	Data1 uint32
	Data2 uint16
	Data3 uint16
	Data4 [8]byte
}

// NOTIFYICONDATAW is 976 bytes on windows/amd64 (Vista+ full struct).
type NOTIFYICONDATAW struct {
	CbSize           uint32
	HWnd             uintptr
	UID              uint32
	UFlags           uint32
	UCallbackMessage uint32
	HIcon            uintptr
	SzTip            [128]uint16
	DwState          uint32
	DwStateMask      uint32
	SzInfo           [256]uint16
	UVersion         uint32
	SzInfoTitle      [64]uint16
	DwInfoFlags      uint32
	GuidItem         GUID
	HBalloonIcon     uintptr
}

// ICONINFO is 32 bytes on windows/amd64.
type ICONINFO struct {
	FIcon    int32
	XHotspot uint32
	YHotspot uint32
	HbmMask  uintptr
	HbmColor uintptr
}

// BITMAPINFOHEADER is 40 bytes.
type BITMAPINFOHEADER struct {
	BiSize          uint32
	BiWidth         int32
	BiHeight        int32
	BiPlanes        uint16
	BiBitCount      uint16
	BiCompression   uint32
	BiSizeImage     uint32
	BiXPelsPerMeter int32
	BiYPelsPerMeter int32
	BiClrUsed       uint32
	BiClrImportant  uint32
}

type bitmapInfo struct {
	BmiHeader BITMAPINFOHEADER
	BmiColors [1]uint32
}

// Compile-time 64-bit Windows ABI struct size assertions.
var (
	_ [8 - unsafe.Sizeof(POINT{})]byte
	_ [unsafe.Sizeof(POINT{}) - 8]byte
	_ [16 - unsafe.Sizeof(RECT{})]byte
	_ [unsafe.Sizeof(RECT{}) - 16]byte
	_ [8 - unsafe.Sizeof(SIZE{})]byte
	_ [unsafe.Sizeof(SIZE{}) - 8]byte
	_ [48 - unsafe.Sizeof(MSG{})]byte
	_ [unsafe.Sizeof(MSG{}) - 48]byte
	_ [80 - unsafe.Sizeof(WNDCLASSEXW{})]byte
	_ [unsafe.Sizeof(WNDCLASSEXW{}) - 80]byte
	_ [72 - unsafe.Sizeof(PAINTSTRUCT{})]byte
	_ [unsafe.Sizeof(PAINTSTRUCT{}) - 72]byte
	_ [92 - unsafe.Sizeof(LOGFONTW{})]byte
	_ [unsafe.Sizeof(LOGFONTW{}) - 92]byte
	_ [40 - unsafe.Sizeof(MONITORINFO{})]byte
	_ [unsafe.Sizeof(MONITORINFO{}) - 40]byte
	_ [24 - unsafe.Sizeof(TRACKMOUSEEVENT{})]byte
	_ [unsafe.Sizeof(TRACKMOUSEEVENT{}) - 24]byte
	_ [16 - unsafe.Sizeof(GUID{})]byte
	_ [unsafe.Sizeof(GUID{}) - 16]byte
	_ [976 - unsafe.Sizeof(NOTIFYICONDATAW{})]byte
	_ [unsafe.Sizeof(NOTIFYICONDATAW{}) - 976]byte
	_ [32 - unsafe.Sizeof(ICONINFO{})]byte
	_ [unsafe.Sizeof(ICONINFO{}) - 32]byte
	_ [40 - unsafe.Sizeof(BITMAPINFOHEADER{})]byte
	_ [unsafe.Sizeof(BITMAPINFOHEADER{}) - 40]byte
)

// Lazy-loaded Windows system DLLs and procedures.
var (
	modKernel32 = syscall.NewLazyDLL("kernel32.dll")
	modUser32   = syscall.NewLazyDLL("user32.dll")
	modGdi32    = syscall.NewLazyDLL("gdi32.dll")
	modShell32  = syscall.NewLazyDLL("shell32.dll")
	modDwmapi   = syscall.NewLazyDLL("dwmapi.dll")
	modShcore   = syscall.NewLazyDLL("shcore.dll")

	// kernel32
	procGetModuleHandleW = modKernel32.NewProc("GetModuleHandleW")
	procCreateMutexW     = modKernel32.NewProc("CreateMutexW")
	procCloseHandle      = modKernel32.NewProc("CloseHandle")

	// user32
	procRegisterClassExW             = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW              = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW               = modUser32.NewProc("DefWindowProcW")
	procShowWindow                   = modUser32.NewProc("ShowWindow")
	procUpdateWindow                 = modUser32.NewProc("UpdateWindow")
	procSetForegroundWindow          = modUser32.NewProc("SetForegroundWindow")
	procGetForegroundWindow          = modUser32.NewProc("GetForegroundWindow")
	procSetFocus                     = modUser32.NewProc("SetFocus")
	procSetWindowPos                 = modUser32.NewProc("SetWindowPos")
	procMoveWindow                   = modUser32.NewProc("MoveWindow")
	procInvalidateRect               = modUser32.NewProc("InvalidateRect")
	procDestroyWindow                = modUser32.NewProc("DestroyWindow")
	procPostMessageW                 = modUser32.NewProc("PostMessageW")
	procSendMessageW                 = modUser32.NewProc("SendMessageW")
	procPostQuitMessage              = modUser32.NewProc("PostQuitMessage")
	procGetMessageW                  = modUser32.NewProc("GetMessageW")
	procTranslateMessage             = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW             = modUser32.NewProc("DispatchMessageW")
	procIsDialogMessageW             = modUser32.NewProc("IsDialogMessageW")
	procSetTimer                     = modUser32.NewProc("SetTimer")
	procKillTimer                    = modUser32.NewProc("KillTimer")
	procGetCursorPos                 = modUser32.NewProc("GetCursorPos")
	procGetClientRect                = modUser32.NewProc("GetClientRect")
	procGetWindowRect                = modUser32.NewProc("GetWindowRect")
	procIsWindowVisible              = modUser32.NewProc("IsWindowVisible")
	procTrackMouseEvent              = modUser32.NewProc("TrackMouseEvent")
	procSetCursor                    = modUser32.NewProc("SetCursor")
	procLoadCursorW                  = modUser32.NewProc("LoadCursorW")
	procSetWindowTextW               = modUser32.NewProc("SetWindowTextW")
	procGetWindowTextW               = modUser32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW         = modUser32.NewProc("GetWindowTextLengthW")
	procBeginPaint                   = modUser32.NewProc("BeginPaint")
	procEndPaint                     = modUser32.NewProc("EndPaint")
	procFillRect                     = modUser32.NewProc("FillRect")
	procDrawTextW                    = modUser32.NewProc("DrawTextW")
	procEnableWindow                 = modUser32.NewProc("EnableWindow")
	procDestroyIcon                  = modUser32.NewProc("DestroyIcon")
	procCreateIconIndirect           = modUser32.NewProc("CreateIconIndirect")
	procMonitorFromPoint             = modUser32.NewProc("MonitorFromPoint")
	procGetMonitorInfoW              = modUser32.NewProc("GetMonitorInfoW")
	procSystemParametersInfoW        = modUser32.NewProc("SystemParametersInfoW")
	procGetDpiForWindow              = modUser32.NewProc("GetDpiForWindow")
	procSetProcessDpiAwarenessCtx    = modUser32.NewProc("SetProcessDpiAwarenessContext")
	procSetProcessDPIAware           = modUser32.NewProc("SetProcessDPIAware")
	procGetDC                        = modUser32.NewProc("GetDC")
	procReleaseDC                    = modUser32.NewProc("ReleaseDC")
	procRegisterWindowMessageW       = modUser32.NewProc("RegisterWindowMessageW")
	procFindWindowW                  = modUser32.NewProc("FindWindowW")
	procCreatePopupMenu              = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW                  = modUser32.NewProc("AppendMenuW")
	procTrackPopupMenu               = modUser32.NewProc("TrackPopupMenu")
	procDestroyMenu                  = modUser32.NewProc("DestroyMenu")
	procSetWindowLongPtrW            = modUser32.NewProc("SetWindowLongPtrW")
	procGetWindowLongPtrW            = modUser32.NewProc("GetWindowLongPtrW")
	procGetSystemMetrics             = modUser32.NewProc("GetSystemMetrics")
	procMessageBoxW                  = modUser32.NewProc("MessageBoxW")

	// gdi32
	procCreateCompatibleDC     = modGdi32.NewProc("CreateCompatibleDC")
	procCreateCompatibleBitmap = modGdi32.NewProc("CreateCompatibleBitmap")
	procCreateDIBSection       = modGdi32.NewProc("CreateDIBSection")
	procCreateBitmap           = modGdi32.NewProc("CreateBitmap")
	procSelectObject           = modGdi32.NewProc("SelectObject")
	procDeleteObject           = modGdi32.NewProc("DeleteObject")
	procDeleteDC               = modGdi32.NewProc("DeleteDC")
	procBitBlt                 = modGdi32.NewProc("BitBlt")
	procCreateSolidBrush       = modGdi32.NewProc("CreateSolidBrush")
	procCreatePen              = modGdi32.NewProc("CreatePen")
	procRoundRect              = modGdi32.NewProc("RoundRect")
	procEllipse                = modGdi32.NewProc("Ellipse")
	procMoveToEx               = modGdi32.NewProc("MoveToEx")
	procLineTo                 = modGdi32.NewProc("LineTo")
	procSetBkMode              = modGdi32.NewProc("SetBkMode")
	procSetBkColor             = modGdi32.NewProc("SetBkColor")
	procSetTextColor           = modGdi32.NewProc("SetTextColor")
	procGetStockObject         = modGdi32.NewProc("GetStockObject")
	procCreateFontIndirectW    = modGdi32.NewProc("CreateFontIndirectW")
	procGetDeviceCaps          = modGdi32.NewProc("GetDeviceCaps")
	procGetTextExtentPoint32W  = modGdi32.NewProc("GetTextExtentPoint32W")

	// shell32
	procShellNotifyIconW = modShell32.NewProc("Shell_NotifyIconW")
	procShellExecuteW    = modShell32.NewProc("ShellExecuteW")

	// dwmapi
	procDwmSetWindowAttribute = modDwmapi.NewProc("DwmSetWindowAttribute")

	// shcore
	procSetProcessDpiAwareness = modShcore.NewProc("SetProcessDpiAwareness")
)

// Core utility helpers

func winRGB(r, g, b byte) uint32 {
	return uint32(r) | (uint32(g) << 8) | (uint32(b) << 16)
}

func utf16Ptr(s string) *uint16 {
	p, err := syscall.UTF16PtrFromString(s)
	if err != nil {
		// Strip embedded NUL bytes if any and retry.
		clean := strings.ReplaceAll(s, "\x00", "")
		p, _ = syscall.UTF16PtrFromString(clean)
	}
	return p
}

func loWord(v uintptr) uint16 {
	return uint16(v & 0xFFFF)
}

func hiWord(v uintptr) uint16 {
	return uint16((v >> 16) & 0xFFFF)
}

func getXLParam(lp uintptr) int32 {
	return int32(int16(lp & 0xFFFF))
}

func getYLParam(lp uintptr) int32 {
	return int32(int16((lp >> 16) & 0xFFFF))
}

func scaleDPI(val int32, dpi uint32) int32 {
	if dpi == 0 {
		dpi = 96
	}
	if val >= 0 {
		return int32((int64(val)*int64(dpi) + 48) / 96)
	}
	return -int32((int64(-val)*int64(dpi) + 48) / 96)
}

func getWindowDPI(hwnd uintptr) uint32 {
	if hwnd != 0 && procGetDpiForWindow.Find() == nil {
		dpi, _, _ := procGetDpiForWindow.Call(hwnd)
		if dpi > 0 {
			return uint32(dpi)
		}
	}
	hdc, _, _ := procGetDC.Call(0)
	if hdc != 0 {
		dpi, _, _ := procGetDeviceCaps.Call(hdc, LOGPIXELSX)
		procReleaseDC.Call(0, hdc)
		if dpi > 0 {
			return uint32(dpi)
		}
	}
	return 96
}

func setProcessDPIAwareness() {
	// Per-Monitor V2 (-4) on Windows 10 1703+ / Windows 11.
	if procSetProcessDpiAwarenessCtx.Find() == nil {
		dpiContextPerMonitorAwareV2 := ^uintptr(3)
		r, _, _ := procSetProcessDpiAwarenessCtx.Call(dpiContextPerMonitorAwareV2)
		if r != 0 {
			return
		}
	}
	// Fallback: Shcore SetProcessDpiAwareness(PROCESS_PER_MONITOR_DPI_AWARE = 2).
	if procSetProcessDpiAwareness.Find() == nil {
		r, _, _ := procSetProcessDpiAwareness.Call(2)
		if r == 0 {
			return
		}
	}
	// Legacy fallback.
	if procSetProcessDPIAware.Find() == nil {
		procSetProcessDPIAware.Call()
	}
}

func applyDarkWindowChrome(hwnd uintptr, rounded bool) {
	if hwnd == 0 || procDwmSetWindowAttribute.Find() != nil {
		return
	}
	dark := uint32(1)
	hr, _, _ := procDwmSetWindowAttribute.Call(
		hwnd,
		dwmwaUseImmersiveDarkMode,
		uintptr(unsafe.Pointer(&dark)),
		unsafe.Sizeof(dark),
	)
	if hr != 0 {
		// Older Windows 10 fallback attribute.
		procDwmSetWindowAttribute.Call(
			hwnd,
			dwmwaUseImmersiveDarkModeBefore20H1,
			uintptr(unsafe.Pointer(&dark)),
			unsafe.Sizeof(dark),
		)
	}
	if rounded {
		corner := uint32(dwmwcpRound)
		procDwmSetWindowAttribute.Call(
			hwnd,
			dwmwaWindowCornerPreference,
			uintptr(unsafe.Pointer(&corner)),
			unsafe.Sizeof(corner),
		)
		border := winRGB(0x2B, 0x31, 0x40)
		procDwmSetWindowAttribute.Call(
			hwnd,
			dwmwaBorderColor,
			uintptr(unsafe.Pointer(&border)),
			unsafe.Sizeof(border),
		)
	}
}

// createFont creates a ClearType font with positive pixel character height (already DPI-scaled).
func createFont(height int32, weight int32, face string) uintptr {
	if face == "" {
		face = "Segoe UI"
	}
	var lf LOGFONTW
	if height > 0 {
		lf.LfHeight = -height
	} else {
		lf.LfHeight = height
	}
	lf.LfWeight = weight
	lf.LfCharSet = DEFAULT_CHARSET
	lf.LfOutPrecision = OUT_DEFAULT_PRECIS
	lf.LfClipPrecision = CLIP_DEFAULT_PRECIS
	lf.LfQuality = CLEARTYPE_QUALITY
	lf.LfPitchAndFamily = DEFAULT_PITCH | FF_DONTCARE
	u16, _ := syscall.UTF16FromString(face)
	copy(lf.LfFaceName[:len(lf.LfFaceName)-1], u16)
	h, _, _ := procCreateFontIndirectW.Call(uintptr(unsafe.Pointer(&lf)))
	return h
}

func openBrowserURL(raw string) {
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
	safe := u.String()
	verbPtr := utf16Ptr("open")
	urlPtr := utf16Ptr(safe)
	procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(urlPtr)),
		0,
		0,
		SW_SHOWNORMAL,
	)
	runtime.KeepAlive(verbPtr)
	runtime.KeepAlive(urlPtr)
}

func getWorkAreaForPoint(pt POINT) RECT {
	// On windows/amd64, POINT (8 bytes) is passed by value in a single 64-bit register.
	packed := uintptr(uint32(pt.X)) | (uintptr(uint32(pt.Y)) << 32)
	hMon, _, _ := procMonitorFromPoint.Call(packed, MONITOR_DEFAULTTONEAREST)
	if hMon != 0 {
		var mi MONITORINFO
		mi.CbSize = uint32(unsafe.Sizeof(mi))
		r, _, _ := procGetMonitorInfoW.Call(hMon, uintptr(unsafe.Pointer(&mi)))
		if r != 0 {
			return mi.RcWork
		}
	}
	var rc RECT
	procSystemParametersInfoW.Call(SPI_GETWORKAREA, 0, uintptr(unsafe.Pointer(&rc)), 0)
	if rc.Right > rc.Left && rc.Bottom > rc.Top {
		return rc
	}
	return RECT{
		Left:   0,
		Top:    0,
		Right:  getSystemMetrics(SM_CXSCREEN),
		Bottom: getSystemMetrics(SM_CYSCREEN),
	}
}

// createTrayIcon synthesizes a crisp 32x32 32-bit BGRA tray icon with 4x4 supersampling:
// a dark rounded tile, Plex gold chevron `>`, and a bottom-right status dot.
func createTrayIcon(state RemoteState, streams int) uintptr {
	const size = 32

	var bi bitmapInfo
	bi.BmiHeader.BiSize = uint32(unsafe.Sizeof(bi.BmiHeader))
	bi.BmiHeader.BiWidth = size
	bi.BmiHeader.BiHeight = -size // top-down DIB
	bi.BmiHeader.BiPlanes = 1
	bi.BmiHeader.BiBitCount = 32
	bi.BmiHeader.BiCompression = BI_RGB

	var bits unsafe.Pointer
	hbmColor, _, _ := procCreateDIBSection.Call(
		0,
		uintptr(unsafe.Pointer(&bi)),
		DIB_RGB_COLORS,
		uintptr(unsafe.Pointer(&bits)),
		0,
		0,
	)
	if hbmColor == 0 || bits == nil {
		return 0
	}
	defer deleteObject(hbmColor)

	pixels := unsafe.Slice((*byte)(bits), size*size*4)

	// Status dot color by remote accessibility state.
	var dotR, dotG, dotB float64
	switch state {
	case RemoteAccessible:
		dotR, dotG, dotB = 0x22, 0xC5, 0x5E // green
	case RemoteLocalOnly:
		dotR, dotG, dotB = 0xF5, 0x9E, 0x0B // amber
	default:
		dotR, dotG, dotB = 0xEF, 0x44, 0x44 // red
	}
	showStreamPip := streams > 0 && (state == RemoteAccessible || state == RemoteLocalOnly)

	// 4x4 supersampled rasterization for smooth edges at 16x16 / 24x24 / 32x32 tray DPIs.
	const ss = 4
	const invSamples = 1.0 / float64(ss*ss)

	for py := 0; py < size; py++ {
		for px := 0; px < size; px++ {
			var accR, accG, accB, accA float64

			for sy := 0; sy < ss; sy++ {
				y := float64(py) + (float64(sy)+0.5)/float64(ss)
				for sx := 0; sx < ss; sx++ {
					x := float64(px) + (float64(sx)+0.5)/float64(ss)

					// Base pixel transparent.
					r, g, b, a := 0.0, 0.0, 0.0, 0.0

					// 1. Dark rounded square background: [1.5, 30.5] x [1.5, 30.5], radius 6.5
					dTile := sdRoundedBox(x-16.0, y-16.0, 14.5, 14.5, 6.5)
					if dTile <= 0 {
						if dTile > -1.3 {
							// Subtle dark border #313849
							r, g, b, a = 0x31, 0x38, 0x49, 1.0
						} else {
							// Dark Plex slate #171B22
							r, g, b, a = 0x17, 0x1B, 0x22, 1.0
						}
					}

					// 2. Plex gold chevron `>` (#E5A00D)
					if pointInPlexChevron(x, y) {
						r, g, b, a = 0xE5, 0xA0, 0x0D, 1.0
					}

					// 3. Optional active-stream indicator pip at top-right (25.5, 6.5)
					if showStreamPip {
						dx := x - 25.5
						dy := y - 6.5
						dist := math.Hypot(dx, dy)
						if dist <= 4.0 {
							if dist <= 2.7 {
								r, g, b, a = 0x38, 0xBD, 0xF8, 1.0 // sky blue active pip
							} else {
								r, g, b, a = 0x14, 0x17, 0x1D, 1.0 // dark halo
							}
						}
					}

					// 4. Bottom-right status dot at (24.5, 24.5) with crisp dark cutout halo
					{
						dx := x - 24.5
						dy := y - 24.5
						dist := math.Hypot(dx, dy)
						if dist <= 6.8 {
							if dist <= 5.0 {
								r, g, b, a = dotR, dotG, dotB, 1.0
							} else {
								r, g, b, a = 0x14, 0x17, 0x1D, 1.0
							}
						}
					}

					accR += r * a
					accG += g * a
					accB += b * a
					accA += a
				}
			}

			alpha := accA * invSamples
			idx := (py*size + px) * 4
			if alpha > 0.001 {
				// Un-premultiply RGB for standard BGRA icon DIB; clamp cleanly.
				outR := clampByte(accR / accA)
				outG := clampByte(accG / accA)
				outB := clampByte(accB / accA)
				outA := clampByte(alpha * 255.0)
				pixels[idx+0] = outB
				pixels[idx+1] = outG
				pixels[idx+2] = outR
				pixels[idx+3] = outA
			}
		}
	}

	// 1-bit all-zero AND mask (alpha channel in 32-bit hbmColor drives transparency).
	var maskBits [size * (size / 8)]byte
	hbmMask, _, _ := procCreateBitmap.Call(size, size, 1, 1, uintptr(unsafe.Pointer(&maskBits[0])))
	if hbmMask == 0 {
		return 0
	}
	defer deleteObject(hbmMask)

	ii := ICONINFO{
		FIcon:    1,
		HbmMask:  hbmMask,
		HbmColor: hbmColor,
	}
	hIcon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	return hIcon
}

func sdRoundedBox(px, py, bx, by, r float64) float64 {
	qx := math.Abs(px) - bx + r
	qy := math.Abs(py) - by + r
	return math.Hypot(math.Max(qx, 0), math.Max(qy, 0)) + math.Min(math.Max(qx, qy), 0) - r
}

// pointInPlexChevron tests whether (x, y) lies inside the iconic Plex `>` chevron
// positioned harmoniously inside the 32x32 tile (leaving room for the bottom-right dot).
func pointInPlexChevron(x, y float64) bool {
	// Symmetric chevron centered at y = 15.5, spanning y in [6.5, 24.5], thickness ~5.6px.
	if y < 6.5 || y > 24.5 {
		return false
	}
	dy := math.Abs(y - 15.5) // 0 at apex, 9.0 at tips
	// Outer right edge slopes from x=22.0 at apex (dy=0) to x=14.8 at tips (dy=9.0).
	rightEdge := 22.0 - dy*0.80
	leftEdge := rightEdge - 5.8
	return x >= leftEdge && x <= rightEdge
}

func clampByte(v float64) byte {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return byte(v + 0.5)
}

// Thin Win32 API wrappers

func registerClassEx(wc *WNDCLASSEXW) (uint16, error) {
	if wc.CbSize == 0 {
		wc.CbSize = uint32(unsafe.Sizeof(*wc))
	}
	atom, _, err := procRegisterClassExW.Call(uintptr(unsafe.Pointer(wc)))
	if atom == 0 {
		return 0, err
	}
	return uint16(atom), nil
}

func createWindowEx(exStyle uint32, className, title string, style uint32, x, y, w, h int32, parent, menu, inst, param uintptr) uintptr {
	classPtr := utf16Ptr(className)
	var titlePtr *uint16
	if title != "" {
		titlePtr = utf16Ptr(title)
	}
	hwnd, _, _ := procCreateWindowExW.Call(
		uintptr(exStyle),
		uintptr(unsafe.Pointer(classPtr)),
		uintptr(unsafe.Pointer(titlePtr)),
		uintptr(style),
		uintptr(x),
		uintptr(y),
		uintptr(w),
		uintptr(h),
		parent,
		menu,
		inst,
		param,
	)
	runtime.KeepAlive(classPtr)
	runtime.KeepAlive(titlePtr)
	return hwnd
}

func defWindowProc(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

func showWindow(hwnd uintptr, cmd int32) bool {
	r, _, _ := procShowWindow.Call(hwnd, uintptr(cmd))
	return r != 0
}

func updateWindow(hwnd uintptr) bool {
	r, _, _ := procUpdateWindow.Call(hwnd)
	return r != 0
}

func setForegroundWindow(hwnd uintptr) bool {
	r, _, _ := procSetForegroundWindow.Call(hwnd)
	return r != 0
}

func getForegroundWindow() uintptr {
	r, _, _ := procGetForegroundWindow.Call()
	return r
}

func setFocus(hwnd uintptr) uintptr {
	r, _, _ := procSetFocus.Call(hwnd)
	return r
}

func setWindowPos(hwnd, after uintptr, x, y, cx, cy int32, flags uint32) bool {
	r, _, _ := procSetWindowPos.Call(hwnd, after, uintptr(x), uintptr(y), uintptr(cx), uintptr(cy), uintptr(flags))
	return r != 0
}

func moveWindow(hwnd uintptr, x, y, w, h int32, repaint bool) bool {
	var rep uintptr
	if repaint {
		rep = 1
	}
	r, _, _ := procMoveWindow.Call(hwnd, uintptr(x), uintptr(y), uintptr(w), uintptr(h), rep)
	return r != 0
}

func invalidateRect(hwnd uintptr, rc *RECT, erase bool) {
	var e uintptr
	if erase {
		e = 1
	}
	procInvalidateRect.Call(hwnd, uintptr(unsafe.Pointer(rc)), e)
}

func destroyWindow(hwnd uintptr) bool {
	r, _, _ := procDestroyWindow.Call(hwnd)
	return r != 0
}

func postMessage(hwnd uintptr, msg uint32, wp, lp uintptr) bool {
	r, _, _ := procPostMessageW.Call(hwnd, uintptr(msg), wp, lp)
	return r != 0
}

func sendMessage(hwnd uintptr, msg uint32, wp, lp uintptr) uintptr {
	r, _, _ := procSendMessageW.Call(hwnd, uintptr(msg), wp, lp)
	return r
}

func postQuitMessage(code int32) {
	procPostQuitMessage.Call(uintptr(code))
}

func getMessage(msg *MSG, hwnd uintptr, min, max uint32) int32 {
	r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(msg)), hwnd, uintptr(min), uintptr(max))
	return int32(r)
}

func translateMessage(msg *MSG) bool {
	r, _, _ := procTranslateMessage.Call(uintptr(unsafe.Pointer(msg)))
	return r != 0
}

func dispatchMessage(msg *MSG) uintptr {
	r, _, _ := procDispatchMessageW.Call(uintptr(unsafe.Pointer(msg)))
	return r
}

func setTimer(hwnd, id uintptr, ms uint32) uintptr {
	r, _, _ := procSetTimer.Call(hwnd, id, uintptr(ms), 0)
	return r
}

func killTimer(hwnd, id uintptr) bool {
	r, _, _ := procKillTimer.Call(hwnd, id)
	return r != 0
}

func getCursorPos() POINT {
	var pt POINT
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	return pt
}

func getClientRect(hwnd uintptr) RECT {
	var rc RECT
	procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	return rc
}

func getWindowRect(hwnd uintptr) RECT {
	var rc RECT
	procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&rc)))
	return rc
}

func isWindowVisible(hwnd uintptr) bool {
	r, _, _ := procIsWindowVisible.Call(hwnd)
	return r != 0
}

func trackMouseEvent(tme *TRACKMOUSEEVENT) bool {
	if tme.CbSize == 0 {
		tme.CbSize = uint32(unsafe.Sizeof(*tme))
	}
	r, _, _ := procTrackMouseEvent.Call(uintptr(unsafe.Pointer(tme)))
	return r != 0
}

func trackMouseLeave(hwnd uintptr) bool {
	tme := TRACKMOUSEEVENT{
		CbSize:    uint32(unsafe.Sizeof(TRACKMOUSEEVENT{})),
		DwFlags:   TME_LEAVE,
		HwndTrack: hwnd,
	}
	return trackMouseEvent(&tme)
}

func setCursor(h uintptr) uintptr {
	r, _, _ := procSetCursor.Call(h)
	return r
}

func loadCursor(id uintptr) uintptr {
	r, _, _ := procLoadCursorW.Call(0, id)
	return r
}

func setWindowText(hwnd uintptr, s string) bool {
	r, _, _ := procSetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(utf16Ptr(s))))
	return r != 0
}

func getWindowText(hwnd uintptr) string {
	n, _, _ := procGetWindowTextLengthW.Call(hwnd)
	if n == 0 {
		return ""
	}
	buf := make([]uint16, n+1)
	procGetWindowTextW.Call(hwnd, uintptr(unsafe.Pointer(&buf[0])), n+1)
	return syscall.UTF16ToString(buf)
}

func getModuleHandle() uintptr {
	r, _, _ := procGetModuleHandleW.Call(0)
	return r
}

func beginPaint(hwnd uintptr, ps *PAINTSTRUCT) uintptr {
	r, _, _ := procBeginPaint.Call(hwnd, uintptr(unsafe.Pointer(ps)))
	return r
}

func endPaint(hwnd uintptr, ps *PAINTSTRUCT) {
	procEndPaint.Call(hwnd, uintptr(unsafe.Pointer(ps)))
}

func createCompatibleDC(hdc uintptr) uintptr {
	r, _, _ := procCreateCompatibleDC.Call(hdc)
	return r
}

func createCompatibleBitmap(hdc uintptr, w, h int32) uintptr {
	r, _, _ := procCreateCompatibleBitmap.Call(hdc, uintptr(w), uintptr(h))
	return r
}

func selectObject(hdc, obj uintptr) uintptr {
	r, _, _ := procSelectObject.Call(hdc, obj)
	return r
}

func deleteObject(h uintptr) bool {
	if h == 0 {
		return false
	}
	r, _, _ := procDeleteObject.Call(h)
	return r != 0
}

func deleteDC(hdc uintptr) bool {
	if hdc == 0 {
		return false
	}
	r, _, _ := procDeleteDC.Call(hdc)
	return r != 0
}

func bitBlt(dst uintptr, x, y, w, h int32, src uintptr, sx, sy int32, rop uint32) bool {
	r, _, _ := procBitBlt.Call(dst, uintptr(x), uintptr(y), uintptr(w), uintptr(h), src, uintptr(sx), uintptr(sy), uintptr(rop))
	return r != 0
}

func fillRect(hdc uintptr, rc *RECT, brush uintptr) {
	procFillRect.Call(hdc, uintptr(unsafe.Pointer(rc)), brush)
}

func createSolidBrush(color uint32) uintptr {
	r, _, _ := procCreateSolidBrush.Call(uintptr(color))
	return r
}

func createPen(style, width int32, color uint32) uintptr {
	r, _, _ := procCreatePen.Call(uintptr(style), uintptr(width), uintptr(color))
	return r
}

func roundRect(hdc uintptr, l, t, r, b, ew, eh int32) bool {
	ret, _, _ := procRoundRect.Call(hdc, uintptr(l), uintptr(t), uintptr(r), uintptr(b), uintptr(ew), uintptr(eh))
	return ret != 0
}

func ellipse(hdc uintptr, l, t, r, b int32) bool {
	ret, _, _ := procEllipse.Call(hdc, uintptr(l), uintptr(t), uintptr(r), uintptr(b))
	return ret != 0
}

func moveToEx(hdc uintptr, x, y int32) {
	procMoveToEx.Call(hdc, uintptr(x), uintptr(y), 0)
}

func lineTo(hdc uintptr, x, y int32) {
	procLineTo.Call(hdc, uintptr(x), uintptr(y))
}

func setBkMode(hdc uintptr, mode int32) int32 {
	r, _, _ := procSetBkMode.Call(hdc, uintptr(mode))
	return int32(r)
}

func setBkColor(hdc uintptr, color uint32) uint32 {
	r, _, _ := procSetBkColor.Call(hdc, uintptr(color))
	return uint32(r)
}

func setTextColor(hdc uintptr, color uint32) uint32 {
	r, _, _ := procSetTextColor.Call(hdc, uintptr(color))
	return uint32(r)
}

func drawText(hdc uintptr, s string, rc *RECT, format uint32) int32 {
	u16, err := syscall.UTF16FromString(s)
	if err != nil {
		u16, _ = syscall.UTF16FromString(strings.ReplaceAll(s, "\x00", ""))
	}
	n := len(u16) - 1 // exclude NUL terminator
	if n <= 0 {
		return 0
	}
	r, _, _ := procDrawTextW.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(n), uintptr(unsafe.Pointer(rc)), uintptr(format))
	return int32(r)
}

func getTextExtent(hdc uintptr, s string) SIZE {
	u16, err := syscall.UTF16FromString(s)
	if err != nil {
		u16, _ = syscall.UTF16FromString(strings.ReplaceAll(s, "\x00", ""))
	}
	n := len(u16) - 1
	if n <= 0 {
		return SIZE{}
	}
	var sz SIZE
	procGetTextExtentPoint32W.Call(hdc, uintptr(unsafe.Pointer(&u16[0])), uintptr(n), uintptr(unsafe.Pointer(&sz)))
	return sz
}

func getStockObject(i int32) uintptr {
	r, _, _ := procGetStockObject.Call(uintptr(i))
	return r
}

func enableWindow(hwnd uintptr, en bool) bool {
	var v uintptr
	if en {
		v = 1
	}
	r, _, _ := procEnableWindow.Call(hwnd, v)
	return r != 0
}

func setCheckbox(hwnd uintptr, checked bool) {
	var st uintptr = BST_UNCHECKED
	if checked {
		st = BST_CHECKED
	}
	sendMessage(hwnd, BM_SETCHECK, st, 0)
}

func getCheckbox(hwnd uintptr) bool {
	return sendMessage(hwnd, BM_GETCHECK, 0, 0) == BST_CHECKED
}

func destroyIcon(h uintptr) bool {
	if h == 0 {
		return false
	}
	r, _, _ := procDestroyIcon.Call(h)
	return r != 0
}

func setFont(hwnd, hfont uintptr) {
	sendMessage(hwnd, WM_SETFONT, hfont, 1)
}

func setWindowLongPtr(hwnd uintptr, idx int32, val uintptr) uintptr {
	r, _, _ := procSetWindowLongPtrW.Call(hwnd, uintptr(idx), val)
	return r
}

func getWindowLongPtr(hwnd uintptr, idx int32) uintptr {
	r, _, _ := procGetWindowLongPtrW.Call(hwnd, uintptr(idx))
	return r
}

func getSystemMetrics(idx int32) int32 {
	r, _, _ := procGetSystemMetrics.Call(uintptr(idx))
	return int32(r)
}

func messageBox(hwnd uintptr, text, caption string, flags uint32) int32 {
	r, _, _ := procMessageBoxW.Call(
		hwnd,
		uintptr(unsafe.Pointer(utf16Ptr(text))),
		uintptr(unsafe.Pointer(utf16Ptr(caption))),
		uintptr(flags),
	)
	return int32(r)
}

func registerWindowMessage(name string) uint32 {
	r, _, _ := procRegisterWindowMessageW.Call(uintptr(unsafe.Pointer(utf16Ptr(name))))
	return uint32(r)
}

func findWindow(className string) uintptr {
	r, _, _ := procFindWindowW.Call(uintptr(unsafe.Pointer(utf16Ptr(className))), 0)
	return r
}

func createMutex(name string) (uintptr, error) {
	h, _, err := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(utf16Ptr(name))))
	if h == 0 {
		return 0, err
	}
	return h, err
}

func closeHandle(h uintptr) {
	if h != 0 {
		procCloseHandle.Call(h)
	}
}

// Active modeless dialog HWNDs registered on the UI thread for IsDialogMessageW keyboard navigation.
var activeDialogWindows []uintptr

func registerDialogWindow(hwnd uintptr) {
	if hwnd == 0 {
		return
	}
	for _, h := range activeDialogWindows {
		if h == hwnd {
			return
		}
	}
	activeDialogWindows = append(activeDialogWindows, hwnd)
}

func unregisterDialogWindow(hwnd uintptr) {
	for i, h := range activeDialogWindows {
		if h == hwnd {
			activeDialogWindows = append(activeDialogWindows[:i], activeDialogWindows[i+1:]...)
			return
		}
	}
}

func dispatchDialogMessage(msg *MSG) bool {
	for _, h := range activeDialogWindows {
		if h != 0 && isWindowVisible(h) {
			r, _, _ := procIsDialogMessageW.Call(h, uintptr(unsafe.Pointer(msg)))
			if r != 0 {
				return true
			}
		}
	}
	return false
}
