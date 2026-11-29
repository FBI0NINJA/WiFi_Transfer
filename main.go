package main

import (
	"crypto/rand"
	_ "embed"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	qrcode "github.com/skip2/go-qrcode"
)

//go:embed page.html
var pageHTML []byte

//go:embed icon.ico
var iconICO []byte

const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"

type app struct {
	dir   string
	token string
	port  int
	mu    sync.Mutex
	qrPNG []byte
	qrFor string
	last  string
}

type netURL struct {
	URL     string `json:"url"`
	IP      string `json:"ip"`
	Iface   string `json:"iface"`
	Hotspot bool   `json:"hotspot"`
}

var lastLocal atomic.Int64 // last time a page on this PC talked to us

func randomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "a1b2c3"
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

// hotspotScore guesses which address belongs to a phone hotspot / direct link.
// Android hotspots hand out 192.168.43.x, iPhones 172.20.10.x, Windows mobile
// hotspot 192.168.137.x.
func hotspotScore(ip string) int {
	switch {
	case strings.HasPrefix(ip, "192.168.43."):
		return 100
	case strings.HasPrefix(ip, "172.20.10."):
		return 95
	case strings.HasPrefix(ip, "192.168.137."):
		return 90
	case strings.HasPrefix(ip, "192.168.42."):
		return 85
	case strings.HasPrefix(ip, "192.168."):
		return 60
	case strings.HasPrefix(ip, "10."):
		return 50
	case strings.HasPrefix(ip, "172."):
		return 40
	default:
		return 10
	}
}

// ifaceScore ranks candidate addresses. The phone has to reach the address over
// the network the two devices actually share, so adapters that belong to virtual
// machines, containers or VPNs are pushed down, and the usual Wi-Fi and hotspot
// adapters are pushed up.
func ifaceScore(name, ip string) int {
	s := hotspotScore(ip)
	n := strings.ToLower(name)
	for _, bad := range []string{"vethernet", "vmware", "virtualbox", "hyper-v", "wsl", "docker", "tap", "tun", "bluetooth", "teredo", "isatap", "npcap", "zerotier", "tailscale", "wireguard"} {
		if strings.Contains(n, bad) {
			s -= 70
		}
	}
	switch {
	case strings.Contains(n, "wi-fi"), strings.Contains(n, "wifi"), strings.Contains(n, "wlan"), strings.Contains(n, "wireless"):
		s += 15
	case strings.Contains(n, "local area connection"):
		s += 12
	case strings.Contains(n, "ethernet"), strings.Contains(n, "eth"):
		s += 6
	}
	return s
}

func localURLs(port int, token string) []netURL {
	type cand struct {
		ip    string
		iface string
		score int
	}
	var cands []cand
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, ifc := range ifaces {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := ifc.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip4 := ipnet.IP.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() || ip4.IsUnspecified() {
				continue
			}
			s := ip4.String()
			if seen[s] {
				continue
			}
			seen[s] = true
			cands = append(cands, cand{ip: s, iface: ifc.Name, score: ifaceScore(ifc.Name, s)})
		}
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].score != cands[j].score {
			return cands[i].score > cands[j].score
		}
		return cands[i].ip < cands[j].ip
	})
	out := make([]netURL, 0, len(cands))
	for _, c := range cands {
		out = append(out, netURL{
			URL:     fmt.Sprintf("http://%s:%d/%s/", c.ip, port, token),
			IP:      c.ip,
			Iface:   c.iface,
			Hotspot: hotspotScore(c.ip) >= 85,
		})
	}
	return out
}

func (a *app) page(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(pageHTML)
}

func (a *app) apiNet(w http.ResponseWriter, r *http.Request) {
	urls := localURLs(a.port, a.token)
	primary := ""
	if len(urls) > 0 {
		primary = urls[0].URL
	}
	a.mu.Lock()
	if primary != "" && primary != a.last {
		if png, err := qrcode.Encode(primary, qrcode.Medium, 700); err == nil {
			a.qrPNG = png
			a.qrFor = primary
			log.Printf("network address is now %s", primary)
		}
	}
	a.last = primary
	a.mu.Unlock()

	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{
		"primary": primary,
		"urls":    urls,
		"online":  len(urls) > 0,
		"local":   fmt.Sprintf("http://localhost:%d/%s/", a.port, a.token),
	})
}

func (a *app) qr(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	png, forURL := a.qrPNG, a.qrFor
	a.mu.Unlock()
	if png == nil {
		urls := localURLs(a.port, a.token)
		if len(urls) == 0 {
			http.Error(w, "no network", http.StatusServiceUnavailable)
			return
		}
		p, err := qrcode.Encode(urls[0].URL, qrcode.Medium, 700)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		a.mu.Lock()
		a.qrPNG, a.qrFor = p, urls[0].URL
		a.mu.Unlock()
		png, forURL = p, urls[0].URL
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Target-URL", forURL)
	w.Write(png)
}

func (a *app) favicon(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "image/x-icon")
	w.Header().Set("Cache-Control", "max-age=86400")
	w.Write(iconICO)
}

func (a *app) ping(w http.ResponseWriter, r *http.Request) {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			lastLocal.Store(time.Now().UnixNano())
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

type fileInfo struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	Mod  int64  `json:"mod"`
}

func (a *app) listFiles() ([]fileInfo, error) {
	ents, err := os.ReadDir(a.dir)
	if err != nil {
		return nil, err
	}
	out := make([]fileInfo, 0, len(ents))
	for _, e := range ents {
		if e.IsDir() || strings.HasPrefix(e.Name(), ".") {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, fileInfo{Name: e.Name(), Size: info.Size(), Mod: info.ModTime().Unix()})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Mod > out[j].Mod })
	return out, nil
}

func cleanName(name string) string {
	name = filepath.Base(strings.ReplaceAll(name, "\\", "/"))
	name = strings.Map(func(r rune) rune {
		if r < 32 || r == 0 || r == '/' || r == '\\' || r == ':' || r == '*' || r == '?' || r == '"' || r == '<' || r == '>' || r == '|' {
			return '_'
		}
		return r
	}, name)
	name = strings.TrimSpace(strings.Trim(name, "."))
	if name == "" {
		name = "file"
	}
	if len(name) > 120 {
		ext := filepath.Ext(name)
		if len(ext) > 12 {
			ext = ""
		}
		name = name[:120-len(ext)] + ext
	}
	return name
}

func (a *app) uniquePath(name string) (string, *os.File, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for i := 0; i < 500; i++ {
		cand := name
		if i > 0 {
			cand = fmt.Sprintf("%s (%d)%s", stem, i, ext)
		}
		p := filepath.Join(a.dir, cand)
		f, err := os.OpenFile(p, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err == nil {
			return cand, f, nil
		}
		if !os.IsExist(err) {
			return "", nil, err
		}
	}
	return "", nil, fmt.Errorf("too many files with the same name")
}

func (a *app) apiList(w http.ResponseWriter, r *http.Request) {
	files, err := a.listFiles()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(map[string]any{"files": files})
}

func (a *app) apiUpload(w http.ResponseWriter, r *http.Request) {
	mr, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "bad upload", http.StatusBadRequest)
		return
	}
	saved := []string{}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			http.Error(w, "upload interrupted", http.StatusBadRequest)
			return
		}
		if part.FileName() == "" {
			part.Close()
			continue
		}
		name := cleanName(part.FileName())
		finalName, dst, err := a.uniquePath(name)
		if err != nil {
			part.Close()
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		n, err := io.Copy(dst, part)
		dst.Close()
		part.Close()
		if err != nil {
			os.Remove(filepath.Join(a.dir, finalName))
			http.Error(w, "could not save file", http.StatusInternalServerError)
			return
		}
		log.Printf("saved %s (%.1f KB)", finalName, float64(n)/1024)
		saved = append(saved, finalName)
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(map[string]any{"saved": saved})
}

func (a *app) apiDelete(w http.ResponseWriter, r *http.Request) {
	name := r.FormValue("name")
	if name == "" || name != filepath.Base(name) || strings.ContainsAny(name, "/\\") || strings.HasPrefix(name, ".") {
		http.Error(w, "bad name", http.StatusBadRequest)
		return
	}
	if err := os.Remove(filepath.Join(a.dir, name)); err != nil {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	log.Printf("deleted %s", name)
	w.WriteHeader(http.StatusOK)
}

func (a *app) apiOpen(w http.ResponseWriter, r *http.Request) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", a.dir)
	case "darwin":
		cmd = exec.Command("open", a.dir)
	default:
		cmd = exec.Command("xdg-open", a.dir)
	}
	if err := cmd.Start(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// apiQuit stops the program. Only the PC itself may call it.
func (a *app) apiQuit(w http.ResponseWriter, r *http.Request) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || !net.ParseIP(host).IsLoopback() {
		http.Error(w, "only this PC can close the app", http.StatusForbidden)
		return
	}
	log.Printf("quit requested from the page")
	w.WriteHeader(http.StatusOK)
	go func() {
		time.Sleep(300 * time.Millisecond)
		os.Exit(0)
	}()
}

func (a *app) download(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == "" || name != filepath.Base(name) || strings.ContainsAny(name, "/\\") || strings.HasPrefix(name, ".") {
		http.NotFound(w, r)
		return
	}
	p := filepath.Join(a.dir, name)
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Disposition", "attachment; filename*=UTF-8''"+urlPathEscape(name))
	http.ServeFile(w, r, p)
}

func urlPathEscape(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '.' || c == '-' || c == '_' || c == '~' {
			b.WriteByte(c)
		} else {
			b.WriteString("%")
			b.WriteString(strings.ToUpper(strconv.FormatInt(int64(c), 16)))
		}
	}
	return b.String()
}

func main() {
	port := flag.Int("port", 8080, "port to listen on")
	dir := flag.String("dir", "", "folder to share")
	noWindow := flag.Bool("no-window", false, "do not open any window (server only)")
	useBrowser := flag.Bool("browser", false, "open the page in the normal browser instead of an app window")
	flag.Parse()

	setupLog()
	if !acquireSingleInstance() {
		log.Printf("already running, exiting")
		notify("نقل الملفات", "البرنامج شغال بالفعل.\nدور على نافذته في شريط المهام.\n\nWiFi Transfer is already running.")
		return
	}

	exeDir := "."
	if exe, err := os.Executable(); err == nil {
		exeDir = filepath.Dir(exe)
	}
	shareDir := *dir
	if shareDir == "" {
		shareDir = filepath.Join(exeDir, "Shared")
	}
	if err := os.MkdirAll(shareDir, 0o755); err != nil {
		shareDir = filepath.Join(os.TempDir(), "Shared")
		os.MkdirAll(shareDir, 0o755)
	}
	if abs, err := filepath.Abs(shareDir); err == nil {
		shareDir = abs
	}

	a := &app{dir: shareDir, token: randomToken(6), port: *port}

	var ln net.Listener
	var err error
	for p := *port; p < *port+25; p++ {
		ln, err = net.Listen("tcp", fmt.Sprintf(":%d", p))
		if err == nil {
			*port = p
			break
		}
	}
	if ln == nil {
		fatal("مقدرتش أفتح بورت على الشبكة.\nاقفل البرامج التانية وجرب تاني.\n\nCould not open a network port.")
		return
	}
	a.port = *port

	urls := localURLs(a.port, a.token)
	if len(urls) > 0 {
		if png, err := qrcode.Encode(urls[0].URL, qrcode.Medium, 700); err == nil {
			a.qrPNG = png
			a.qrFor = urls[0].URL
			a.last = urls[0].URL
		}
	}

	mux := http.NewServeMux()
	t := "/" + a.token
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, t+"/", http.StatusFound)
	})
	mux.HandleFunc("GET "+t+"/{$}", a.page)
	mux.HandleFunc("GET "+t+"/qr.png", a.qr)
	mux.HandleFunc("GET "+t+"/api/net", a.apiNet)
	mux.HandleFunc("GET "+t+"/api/list", a.apiList)
	mux.HandleFunc("GET "+t+"/api/ping", a.ping)
	mux.HandleFunc("POST "+t+"/api/upload", a.apiUpload)
	mux.HandleFunc("POST "+t+"/api/delete", a.apiDelete)
	mux.HandleFunc("POST "+t+"/api/open", a.apiOpen)
	mux.HandleFunc("POST "+t+"/api/quit", a.apiQuit)
	mux.HandleFunc("GET "+t+"/files/{name...}", a.download)
	mux.HandleFunc("GET /favicon.ico", a.favicon)

	localURL := fmt.Sprintf("http://localhost:%d/%s/", a.port, a.token)
	lastLocal.Store(time.Now().UnixNano())

	log.Printf("WiFi Transfer starting: %s  folder=%s", localURL, shareDir)
	for _, u := range urls {
		log.Printf("phone address: %s", u.URL)
	}

	srv := &http.Server{Handler: logging(mux)}

	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			fatal("البرنامج وقف: " + err.Error())
		}
	}()
	time.Sleep(200 * time.Millisecond)

	// Open the page in its own app window. If no Chromium-based browser is
	// found, fall back to the normal browser and say so in the log.
	var exited atomic.Bool
	var wait func()
	if !*noWindow {
		if *useBrowser {
			openBrowser(localURL)
		} else {
			w, ok := openAppWindow(localURL)
			if ok {
				wait = w
			} else {
				log.Printf("no app-window browser found, using the default browser")
				openBrowser(localURL)
			}
		}
	}
	if wait != nil {
		go func() {
			wait()
			exited.Store(true)
			log.Printf("app window closed")
		}()
	}

	// Stop the program when the window is gone. The page pings while it is open,
	// so a window that is still loading or minimised keeps the program alive.
	go func() {
		for {
			time.Sleep(5 * time.Second)
			idle := time.Since(time.Unix(0, lastLocal.Load()))
			if wait != nil && exited.Load() && idle > 15*time.Second {
				log.Printf("window is gone, stopping")
				os.Exit(0)
			}
			if wait == nil && idle > 30*time.Minute {
				log.Printf("no window for 30 minutes, stopping")
				os.Exit(0)
			}
		}
	}()

	// Keep the phone address fresh when the PC moves between networks.
	go func() {
		last := ""
		if len(urls) > 0 {
			last = urls[0].URL
		}
		for {
			time.Sleep(8 * time.Second)
			cur := ""
			if u := localURLs(a.port, a.token); len(u) > 0 {
				cur = u[0].URL
			}
			if cur != last {
				last = cur
				log.Printf("network changed, phone address is now %q", cur)
			}
		}
	}()

	select {}
}

func setupLog() {
	dir := configDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "log.txt"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return
	}
	log.SetOutput(io.MultiWriter(os.Stderr, f))
	log.SetFlags(log.Ldate | log.Ltime)
}

func fatal(msg string) {
	log.Printf("FATAL: %s", msg)
	notify("نقل الملفات", msg)
	os.Exit(1)
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		log.Printf("could not open browser: %v", err)
	}
}

type statusWriter struct {
	http.ResponseWriter
	code int
}

func (s *statusWriter) WriteHeader(c int) {
	s.code = c
	s.ResponseWriter.WriteHeader(c)
}

func logging(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: 200}
		h.ServeHTTP(sw, r)
		p := r.URL.Path
		for _, skip := range []string{"/api/list", "/api/net", "/qr.png", "/api/ping", "/favicon.ico"} {
			if strings.Contains(p, skip) {
				return
			}
		}
		log.Printf("%s %s %d (%s)", r.Method, p, sw.code, time.Since(start).Round(time.Millisecond))
	})
}
