//go:build !windows && !linux

package main

// Stub implementations for non-Windows/non-Linux platforms.

func DetectLocalPlex() (string, string, bool) {
	return "", "", false
}

func IsStartupEnabled() bool {
	return false
}

func SetStartupEnabled(enable bool) error {
	return nil
}
