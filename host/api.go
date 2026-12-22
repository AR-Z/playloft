package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"io"
	"io/fs"
	"log"
	"math"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/skip2/go-qrcode"
)

//go:embed all:dist
var dist embed.FS

type App struct {
	store   *Store
	lib     *Library
	codes   *Codes
	limiter *Limiter
	net     *Discovery
	conv    *Converter
	details *Details
	addons  *Addons
	tvs     *TVs
	posters sync.Mutex
	server  bool // running without a desktop, where starting at login means nothing
	port    int
	control string // lets a second launch on this computer reach the running one
}

func send(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(map[string]string{"error": msg})
}

func receive(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(v); err != nil {
		fail(w, http.StatusBadRequest, "That request was not valid.")
		return false
	}
	return true
}

func (a *App) saved(w http.ResponseWriter, err error) {
	if err != nil {
		fail(w, http.StatusInternalServerError, "Could not save the change on the host: "+err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /api/session", a.getSession)
	m.HandleFunc("POST /api/login", a.login)
	m.HandleFunc("POST /api/local/launch", a.localLaunch)
	m.HandleFunc("POST /api/logout", a.signedIn(a.logout))

	m.HandleFunc("GET /api/library", a.signedIn(a.getLibrary))
	m.HandleFunc("POST /api/scan", a.signedIn(a.rescan))
	m.HandleFunc("GET /api/stream/{id}", a.signedIn(a.stream))
	m.HandleFunc("GET /api/art/{id}", a.signedIn(a.getArt))
	m.HandleFunc("PUT /api/art/{id}", a.signedIn(a.putArt))
	m.HandleFunc("GET /api/subtitles/{id}", a.signedIn(a.subtitles))
	m.HandleFunc("GET /api/lyrics/{id}", a.signedIn(a.lyrics))
	m.HandleFunc("PUT /api/progress/{id}", a.signedIn(a.putProgress))
	m.HandleFunc("GET /api/peers", a.signedIn(a.peers))
	m.HandleFunc("GET /api/probe/{id}", a.signedIn(a.getProbe))
	m.HandleFunc("GET /api/hls/{id}/{height}/{session}/{file}", a.signedIn(a.hls))
	m.HandleFunc("GET /api/picture", a.signedIn(a.getPicture))
	m.HandleFunc("POST /api/profiles", a.signedIn(a.addProfile))
	m.HandleFunc("PUT /api/profile", a.signedIn(a.useProfile))
	m.HandleFunc("PUT /api/favorites/{id}", a.signedIn(a.putFavorite))
	m.HandleFunc("POST /api/playlists", a.signedIn(a.putPlaylist))
	m.HandleFunc("PUT /api/playlists/{id}", a.signedIn(a.putPlaylist))
	m.HandleFunc("DELETE /api/playlists/{id}", a.signedIn(a.removePlaylist))
	m.HandleFunc("GET /api/upload", a.signedIn(a.getUploadFolders))
	m.HandleFunc("POST /api/upload", a.signedIn(a.upload))
	m.HandleFunc("GET /api/tvs", a.signedIn(a.listTVs))
	m.HandleFunc("GET /api/tv", a.signedIn(a.tvStatus))
	m.HandleFunc("POST /api/tv/play", a.signedIn(a.playOnTV))
	m.HandleFunc("POST /api/tv/control", a.signedIn(a.controlTV))
	m.HandleFunc("GET /tv/{ticket}/{file}", a.tvFile)

	m.HandleFunc("GET /api/addons", a.signedIn(a.listAddons))
	m.HandleFunc("POST /api/addons", a.owner(a.addAddon))
	m.HandleFunc("DELETE /api/addons/{id}", a.owner(a.removeAddon))
	m.HandleFunc("GET /api/addons/ask/{id}/{resource}", a.signedIn(a.askAddon))
	m.HandleFunc("GET /api/addons/picture", a.signedIn(a.addonPicture))
	m.HandleFunc("GET /api/addons/source/{id}", a.signedIn(a.openSource))
	m.HandleFunc("GET /api/addons/hls/{id}/{n}", a.signedIn(a.addonHLS))
	m.HandleFunc("GET /api/addons/subtitles/{id}", a.signedIn(a.addonSubtitles))
	m.HandleFunc("GET /feed/{secret}/{id}/{file}", a.feed)

	m.HandleFunc("GET /api/settings", a.owner(a.getSettings))
	m.HandleFunc("PUT /api/settings", a.owner(a.putSettings))
	m.HandleFunc("PUT /api/profiles/{id}", a.signedIn(a.editProfile))
	m.HandleFunc("GET /api/profiles/{id}/photo", a.signedIn(a.getProfilePhoto))
	m.HandleFunc("DELETE /api/profiles/{id}", a.owner(a.removeProfile))
	m.HandleFunc("GET /api/details", a.owner(a.searchDetails))
	m.HandleFunc("PUT /api/details", a.owner(a.chooseDetails))
	m.HandleFunc("PUT /api/options", a.owner(a.putOptions))
	m.HandleFunc("PUT /api/password", a.owner(a.putPassword))
	m.HandleFunc("GET /api/browse", a.owner(a.browse))
	m.HandleFunc("POST /api/folders", a.owner(a.addFolder))
	m.HandleFunc("DELETE /api/folders", a.owner(a.removeFolder))
	m.HandleFunc("POST /api/pair", a.owner(a.pair))
	m.HandleFunc("DELETE /api/devices/{id}", a.owner(a.removeDevice))
	m.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { fail(w, http.StatusNotFound, "Not found.") })
	m.HandleFunc("/", a.static)

	return http.NewCrossOriginProtection().Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Content-Security-Policy", "default-src 'self'; img-src 'self' data: blob:; media-src 'self' blob:; style-src 'self' 'unsafe-inline'; frame-ancestors 'none'; base-uri 'none'; form-action 'self'")
		m.ServeHTTP(w, r)
	}))
}

func (a *App) static(w http.ResponseWriter, r *http.Request) {
	root, _ := fs.Sub(dist, "dist")
	name := strings.TrimPrefix(r.URL.Path, "/")
	if st, err := fs.Stat(root, name); name == "" || err != nil || st.IsDir() {
		b, err := fs.ReadFile(root, "index.html")
		if err != nil {
			http.Error(w, "The interface was not built. Run scripts/build first.", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(b)
		return
	}
	if strings.HasPrefix(name, "assets/") {
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	}
	switch filepath.Ext(name) { // Windows can map these wrongly in its registry
	case ".js":
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	case ".css":
		w.Header().Set("Content-Type", "text/css; charset=utf-8")
	case ".webmanifest":
		w.Header().Set("Content-Type", "application/manifest+json")
	}
	if ext := filepath.Ext(name); (ext == ".js" || ext == ".css") && takesGzip(r) {
		if b, err := fs.ReadFile(root, name); err == nil {
			w.Header().Set("Content-Encoding", "gzip")
			w.Header().Set("Vary", "Accept-Encoding")
			w.Write(packedFile(name, b))
			return
		}
	}
	http.ServeFileFS(w, r, root, name)
}

// ---- Sign-in ----

func (a *App) getSession(w http.ResponseWriter, r *http.Request) {
	c := a.store.config()
	out := map[string]any{"app": "playloft", "hostName": c.Name, "hasPassword": c.PasswordHash != "", "signedIn": false}
	if d, ok := a.currentDevice(r); ok {
		out["signedIn"], out["role"] = true, d.Role
		out["profiles"], out["profile"] = c.Profiles, ""
		if slices.ContainsFunc(c.Profiles, func(p Profile) bool { return p.ID == d.Profile }) {
			out["profile"] = d.Profile
		} else if len(c.Profiles) == 1 {
			out["profile"] = c.Profiles[0].ID
		}
	}
	send(w, out)
}

func (a *App) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password, Code, Device string }
	if !receive(w, r, &in) {
		return
	}
	ip := remoteIP(r)
	if a.limiter.blocked(ip) {
		fail(w, http.StatusTooManyRequests, "Too many attempts. Wait 5 minutes, then try again.")
		return
	}
	role, ok := "", false
	if in.Code != "" {
		role, ok = a.codes.redeem(in.Code)
	} else if a.store.checkPassword(in.Password) {
		role, ok = roleOwner, true
	}
	if !ok {
		a.limiter.fail(ip)
		msg := "That password is not right. Check it and try again."
		if in.Code != "" {
			msg = "That code has expired or was already used. Create a new one on the host."
		}
		fail(w, http.StatusUnauthorized, msg)
		return
	}
	token, err := a.store.addDevice(clip(in.Device, 60, "Unnamed device"), role)
	if err != nil {
		fail(w, http.StatusInternalServerError, "Could not save the sign-in on the host: "+err.Error())
		return
	}
	setSessionCookie(w, r, token)
	w.WriteHeader(http.StatusNoContent)
}

func (a *App) localLaunch(w http.ResponseWriter, r *http.Request) {
	if a.control == "" || r.Header.Get("X-Playloft-Control") != a.control {
		fail(w, http.StatusForbidden, "Not allowed.")
		return
	}
	send(w, map[string]string{"url": a.launchURL()})
}

func (a *App) launchURL() string {
	code, _ := a.codes.issue(roleOwner, 24, 10*time.Minute)
	return fmt.Sprintf("http://localhost:%d/#code=%s", a.port, code)
}

func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	err := a.store.removeDevice(deviceOf(r).ID)
	setSessionCookie(w, r, "")
	a.saved(w, err)
}

// ---- Library and playback ----

func (a *App) getLibrary(w http.ResponseWriter, r *http.Request) {
	items, missing, scanning, at := a.lib.snapshot()
	if deviceOf(r).Role != roleOwner {
		missing = nil // full paths are the owner's business
	}
	sendPacked(w, r, map[string]any{
		"items": a.details.place(items), "missing": missing, "scanning": scanning, "scannedAt": at,
		"folderCount": len(a.store.config().Folders), "details": a.details.all(), "person": a.store.person(a.profileOf(r)),
		"converter": a.conv.ffmpeg != "", "canUpload": a.mayUpload(r),
	})
}

func (a *App) rescan(w http.ResponseWriter, r *http.Request) {
	a.refresh()
	w.WriteHeader(http.StatusNoContent)
}

// refresh lists the folders again, then fills in posters and details in the background.
func (a *App) refresh() {
	a.lib.scan()
	go a.enrich()
}

func (a *App) enrich() {
	items, _, _, _ := a.lib.snapshot()
	if a.conv.ffmpeg != "" && a.posters.TryLock() {
		for _, it := range items {
			if it.Kind != "video" || it.HasArt || a.lib.noPoster(it) {
				continue
			}
			full, ok := a.lib.get(it.ID)
			if !ok {
				continue
			}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			if err := a.conv.poster(ctx, full, a.lib.artPath(full)); err != nil {
				log.Printf("no poster for %s: %v", full.path, err)
				a.lib.skipPoster(full)
			}
			cancel()
		}
		a.posters.Unlock()
	}
	lookup := func() bool { return !a.store.config().NoLookup }
	if lookup() {
		a.details.fill(context.Background(), items, lookup)
		a.details.fill(context.Background(), a.details.place(items), lookup) // albums just found for loose tracks
	}
}

func (a *App) stream(w http.ResponseWriter, r *http.Request) {
	it, ok := a.find(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusNotFound, "That file is no longer in the library.")
		return
	}
	switch r.URL.Query().Get("as") {
	case "mp3":
		p, err := a.conv.mp3(r.Context(), it)
		if err != nil {
			fail(w, http.StatusUnprocessableEntity, "The host cannot convert this file.")
			return
		}
		w.Header().Set("Content-Type", "audio/mpeg")
		http.ServeFile(w, r, p)
	case "mp4":
		if a.conv.ffmpeg == "" {
			fail(w, http.StatusUnprocessableEntity, "The host cannot convert this file.")
			return
		}
		w.Header().Set("Content-Type", "video/mp4")
		if err := a.conv.pour(r.Context(), w, it, "mp4"); err != nil && r.Context().Err() == nil {
			log.Printf("converting %s failed: %v", it.path, err)
			panic(http.ErrAbortHandler) // cuts the connection, so half a file is not mistaken for a whole one
		}
	default:
		a.sendFile(w, r, it)
	}
}

func (a *App) sendFile(w http.ResponseWriter, r *http.Request, it Item) {
	if s := a.addons.source(it.ID); s != nil {
		s.relay(w, r, s.address)
		return
	}
	f, err := os.Open(it.path)
	if err != nil {
		fail(w, http.StatusNotFound, "The host cannot open that file. Check that its drive is connected.")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		fail(w, http.StatusInternalServerError, "The host cannot read that file.")
		return
	}
	w.Header().Set("Content-Type", it.Mime)
	w.Header().Set("Cache-Control", "private, no-cache")
	if r.URL.Query().Has("download") {
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": filepath.Base(it.path)}))
	}
	http.ServeContent(w, r, "", st.ModTime(), f) // handles byte ranges, which seeking needs
}

func (a *App) getArt(w http.ResponseWriter, r *http.Request) {
	it, ok := a.lib.get(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusNotFound, "No artwork.")
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	if it.embeddedArt {
		if m := readTags(it.path); m != nil && m.Picture() != nil {
			ct := http.DetectContentType(m.Picture().Data)
			if strings.HasPrefix(ct, "image/") {
				w.Header().Set("Content-Type", ct)
				w.Write(m.Picture().Data)
				return
			}
		}
	}
	b, err := os.ReadFile(a.lib.artPath(it))
	if err != nil {
		w.Header().Set("Cache-Control", "no-store")
		fail(w, http.StatusNotFound, "No artwork.")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write(b)
}

// putArt stores a frame that a browser captured, so the host needs no video tools.
func (a *App) putArt(w http.ResponseWriter, r *http.Request) {
	it, ok := a.lib.get(r.PathValue("id"))
	if !ok || it.Kind != "video" {
		fail(w, http.StatusNotFound, "No such video.")
		return
	}
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 512<<10))
	if err != nil {
		fail(w, http.StatusRequestEntityTooLarge, "That image is too large.")
		return
	}
	c, err := jpeg.DecodeConfig(bytes.NewReader(b))
	if err != nil || c.Width > 1280 || c.Height > 1280 {
		fail(w, http.StatusBadRequest, "That is not a usable JPEG.")
		return
	}
	a.saved(w, os.WriteFile(a.lib.artPath(it), b, 0o600))
}

var srtTime = regexp.MustCompile(`(\d{2}:\d{2}:\d{2}),(\d{3})`)

func (a *App) subtitles(w http.ResponseWriter, r *http.Request) {
	it, ok := a.find(r.PathValue("id"))
	p := ""
	if ok {
		if p = subtitlePath(it.path); p == "" {
			if in := a.conv.probe(r.Context(), it); in.Subtitles { // a track inside the video
				p, _ = a.conv.file(r.Context(), it, ".vtt", "-map", fmt.Sprintf("0:s:%d", in.subtitle), "-f", "webvtt")
			}
		}
	}
	b, err := os.ReadFile(p)
	if p == "" || err != nil {
		fail(w, http.StatusNotFound, "No subtitles.")
		return
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	b = []byte(toUTF8(b))
	if strings.EqualFold(filepath.Ext(p), ".srt") {
		io.WriteString(w, "WEBVTT\n\n")
		b = srtTime.ReplaceAll(b, []byte("$1.$2"))
	}
	w.Write(b)
}

// toUTF8 reads text files as they come: older ones are often Latin-1.
func toUTF8(b []byte) string {
	b = bytes.TrimPrefix(b, []byte("\xef\xbb\xbf"))
	if utf8.Valid(b) {
		return string(b)
	}
	rs := make([]rune, len(b))
	for i, c := range b {
		rs[i] = rune(c)
	}
	return string(rs)
}

func (a *App) putProgress(w http.ResponseWriter, r *http.Request) {
	var in Progress
	if !receive(w, r, &in) {
		return
	}
	id := r.PathValue("id")
	_, ok := a.lib.get(id)
	if in.Remote != nil { // from a plugin
		ok = id == in.Remote.key() && in.Remote.tidy()
	}
	if !ok || in.Position < 0 || math.IsInf(in.Duration, 0) {
		fail(w, http.StatusBadRequest, "That progress could not be saved.")
		return
	}
	in.At = time.Now()
	a.saved(w, a.store.changePerson(a.profileOf(r), func(p *Person) { p.Progress[id] = in; p.forgetOldRemotes() }))
}

func (a *App) peers(w http.ResponseWriter, r *http.Request) {
	send(w, a.net.peers(r.Context()))
}

// ---- Settings (owner only) ----

func (a *App) getSettings(w http.ResponseWriter, r *http.Request) {
	c := a.store.config()
	me := deviceOf(r).ID
	devices := []map[string]any{}
	for _, d := range c.Devices {
		devices = append(devices, map[string]any{
			"id": d.ID, "name": d.Name, "role": d.Role, "lastSeen": d.LastSeen, "current": d.ID == me,
		})
	}
	send(w, map[string]any{
		"name": c.Name, "folders": c.Folders, "publicUrl": c.PublicURL, "hasPassword": c.PasswordHash != "",
		"devices": devices, "addresses": a.addresses(), "profiles": c.Profiles, "converter": a.conv.ffmpeg != "",
		"options": map[string]any{"allowUploads": c.AllowUploads, "lookup": !c.NoLookup, "autostart": !a.server && startsAtLogin("Playloft")},
		"desktop": !a.server,
	})
}

// putOptions changes the switches that are present and leaves the others.
func (a *App) putOptions(w http.ResponseWriter, r *http.Request) {
	var in struct{ AllowUploads, Lookup, Autostart *bool }
	if !receive(w, r, &in) {
		return
	}
	if in.Autostart != nil && !a.server {
		if err := setStartAtLogin("Playloft", *in.Autostart); err != nil {
			a.saved(w, err)
			return
		}
	}
	err := a.store.update(func(c *Config) {
		if in.AllowUploads != nil {
			c.AllowUploads = *in.AllowUploads
		}
		if in.Lookup != nil {
			c.NoLookup = !*in.Lookup
		}
	})
	if in.Lookup != nil && *in.Lookup {
		go a.enrich()
	}
	a.saved(w, err)
}

func (a *App) addresses() []string {
	if u := a.store.config().PublicURL; u != "" {
		return []string{u}
	}
	out := []string{}
	for _, ip := range lanIPs() {
		out = append(out, fmt.Sprintf("http://%s:%d", ip, a.port))
	}
	return out
}

func (a *App) putSettings(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name, PublicURL string }
	if !receive(w, r, &in) {
		return
	}
	pub := strings.TrimRight(strings.TrimSpace(in.PublicURL), "/")
	if pub != "" {
		u, err := url.Parse(pub)
		if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			fail(w, http.StatusBadRequest, "Enter a full address, such as https://media.example.com.")
			return
		}
	}
	name := clip(in.Name, 60, "Playloft")
	a.saved(w, a.store.update(func(c *Config) { c.Name, c.PublicURL = name, pub }))
}

func (a *App) putPassword(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password string }
	if !receive(w, r, &in) {
		return
	}
	if utf8.RuneCountInString(in.Password) < 10 {
		fail(w, http.StatusBadRequest, "Use at least 10 characters.")
		return
	}
	a.saved(w, a.store.setPassword(in.Password))
}

func (a *App) browse(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	type entry struct {
		Name string `json:"name"`
		Path string `json:"path"`
	}
	dirs := []entry{}
	if p == "" {
		if home, err := os.UserHomeDir(); err == nil {
			for _, n := range []string{"Videos", "Music", "Downloads", "Desktop"} {
				if st, err := os.Stat(filepath.Join(home, n)); err == nil && st.IsDir() {
					dirs = append(dirs, entry{n, filepath.Join(home, n)})
				}
			}
			dirs = append(dirs, entry{"Home", home})
		}
		if runtime.GOOS == "windows" {
			for c := 'A'; c <= 'Z'; c++ {
				d := string(c) + `:\`
				if _, err := os.Stat(d); err == nil {
					dirs = append(dirs, entry{"Drive " + string(c) + ":", d})
				}
			}
		} else {
			dirs = append(dirs, entry{"Whole computer", "/"})
		}
		send(w, map[string]any{"path": "", "parent": "", "dirs": dirs})
		return
	}
	p = filepath.Clean(p)
	list, err := os.ReadDir(p)
	if err != nil {
		fail(w, http.StatusBadRequest, "The host cannot open that folder. Pick another one, or check its permissions.")
		return
	}
	for _, d := range list {
		if d.IsDir() && !strings.HasPrefix(d.Name(), ".") && !strings.HasPrefix(d.Name(), "$") {
			dirs = append(dirs, entry{d.Name(), filepath.Join(p, d.Name())})
		}
	}
	parent := filepath.Dir(p)
	if parent == p {
		parent = ""
	}
	send(w, map[string]any{"path": p, "parent": parent, "dirs": dirs})
}

func (a *App) addFolder(w http.ResponseWriter, r *http.Request) {
	var in struct{ Path string }
	if !receive(w, r, &in) {
		return
	}
	p := filepath.Clean(strings.TrimSpace(in.Path))
	if st, err := os.Stat(p); err != nil || !st.IsDir() || !filepath.IsAbs(p) {
		fail(w, http.StatusBadRequest, "The host has no folder at that path. Check the spelling and use the full path.")
		return
	}
	err := a.store.update(func(c *Config) {
		if !slices.Contains(c.Folders, p) {
			c.Folders = append(c.Folders, p)
		}
	})
	go a.refresh()
	a.saved(w, err)
}

func (a *App) removeFolder(w http.ResponseWriter, r *http.Request) {
	p := r.URL.Query().Get("path")
	err := a.store.update(func(c *Config) {
		c.Folders = slices.DeleteFunc(c.Folders, func(f string) bool { return f == p })
	})
	a.lib.scan()
	a.saved(w, err)
}

func (a *App) pair(w http.ResponseWriter, r *http.Request) {
	code, exp := a.codes.issue(roleViewer, 8, 10*time.Minute)
	type link struct {
		Address string `json:"address"`
		QR      string `json:"qr"`
	}
	links := []link{}
	for _, addr := range a.addresses() {
		png, err := qrcode.Encode(addr+"/#code="+code, qrcode.Medium, 512)
		if err != nil {
			fail(w, http.StatusInternalServerError, "Could not draw the QR code: "+err.Error())
			return
		}
		links = append(links, link{addr, "data:image/png;base64," + base64.StdEncoding.EncodeToString(png)})
	}
	send(w, map[string]any{"code": code[:4] + "-" + code[4:], "expires": exp, "links": links})
}

func (a *App) removeDevice(w http.ResponseWriter, r *http.Request) {
	a.saved(w, a.store.removeDevice(r.PathValue("id")))
}

func clip(s string, n int, fallback string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	if rs := []rune(s); len(rs) > n {
		return string(rs[:n])
	}
	return s
}
