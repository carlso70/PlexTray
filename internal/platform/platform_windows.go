//go:build windows

package platform

import (
	"net/url"
	"os"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"github.com/carlso70/PlexTray/internal/config"
)

const (
	hkeyCurrentUser = 0x80000001
	keyQueryValue   = 0x0001
	keySetValue     = 0x0002
	regSZ           = 1
	swShowNormal    = 1

	plexRegSubKey    = `Software\Plex, Inc.\Plex Media Server`
	startupRegSubKey = `Software\Microsoft\Windows\CurrentVersion\Run`
	startupValueName = `PlexTray`
)

var (
	modAdvapi32          = syscall.NewLazyDLL("advapi32.dll")
	procRegOpenKeyExW    = modAdvapi32.NewProc("RegOpenKeyExW")
	procRegQueryValueExW = modAdvapi32.NewProc("RegQueryValueExW")
	procRegSetValueExW   = modAdvapi32.NewProc("RegSetValueExW")
	procRegDeleteValueW  = modAdvapi32.NewProc("RegDeleteValueW")
	procRegCloseKey      = modAdvapi32.NewProc("RegCloseKey")

	modShell32        = syscall.NewLazyDLL("shell32.dll")
	procShellExecuteW = modShell32.NewProc("ShellExecuteW")
)

func regReadString(subKey, valueName string) (string, bool) {
	subPtr, err := syscall.UTF16PtrFromString(subKey)
	if err != nil {
		return "", false
	}
	valPtr, err := syscall.UTF16PtrFromString(valueName)
	if err != nil {
		return "", false
	}

	var hKey uintptr
	r, _, _ := procRegOpenKeyExW.Call(
		hkeyCurrentUser,
		uintptr(unsafe.Pointer(subPtr)),
		0,
		keyQueryValue,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if r != 0 {
		return "", false
	}
	defer procRegCloseKey.Call(hKey)

	var typ uint32
	var size uint32
	r, _, _ = procRegQueryValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valPtr)),
		0,
		uintptr(unsafe.Pointer(&typ)),
		0,
		uintptr(unsafe.Pointer(&size)),
	)
	const maxRegStringBytes = 65536
	if r != 0 || size == 0 || size > maxRegStringBytes || typ != regSZ {
		return "", false
	}

	buf := make([]uint16, size/2+1)
	bufSize := uint32(len(buf) * 2)
	r, _, _ = procRegQueryValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valPtr)),
		0,
		uintptr(unsafe.Pointer(&typ)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&bufSize)),
	)
	if r != 0 || typ != regSZ {
		return "", false
	}
	n := int(bufSize / 2)
	if n > len(buf) {
		n = len(buf)
	}
	return syscall.UTF16ToString(buf[:n]), true
}

// DetectLocalPlex reads the local Windows Plex Media Server token from the Registry.
func DetectLocalPlex() (serverURL string, token string, ok bool) {
	tok, found := regReadString(plexRegSubKey, "PlexOnlineToken")
	if !found || tok == "" {
		return "", "", false
	}
	return config.DefaultServerURL, tok, true
}

// IsStartupEnabled checks whether PlexTray is registered in HKCU\...\Run.
func IsStartupEnabled() bool {
	val, ok := regReadString(startupRegSubKey, startupValueName)
	return ok && val != ""
}

// SetStartupEnabled adds or removes PlexTray from Windows user startup.
func SetStartupEnabled(enable bool) error {
	subPtr, err := syscall.UTF16PtrFromString(startupRegSubKey)
	if err != nil {
		return err
	}
	valPtr, err := syscall.UTF16PtrFromString(startupValueName)
	if err != nil {
		return err
	}

	var hKey uintptr
	r, _, _ := procRegOpenKeyExW.Call(
		hkeyCurrentUser,
		uintptr(unsafe.Pointer(subPtr)),
		0,
		keySetValue,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if r != 0 {
		return syscall.Errno(r)
	}
	defer procRegCloseKey.Call(hKey)

	if !enable {
		r, _, _ = procRegDeleteValueW.Call(hKey, uintptr(unsafe.Pointer(valPtr)))
		if r != 0 && r != 2 {
			return syscall.Errno(r)
		}
		return nil
	}

	exe, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := `"` + exe + `"`
	u16, err := syscall.UTF16FromString(cmd)
	if err != nil {
		return err
	}
	r, _, _ = procRegSetValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valPtr)),
		0,
		regSZ,
		uintptr(unsafe.Pointer(&u16[0])),
		uintptr(len(u16)*2),
	)
	if r != 0 {
		return syscall.Errno(r)
	}
	return nil
}

// OpenBrowserURL safely validates an http(s) URL and opens it in the default browser.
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
	verbPtr, err := syscall.UTF16PtrFromString("open")
	if err != nil {
		return
	}
	urlPtr, err := syscall.UTF16PtrFromString(u.String())
	if err != nil {
		return
	}
	procShellExecuteW.Call(
		0,
		uintptr(unsafe.Pointer(verbPtr)),
		uintptr(unsafe.Pointer(urlPtr)),
		0,
		0,
		swShowNormal,
	)
	runtime.KeepAlive(verbPtr)
	runtime.KeepAlive(urlPtr)
}
