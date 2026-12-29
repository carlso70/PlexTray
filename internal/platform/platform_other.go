//go:build !windows && !linux

package platform

func DetectLocalPlex() (string, string, bool) { return "", "", false }
func IsStartupEnabled() bool                  { return false }
func SetStartupEnabled(enable bool) error     { return nil }
func OpenBrowserURL(raw string)               {}
