//go:build windows

package main

import (
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	kernel32         = syscall.NewLazyDLL("kernel32.dll")
	procCreateMutexW = kernel32.NewProc("CreateMutexW")
	user32           = syscall.NewLazyDLL("user32.dll")
	procMessageBoxW  = user32.NewProc("MessageBoxW")
)

var instanceHandle syscall.Handle

// acquireSingleInstance stops a second copy from starting while the first one is
// still running.
func acquireSingleInstance() bool {
	name, err := syscall.UTF16PtrFromString("Local\\WiFiTransferSingleInstance")
	if err != nil {
		return true
	}
	h, _, callErr := procCreateMutexW.Call(0, 0, uintptr(unsafe.Pointer(name)))
	if h == 0 {
		return true
	}
	if callErr == syscall.ERROR_ALREADY_EXISTS {
		syscall.CloseHandle(syscall.Handle(h))
		return false
	}
	instanceHandle = syscall.Handle(h)
	return true
}

// notify shows a small message box. Used only for errors, because the program
// has no console window.
func notify(title, msg string) {
	t, err1 := syscall.UTF16PtrFromString(title)
	m, err2 := syscall.UTF16PtrFromString(msg)
	if err1 != nil || err2 != nil {
		return
	}
	procMessageBoxW.Call(0, uintptr(unsafe.Pointer(m)), uintptr(unsafe.Pointer(t)), 0x00000040)
}

func configDir() string {
	if base := os.Getenv("LOCALAPPDATA"); base != "" {
		return filepath.Join(base, "WiFiTransfer")
	}
	return filepath.Join(os.TempDir(), "WiFiTransfer")
}

// findBrowser looks for a Chromium-based browser that can host the page in its
// own app window.
func findBrowser() string {
	rels := []string{
		`Microsoft\Edge\Application\msedge.exe`,
		`Google\Chrome\Application\chrome.exe`,
		`BraveSoftware\Brave-Browser\Application\brave.exe`,
	}
	for _, env := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		base := os.Getenv(env)
		if base == "" {
			continue
		}
		for _, rel := range rels {
			p := filepath.Join(base, rel)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
	}
	for _, n := range []string{"msedge.exe", "chrome.exe", "brave.exe"} {
		if p, err := exec.LookPath(n); err == nil {
			return p
		}
	}
	return ""
}

// screenDIP returns the primary screen size in device-independent pixels, so the
// window fits on small laptops as well as large monitors.
func screenDIP() (int, int) {
	gsm := user32.NewProc("GetSystemMetrics")
	if err := gsm.Find(); err != nil {
		return 0, 0
	}
	w, _, _ := gsm.Call(0)
	h, _, _ := gsm.Call(1)
	dpi := 96.0
	if p := user32.NewProc("GetDpiForSystem"); p.Find() == nil {
		if v, _, _ := p.Call(); v >= 96 && v <= 480 {
			dpi = float64(v)
		}
	}
	return int(float64(w) * 96 / dpi), int(float64(h) * 96 / dpi)
}

// openAppWindow opens the page in a window of its own: no tabs, no address bar,
// no browser menus, its own icon and title. It returns a function that blocks
// until that window is closed.
func openAppWindow(url string) (func(), bool) {
	browser := findBrowser()
	if browser == "" {
		return nil, false
	}
	profile := filepath.Join(configDir(), "profile")
	if err := os.MkdirAll(profile, 0o755); err != nil {
		profile = filepath.Join(os.TempDir(), "WiFiTransferProfile")
		os.MkdirAll(profile, 0o755)
	}
	ww, hh := 1180, 840
	if sw, sh := screenDIP(); sw > 700 && sh > 500 {
		if ww > sw-80 {
			ww = sw - 80
		}
		if hh > sh-120 {
			hh = sh - 120
		}
		if ww < 920 {
			ww = 920
		}
		if hh < 640 {
			hh = 640
		}
	}
	log.Printf("window size %dx%d", ww, hh)
	cmd := exec.Command(browser,
		"--app="+url,
		"--user-data-dir="+profile,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-features=Translate",
		fmt.Sprintf("--window-size=%d,%d", ww, hh),
	)
	if err := cmd.Start(); err != nil {
		return nil, false
	}
	log.Printf("app window started with %s", browser)
	return func() { cmd.Wait() }, true
}
