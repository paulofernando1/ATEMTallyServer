//go:build !windows

package winutil

// ApplyWindowTheme is a no-op on non-Windows platforms.
func ApplyWindowTheme(_ string, _ bool) {}
