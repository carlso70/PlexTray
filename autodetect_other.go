//go:build !windows

package main

// Stub implementations so `go test` runs cleanly on Linux/WSL during development.

func DetectLocalPlex() (string, string, bool) {
	return "", "", false
}

func IsStartupEnabled() bool {
	return false
}

func SetStartupEnabled(enable bool) error {
	return nil
}
