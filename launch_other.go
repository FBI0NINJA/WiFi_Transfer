//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
)

func acquireSingleInstance() bool { return true }

func notify(title, msg string) {
	fmt.Fprintf(os.Stderr, "%s: %s\n", title, msg)
}

func configDir() string {
	if base, err := os.UserConfigDir(); err == nil {
		return filepath.Join(base, "WiFiTransfer")
	}
	return filepath.Join(os.TempDir(), "WiFiTransfer")
}

// On Linux and macOS the page opens in the normal browser; there is no app
// window mode here.
func openAppWindow(url string) (func(), bool) {
	openBrowser(url)
	return nil, false
}
