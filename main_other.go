//go:build !windows

package main

import "fmt"

func main() {
	fmt.Println("PlexTray is a Windows system tray application. Build for Windows with:")
	fmt.Println(`  GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="-H windowsgui" -o PlexTray.exe .`)
}
