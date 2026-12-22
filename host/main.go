// Playloft hosts folders of video and audio and streams them to your other devices.
package main

import (
	"crypto/rand"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

type folderFlag []string

func (f *folderFlag) String() string     { return strings.Join(*f, ", ") }
func (f *folderFlag) Set(v string) error { *f = append(*f, v); return nil }

func main() {
	base, _ := os.UserConfigDir()
	var folders folderFlag
	port := flag.Int("port", 8787, "port to listen on")
	dataDir := flag.String("data", filepath.Join(base, "playloft"), "where settings are kept")
	headless := flag.Bool("headless", false, "run without a tray icon or window (for a VPS)")
	noOpen := flag.Bool("no-open", false, "do not open the window at start")
	flag.Var(&folders, "folder", "folder to host; repeat for more than one")
	flag.Parse()

	if runtime.GOOS == "linux" && os.Getenv("DISPLAY") == "" && os.Getenv("WAYLAND_DISPLAY") == "" {
		*headless = true
	}

	// Settings from before the app was renamed move along with it.
	if old := filepath.Join(base, "cove"); *dataDir == filepath.Join(base, "playloft") {
		if _, err := os.Stat(*dataDir); os.IsNotExist(err) {
			os.Rename(old, *dataDir)
		}
	}
	store, err := openStore(*dataDir)
	if err != nil {
		log.Fatalf("cannot open settings in %s: %v", *dataDir, err)
	}
	if f, err := os.OpenFile(filepath.Join(*dataDir, "playloft.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600); err == nil && !*headless {
		// A Windows desktop app has no console, so the log also goes to a file.
		log.SetOutput(io.MultiWriter(f, os.Stderr))
		if runtime.GOOS == "windows" {
			log.SetOutput(f)
		}
	}
	if pw := os.Getenv("PLAYLOFT_PASSWORD"); pw != "" && !store.checkPassword(pw) {
		if len([]rune(pw)) < 10 {
			log.Fatal("PLAYLOFT_PASSWORD needs at least 10 characters")
		}
		if err := store.setPassword(pw); err != nil {
			log.Fatal(err)
		}
	}
	for _, f := range folders {
		p, err := filepath.Abs(f)
		if st, serr := os.Stat(p); err != nil || serr != nil || !st.IsDir() {
			log.Fatalf("no folder at %s", f)
		}
		store.update(func(c *Config) {
			if !slices.Contains(c.Folders, p) {
				c.Folders = append(c.Folders, p)
			}
		})
	}

	controlFile := filepath.Join(*dataDir, "control")
	ln, err := net.Listen("tcp", fmt.Sprintf(":%d", *port))
	if err != nil {
		// Most likely Playloft is already running: show its window instead.
		if u, ok := askRunning(*port, controlFile); ok && !*headless {
			openWindow(u)
			return
		}
		log.Fatalf("cannot listen on port %d: %v (choose another with -port)", *port, err)
	}

	app := &App{
		store: store, codes: &Codes{m: map[string]codeGrant{}}, limiter: &Limiter{m: map[string][]time.Time{}},
		lib: newLibrary(store), port: *port, control: rand.Text(), server: *headless,
		conv: newConverter(*dataDir), details: newDetails(*dataDir), tvs: newTVs(), addons: newAddons(store, *port),
	}
	if err := os.WriteFile(controlFile, []byte(app.control), 0o600); err != nil {
		log.Printf("cannot write %s: %v", controlFile, err)
	}
	app.net = startDiscovery(store.config().Name, rand.Text(), *port)
	defer app.net.stop()
	defer app.conv.stop()

	go func() {
		for {
			app.refresh()
			time.Sleep(2 * time.Minute)
		}
	}()

	srv := &http.Server{Handler: app.handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	go func() {
		if err := srv.Serve(ln); err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	go app.addons.keepFresh()
	log.Printf("hosting on port %d", *port)

	if *headless {
		if c := store.config(); c.PasswordHash == "" && len(c.Devices) == 0 {
			code, _ := app.codes.issue(roleOwner, 24, time.Hour)
			log.Print("no password yet. Open one of these within the hour to set up:")
			for _, addr := range app.addresses() {
				log.Printf("  %s/#code=%s", addr, code)
			}
		}
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
		<-stop
		return
	}
	if !*noOpen {
		openWindow(app.launchURL())
	}
	runTray(app) // returns when the user quits
}

func askRunning(port int, controlFile string) (string, bool) {
	key, err := os.ReadFile(controlFile)
	if err != nil {
		return "", false
	}
	req, _ := http.NewRequest("POST", fmt.Sprintf("http://127.0.0.1:%d/api/local/launch", port), nil)
	req.Header.Set("X-Playloft-Control", string(key))
	res, err := (&http.Client{Timeout: 3 * time.Second}).Do(req)
	if err != nil {
		return "", false
	}
	defer res.Body.Close()
	var out struct{ URL string }
	if res.StatusCode != 200 || json.NewDecoder(res.Body).Decode(&out) != nil {
		return "", false
	}
	return out.URL, strings.HasPrefix(out.URL, "http://localhost:")
}
