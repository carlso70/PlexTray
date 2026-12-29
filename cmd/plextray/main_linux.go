//go:build linux

package main

import linuxui "github.com/carlso70/PlexTray/internal/ui/linux"

func main() {
	linuxui.Run()
}
