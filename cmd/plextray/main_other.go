//go:build !windows && !linux

package main

import "fmt"

func main() {
	fmt.Println("PlexTray supports Windows and Linux. Build with:")
	fmt.Println(`  Windows: GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -ldflags="-H windowsgui" -o PlexTray.exe ./cmd/plextray`)
	fmt.Println(`  Linux:   GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o plextray ./cmd/plextray`)
}
