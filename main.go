//go:build windows

package main

import (
	"runtime"
	"syscall"
)

const singleInstanceMutexName = `Local\PlexTrayWidgetSingleInstance`

func main() {
	runtime.LockOSThread()
	setProcessDPIAwareness()

	// Enforce single running instance; if already running, wake and show existing widget.
	hMutex, err := createMutex(singleInstanceMutexName)
	if hMutex != 0 {
		if err == syscall.Errno(ERROR_ALREADY_EXISTS) {
			closeHandle(hMutex)
			if existing := findWindow(trayHostClassName); existing != 0 {
				postMessage(existing, wmShowWidget, 0, 0)
			}
			return
		}
		defer closeHandle(hMutex)
	}

	// Load config.json; auto-detect local Windows Plex Media Server if missing or token empty.
	cfgPath := ConfigPath()
	cfg, exists, _ := LoadConfig(cfgPath)
	if !exists || cfg.Token == "" {
		if url, tok, ok := DetectLocalPlex(); ok {
			if !exists || cfg.ServerURL == "" {
				cfg.ServerURL = url
			}
			cfg.Token = tok
			cfg.Normalize()
			_ = SaveConfig(cfgPath, cfg)
		}
	}

	app, err := NewApp(cfg, cfgPath)
	if err != nil {
		messageBox(0, "Failed to initialize PlexTray: "+err.Error(), "PlexTray", MB_OK|MB_ICONERROR)
		return
	}

	widget, err := NewWidgetWindow(app)
	if err != nil {
		app.Quit()
		messageBox(0, "Failed to initialize PlexTray widget: "+err.Error(), "PlexTray", MB_OK|MB_ICONERROR)
		return
	}
	app.widget = widget
	app.settings = NewSettingsWindow(app)

	app.AddTrayIcon()
	go app.pollLoop()

	var msg MSG
	for getMessage(&msg, 0, 0, 0) > 0 {
		if dispatchDialogMessage(&msg) {
			continue
		}
		translateMessage(&msg)
		dispatchMessage(&msg)
	}

	app.Quit()
}
