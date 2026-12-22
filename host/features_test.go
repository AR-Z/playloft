package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestClassify(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "Media")
	for _, c := range []struct {
		path, kind, title, show string
		year, season, episode   int
	}{
		{"Night of the Living Dead (1968).mkv", "movie", "Night of the Living Dead", "", 1968, 0, 0},
		{"The.General.1926.1080p.BluRay.x264.mkv", "movie", "The General", "", 1926, 0, 0},
		{"2001 A Space Odyssey (1968).mp4", "movie", "2001 A Space Odyssey", "", 1968, 0, 0},
		{"Movies/Charade.1080p.mp4", "movie", "Charade", "", 0, 0, 0},
		{"Charade (1963)/Charade.mp4", "movie", "Charade", "", 1963, 0, 0},
		{"The Lucy Show/Season 1/S01E02.mkv", "episode", "Episode 2", "The Lucy Show", 0, 1, 2},
		{"The.Lucy.Show.S01E03.Lucy.Is.a.Referee.720p.HDTV.mkv", "episode", "Lucy Is a Referee", "The Lucy Show", 0, 1, 3},
		{"Dragnet 2x05.avi", "episode", "Episode 5", "Dragnet", 0, 2, 5},
		{"Holiday 2026/01_Harbour_at_Sunrise.mp4", "clip", "01 Harbour at Sunrise", "", 0, 0, 0},
	} {
		p := filepath.Join(root, filepath.FromSlash(c.path))
		it := &Item{File: filepath.Base(p), Title: tidyTitle(strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))), path: p}
		classify(it, root)
		if it.Type != c.kind || it.Title != c.title || it.Show != c.show || it.Year != c.year || it.Season != c.season || it.Episode != c.episode {
			t.Errorf("%s: got %s %q show=%q %d s%de%d", c.path, it.Type, it.Title, it.Show, it.Year, it.Season, it.Episode)
		}
	}
	if workKey("movie", "The Good, the Bad & the Ugly") != workKey("movie", "good the bad and the ugly") {
		t.Error("spellings of one title should share a key")
	}
}

func TestProfilesKeepTheirOwnThings(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.itemID()
	phone, _ := r.app.store.addDevice("phone", roleViewer)
	tablet, _ := r.app.store.addDevice("tablet", roleViewer)
	owner, _ := r.app.store.addDevice("pc", roleOwner)
	var p Profile
	json.Unmarshal([]byte(r.want(200, "POST", "/api/profiles", phone, `{"name":"Mira"}`)), &p)
	r.want(400, "POST", "/api/profiles", phone, `{"name":"  "}`)
	r.want(204, "PUT", "/api/profile", phone, `{"id":"`+p.ID+`"}`)
	r.want(404, "PUT", "/api/profile", phone, `{"id":"nobody"}`)
	r.want(204, "PUT", "/api/progress/"+id, phone, `{"position":7,"duration":10}`)
	r.want(204, "PUT", "/api/favorites/"+id, phone, `{"on":true}`)
	var l Playlist
	json.Unmarshal([]byte(r.want(200, "POST", "/api/playlists", phone, `{"name":"Slow","items":["`+id+`"]}`)), &l)
	r.want(200, "PUT", "/api/playlists/"+l.ID, phone, `{"name":"Slower","items":[]}`)
	r.want(404, "PUT", "/api/playlists/"+l.ID, tablet, `{"name":"Not mine","items":[]}`)

	me, other := r.app.store.person(p.ID), r.app.store.person("home")
	if me.Progress[id].Position != 7 || len(me.Favorites) != 1 || len(me.Playlists) != 1 || me.Playlists[0].Name != "Slower" {
		t.Errorf("not kept: %+v", me)
	}
	if len(other.Progress)+len(other.Favorites)+len(other.Playlists) != 0 {
		t.Errorf("leaked into another profile: %+v", other)
	}
	r.want(403, "DELETE", "/api/profiles/"+p.ID, phone, "")
	r.want(204, "DELETE", "/api/profiles/"+p.ID, owner, "")
	r.want(400, "DELETE", "/api/profiles/home", owner, "")
	if len(r.app.store.person(p.ID).Favorites) != 0 {
		t.Error("a deleted profile left its data behind")
	}
}

func TestEditingProfiles(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	phone, _ := r.app.store.addDevice("phone", roleViewer)
	owner, _ := r.app.store.addDevice("pc", roleOwner)
	r.want(204, "PUT", "/api/profiles/home", phone, `{"name":"Den"}`) // the only one, so nobody had to pick it
	var mira, tom Profile
	json.Unmarshal([]byte(r.want(200, "POST", "/api/profiles", phone, `{"name":"Mira"}`)), &mira)
	json.Unmarshal([]byte(r.want(200, "POST", "/api/profiles", phone, `{"name":"Tom"}`)), &tom)
	r.want(403, "PUT", "/api/profiles/"+mira.ID, phone, `{"name":"Nobody yet"}`)
	r.want(204, "PUT", "/api/profile", phone, `{"id":"`+mira.ID+`"}`)

	picture := func(side int) string {
		var b bytes.Buffer
		jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, side, side)), nil)
		return base64.StdEncoding.EncodeToString(b.Bytes())
	}
	mine := "/api/profiles/" + mira.ID
	r.want(204, "PUT", mine, phone, `{"name":"Mira B","color":"`+profileColors[4]+`","photo":"`+picture(64)+`"}`)
	p, _ := r.app.profile(mira.ID)
	if p.Name != "Mira B" || p.Color != profileColors[4] || p.Photo == "" {
		t.Errorf("saved %+v", p)
	}
	res, _ := r.do("GET", mine+"/photo", phone, "")
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/jpeg" {
		t.Errorf("photo: %d %s", res.StatusCode, res.Header.Get("Content-Type"))
	}
	r.want(401, "GET", mine+"/photo", "", "")

	// Only real, small pictures and known colors; a refused change changes nothing.
	r.want(400, "PUT", mine, phone, `{"name":"X","photo":"`+base64.StdEncoding.EncodeToString([]byte("<svg onload=alert(1)>"))+`"}`)
	r.want(400, "PUT", mine, phone, `{"name":"X","photo":"`+picture(1100)+`"}`)
	r.want(204, "PUT", mine, phone, `{"name":" ","color":"red;background:url(x)"}`)
	if now, _ := r.app.profile(mira.ID); now != p {
		t.Errorf("became %+v", now)
	}

	// Others' profiles belong to them and to the owner.
	r.want(403, "PUT", "/api/profiles/"+tom.ID, phone, `{"name":"Tim"}`)
	r.want(204, "PUT", "/api/profiles/"+tom.ID, owner, `{"name":"Tim"}`)
	r.want(404, "PUT", "/api/profiles/nobody", owner, `{"name":"Tim"}`)

	r.want(204, "PUT", mine, phone, `{"name":"Mira","photo":""}`)
	r.want(404, "GET", mine+"/photo", phone, "")
	r.want(204, "PUT", mine, phone, `{"name":"Mira","photo":"`+picture(64)+`"}`)
	r.want(204, "DELETE", mine, owner, "")
	if _, err := os.Stat(r.app.photoPath(mira)); err == nil {
		t.Error("a deleted profile left its picture behind")
	}
}

func TestOldHistoryMovesToFirstProfile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "progress.json"), []byte(`{"abc":{"position":42,"duration":100}}`), 0o600)
	s, err := openStore(dir)
	if err != nil || s.person("home").Progress["abc"].Position != 42 {
		t.Errorf("lost: %v %+v", err, s.person("home"))
	}
}

func TestUploads(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	phone, _ := r.app.store.addDevice("phone", roleViewer)
	owner, _ := r.app.store.addDevice("pc", roleOwner)
	dir := r.app.store.config().Folders[0]
	r.want(403, "POST", "/api/upload?folder=0&name=a.mp3", phone, "x")
	r.want(403, "GET", "/api/upload", phone, "")
	r.want(204, "PUT", "/api/options", owner, `{"allowUploads":true}`)
	r.want(204, "POST", "/api/upload?folder=0&name=a.mp3", phone, "one")
	r.want(204, "POST", "/api/upload?folder=0&name=a.mp3", phone, "two")
	r.want(204, "POST", "/api/upload?folder=0&name=..%2F..%2Foutside.mp3", phone, "three")
	r.want(400, "POST", "/api/upload?folder=0&name=run.exe", phone, "x")
	r.want(400, "POST", "/api/upload?folder=7&name=a.mp3", phone, "x")
	if b := r.want(200, "GET", "/api/upload", phone, ""); strings.ContainsAny(b, `/\`) {
		t.Errorf("a paired device saw a full path: %s", b)
	}
	for name, want := range map[string]string{"a.mp3": "one", "a (2).mp3": "two", "outside.mp3": "three"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != want {
			t.Errorf("%s: %q %v", name, b, err)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".playloft-*")); len(left) > 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestStartAtLogin(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	}
	const name = "PlayloftTest"
	defer setStartAtLogin(name, false)
	if err := setStartAtLogin(name, true); err != nil || !startsAtLogin(name) {
		t.Errorf("could not turn on: %v", err)
	}
	if err := setStartAtLogin(name, false); err != nil || startsAtLogin(name) {
		t.Errorf("could not turn off: %v", err)
	}
}

// ---- Conversion ----

func TestConvert(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	c := r.app.conv
	if p := os.Getenv("PLAYLOFT_FFMPEG"); p != "" {
		c.ffmpeg = p
	}
	if c.ffmpeg == "" {
		t.Skip("ffmpeg is not installed")
	}
	dir := r.app.store.config().Folders[0]
	make := func(name string, args ...string) {
		if b, err := exec.Command(c.ffmpeg, append(append([]string{"-loglevel", "error", "-y"}, args...), filepath.Join(dir, name))...).CombinedOutput(); err != nil {
			t.Fatalf("%v %s", err, b)
		}
	}
	os.WriteFile(filepath.Join(dir, "s.srt"), []byte("1\n00:00:01,000 --> 00:00:03,000\nInside the film\n"), 0o644)
	make("Old Film (1950).mkv", "-f", "lavfi", "-i", "testsrc=s=321x241:r=25:d=18", "-f", "lavfi", "-i", "sine=d=18", "-i", filepath.Join(dir, "s.srt"),
		"-c:v", "mpeg2video", "-c:a", "ac3", "-c:s", "subrip")
	make("beep.wma", "-f", "lavfi", "-i", "sine=d=2")
	os.WriteFile(filepath.Join(dir, "trick.avi"), []byte("#EXTM3U\n#EXTINF:5,\nfile:///C:/Windows/win.ini\n#EXT-X-ENDLIST\n"), 0o644)
	r.app.lib.scan()
	find := func(file string) Item {
		items, _, _, _ := r.app.lib.snapshot()
		i := slices.IndexFunc(items, func(i Item) bool { return i.File == file })
		return items[i]
	}
	it := find("Old Film (1950).mkv")
	p := c.probe(context.Background(), it)
	if p.Video != "mpeg2video" || p.Audio != "ac3" || p.Height != 241 || p.Duration < 17.5 || !p.Subtitles {
		t.Errorf("probe: %+v", p)
	}
	tok, _ := r.app.store.addDevice("phone", roleViewer)
	base := "/api/hls/" + it.ID + "/720/abc/"
	if list := r.want(200, "GET", base+"index.m3u8", tok, ""); strings.Count(list, "#EXTINF") != 5 {
		t.Errorf("playlist: %s", list)
	}
	// Out of order, as when someone seeks. Each piece must start where the playlist says.
	for _, n := range []int{3, 0, 1, 4, 2} {
		body := r.want(200, "GET", fmt.Sprintf("%s%d.ts", base, n), tok, "")
		f := filepath.Join(t.TempDir(), "p.ts")
		os.WriteFile(f, []byte(body), 0o600)
		out, _ := exec.Command(c.ffmpeg, "-i", f).CombinedOutput()
		var start float64
		_, rest, _ := strings.Cut(string(out), "start: ")
		fmt.Sscanf(rest, "%f", &start)
		if want := float64(n * pieceSeconds); start < want-0.15 || start > want+0.15 {
			t.Errorf("piece %d starts at %.2f, want about %.0f", n, start, want)
		}
	}
	r.want(404, "GET", base+"99.ts", tok, "")
	r.want(404, "GET", "/api/hls/"+it.ID+"/333/abc/index.m3u8", tok, "")
	r.want(404, "GET", "/api/hls/"+it.ID+"/720/..%2f..%2fx/index.m3u8", tok, "")
	if s := r.want(200, "GET", "/api/subtitles/"+it.ID, tok, ""); !strings.Contains(s, "Inside the film") {
		t.Errorf("subtitles: %q", s)
	}
	if err := c.poster(context.Background(), it, r.app.lib.artPath(it)); err != nil {
		t.Errorf("poster: %v", err)
	}
	r.want(200, "GET", "/api/art/"+it.ID, tok, "")
	if b := r.want(200, "GET", "/api/stream/"+it.ID+"?as=mp4", tok, ""); len(b) < 10000 || b[4:8] != "ftyp" {
		t.Errorf("mp4 download: %d bytes", len(b))
	}
	if b := r.want(200, "GET", "/api/stream/"+find("beep.wma").ID+"?as=mp3", tok, ""); len(b) < 10000 {
		t.Errorf("mp3: %d bytes", len(b))
	}
	if p := c.probe(context.Background(), find("trick.avi")); p.Duration != 0 || p.Video != "" {
		t.Errorf("a disguised playlist was opened: %+v", p)
	}
	c.stop()
}

// ---- Details ----

func TestDetails(t *testing.T) {
	t.Parallel()
	pixel := "GIF89a\x01\x00\x01\x00\x00\x00\x00;"
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		say := func(s string) { io.WriteString(w, strings.ReplaceAll(s, "HOST", srv.URL)) }
		switch {
		case r.URL.Path == "/wiki" && strings.HasPrefix(q.Get("gsrsearch"), "Charade"):
			say(`{"query":{"pages":[
				{"pageid":9,"index":1,"title":"Charade (2002 film)","description":"2002 film"},
				{"pageid":7,"index":2,"title":"Charade (1963 film)","description":"1963 film by Stanley Donen","extract":"A thriller.\nMore.","thumbnail":{"source":"HOST/covers/x.jpg"}}]}}`)
		case r.URL.Path == "/wiki" && strings.HasPrefix(q.Get("gsrsearch"), "Our Boat"):
			say(`{"query":{"pages":[{"pageid":1,"index":1,"title":"Boat","description":"Vehicle"}]}}`)
		case r.URL.Path == "/tv/search/shows":
			say(`[{"show":{"id":5,"name":"The Lucy Show","premiered":"1962-10-01"}}]`)
		case r.URL.Path == "/tv/shows/5":
			say(`{"id":5,"name":"The Lucy Show","premiered":"1962-10-01","summary":"<p>A <b>sitcom</b> &amp; more</p>","_embedded":{"episodes":[{"name":"Lucy Digs Up a Date","season":1,"number":2,"summary":"<p>x</p>"}]}}`)
		case r.URL.Path == "/lyrics/get":
			say(`{"syncedLyrics":"[00:01.00]La","plainLyrics":"La"}`)
		case strings.HasPrefix(r.URL.Path, "/covers"):
			say(pixel)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	d := newDetails(t.TempDir())
	d.web.wiki, d.web.tvmaze, d.web.musicbrainz, d.web.covers, d.web.lyrics = srv.URL+"/wiki", srv.URL+"/tv", srv.URL+"/mb", srv.URL+"/covers", srv.URL+"/lyrics"
	items := []Item{
		{Type: "movie", Title: "Charade", Year: 1963, Work: "movie:charade|1963"},
		{Type: "movie", Title: "Our Boat", Year: 2020, Work: "movie:ourboat|2020"},
		{Type: "episode", Show: "Lucy Show", Work: "show:lucyshow"},
	}
	d.fill(context.Background(), items, func() bool { return true })
	all := d.all()
	if m := all["movie:charade|1963"]; m.Year != 1963 || m.Overview != "A thriller." || m.Title != "Charade" {
		t.Errorf("movie: %+v", m)
	}
	if _, ok := all["movie:ourboat|2020"]; ok {
		t.Error("a home video was given someone else's details")
	}
	if s := all["show:lucyshow"]; s.Overview != "A sitcom & more" || s.Episodes["1-2"].Title != "Lucy Digs Up a Date" {
		t.Errorf("show: %+v", s)
	}
	if b, _ := os.ReadFile(d.picturePath("movie:charade|1963")); string(b) != pixel || all["movie:charade|1963"].Image == "" {
		t.Error("the poster was not kept")
	}
	if s := d.lyrics(context.Background(), Item{ID: "x", Artist: "A", Title: "B"}); s != "[00:01.00]La" {
		t.Errorf("lyrics: %q", s)
	}
	again := newDetails(d.dir)
	if len(again.all()) != 2 {
		t.Error("details were not saved")
	}
}

// ---- TVs ----

func TestDLNA(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.itemID()
	var mu sync.Mutex
	calls, media := []string{}, ""
	tv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		if q.URL.Path == "/about.xml" {
			io.WriteString(w, `<root xmlns="urn:schemas-upnp-org:device-1-0"><device><friendlyName>Den TV</friendlyName><UDN>uuid:1</UDN><serviceList><service><serviceType>urn:schemas-upnp-org:service:AVTransport:1</serviceType><controlURL>/control</controlURL></service></serviceList></device></root>`)
			return
		}
		b, _ := io.ReadAll(q.Body)
		mu.Lock()
		defer mu.Unlock()
		_, action, _ := strings.Cut(strings.Trim(q.Header.Get("SOAPAction"), `"`), "#")
		calls = append(calls, action)
		switch action {
		case "SetAVTransportURI":
			media = between(string(b), "CurrentURI")
		case "GetTransportInfo":
			io.WriteString(w, "<CurrentTransportState>PLAYING</CurrentTransportState>")
		case "GetPositionInfo":
			io.WriteString(w, "<TrackDuration>1:00:05</TrackDuration><RelTime>0:01:10</RelTime>")
		}
	}))
	defer tv.Close()
	found, err := describeRenderer(context.Background(), tv.URL+"/about.xml")
	if err != nil || found.Name != "Den TV" {
		t.Fatalf("%+v %v", found, err)
	}
	r.app.tvs.known[found.ID] = found
	tok, _ := r.app.store.addDevice("phone", roleViewer)
	r.want(204, "POST", "/api/tv/play", tok, `{"tv":"`+found.ID+`","id":"`+id+`"}`)
	if s := r.want(200, "GET", "/api/tv", tok, ""); !strings.Contains(s, `"position":70`) || !strings.Contains(s, `"duration":3605`) {
		t.Errorf("status: %s", s)
	}
	// The TV has no sign-in, so its address alone must open the file, and only until it stops.
	_, path, _ := strings.Cut(media, "/tv/")
	if b := r.want(200, "GET", "/tv/"+path, "", ""); b != "0123456789" {
		t.Errorf("file: %q", b)
	}
	r.want(204, "POST", "/api/tv/control", tok, `{"tv":"`+found.ID+`","action":"seek","position":3725}`)
	r.want(204, "POST", "/api/tv/control", tok, `{"tv":"`+found.ID+`","action":"stop"}`)
	r.want(404, "GET", "/tv/"+path, "", "")
	r.want(404, "GET", "/tv/made-up/file.mp4", "", "")
	mu.Lock()
	defer mu.Unlock()
	if s := strings.Join(calls, " "); s != "SetAVTransportURI Play GetTransportInfo GetPositionInfo Seek Stop" {
		t.Errorf("calls: %s", s)
	}
}

func TestChromecast(t *testing.T) {
	t.Parallel()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	der, _ := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan map[string]any, 20)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		r := bufio.NewReader(conn)
		answer := func(space, body string) { conn.Write(castMessage{"app-1", "sender-0", space, body}.encode()) }
		answer(castHeartbeat, `{"type":"PING"}`)
		for {
			m, err := readCast(r)
			if err != nil {
				return
			}
			var b map[string]any
			json.Unmarshal([]byte(m.body), &b)
			got <- b
			switch b["type"] {
			case "LAUNCH":
				answer(castReceiver, `{"type":"RECEIVER_STATUS","status":{"applications":[{"appId":"CC1AD845","sessionId":"s","transportId":"app-1"}]}}`)
			case "LOAD":
				answer(castMedia, `{"type":"MEDIA_STATUS","status":[{"mediaSessionId":3,"playerState":"PLAYING","currentTime":12,"media":{"duration":90}}]}`)
			}
		}
	}()
	c, err := dialCast(ln.Addr().(*net.TCPAddr).String())
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	if err := c.play(tvMedia{url: "http://h/tv/x/index.m3u8", mime: "application/x-mpegURL", title: "Test", at: 12, video: true}); err != nil {
		t.Fatal(err)
	}
	if s, err := c.status(); err != nil || s.State != "playing" || s.Position < 12 || s.Duration != 90 {
		t.Errorf("status: %+v %v", s, err)
	}
	c.do("pause", 0)
	seen := map[string]bool{}
	for end := time.After(5 * time.Second); !seen["PAUSE"]; {
		select {
		case b := <-got:
			seen[b["type"].(string)] = true
			if b["type"] == "PAUSE" && b["mediaSessionId"] != 3.0 {
				t.Errorf("pause: %v", b)
			}
		case <-end:
			t.Fatal("no pause arrived")
		}
	}
	for _, want := range []string{"CONNECT", "PONG", "LAUNCH", "LOAD"} {
		if !seen[want] {
			t.Errorf("never sent %s", want)
		}
	}
}
