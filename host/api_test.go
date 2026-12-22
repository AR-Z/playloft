package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type rig struct {
	t   *testing.T
	app *App
	srv *httptest.Server
}

func newRig(t *testing.T) *rig {
	media := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(media, name)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("Trips/01_Sea.mp4", "0123456789")
	write("Trips/01_Sea.srt", "1\n00:00:01,500 --> 00:00:02,000\nHello, sea\n")
	write("notes.txt", "private")
	store, err := openStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	store.update(func(c *Config) { c.Folders = []string{media} })
	a := &App{store: store, lib: newLibrary(store), codes: &Codes{m: map[string]codeGrant{}},
		limiter: &Limiter{m: map[string][]time.Time{}}, net: &Discovery{}, control: "secret",
		conv: newConverter(store.dir), details: newDetails(store.dir), tvs: newTVs()}
	store.update(func(c *Config) { c.NoLookup = true }) // tests stay off the network
	a.lib.scan()
	r := &rig{t, a, httptest.NewServer(a.handler())}
	t.Cleanup(r.srv.Close)
	return r
}

func (r *rig) do(method, path, token, body string, head ...string) (*http.Response, string) {
	r.t.Helper()
	req, _ := http.NewRequest(method, r.srv.URL+path, strings.NewReader(body))
	if token != "" {
		req.AddCookie(&http.Cookie{Name: cookieName, Value: token})
	}
	for i := 0; i+1 < len(head); i += 2 {
		req.Header.Set(head[i], head[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func (r *rig) want(status int, method, path, token, body string, head ...string) string {
	r.t.Helper()
	res, b := r.do(method, path, token, body, head...)
	if res.StatusCode != status {
		r.t.Errorf("%s %s: got %d, want %d (%s)", method, path, res.StatusCode, status, b)
	}
	return b
}

func (r *rig) itemID() string {
	items, _, _, _ := r.app.lib.snapshot()
	if len(items) != 1 {
		r.t.Fatalf("got %d items, want only the video", len(items))
	}
	return items[0].ID
}

func TestSignedOutSeesNothing(t *testing.T) {
	r := newRig(t)
	id := r.itemID()
	for _, p := range []string{"/library", "/stream/" + id, "/art/" + id, "/subtitles/" + id, "/lyrics/" + id, "/settings", "/browse", "/peers"} {
		r.want(401, "GET", "/api"+p, "", "")
		r.want(401, "GET", "/api"+p, "made-up", "")
	}
	r.want(403, "POST", "/api/local/launch", "", "")
	r.want(200, "GET", "/", "", "")
	r.want(404, "GET", "/api/nope", "", "")
}

func TestViewerCanPlayButNotManage(t *testing.T) {
	r := newRig(t)
	viewer, _ := r.app.store.addDevice("phone", roleViewer)
	owner, _ := r.app.store.addDevice("pc", roleOwner)
	r.want(200, "GET", "/api/library", viewer, "")
	for _, c := range [][2]string{{"GET", "/settings"}, {"GET", "/browse"}, {"POST", "/pair"}, {"POST", "/folders"}, {"DELETE", "/folders"}, {"PUT", "/password"}} {
		r.want(403, c[0], "/api"+c[1], viewer, "{}")
	}
	r.want(200, "GET", "/api/settings", owner, "")
	r.want(200, "POST", "/api/pair", owner, "")
	r.want(403, "POST", "/api/pair", owner, "", "Origin", "http://evil.example")
}

func TestStreaming(t *testing.T) {
	r := newRig(t)
	tok, _ := r.app.store.addDevice("phone", roleViewer)
	id := r.itemID()
	res, b := r.do("GET", "/api/stream/"+id, tok, "", "Range", "bytes=2-5")
	if res.StatusCode != 206 || b != "2345" || res.Header.Get("Content-Range") != "bytes 2-5/10" || res.Header.Get("Content-Type") != "video/mp4" {
		t.Errorf("range: %d %q %v", res.StatusCode, b, res.Header)
	}
	r.want(404, "GET", "/api/stream/..%2f..%2fnotes.txt", tok, "")
	if vtt := r.want(200, "GET", "/api/subtitles/"+id, tok, ""); !strings.HasPrefix(vtt, "WEBVTT\n\n") || !strings.Contains(vtt, "00:00:01.500") || !strings.Contains(vtt, "Hello, sea") {
		t.Errorf("subtitles: %q", vtt)
	}
	r.want(204, "PUT", "/api/progress/"+id, tok, `{"position":4,"duration":10}`)
	if r.app.store.person("home").Progress[id].Position != 4 {
		t.Error("progress was not kept")
	}
	r.want(400, "PUT", "/api/art/"+id, tok, "<script>")
}

func TestCodesWorkOnceAndExpire(t *testing.T) {
	r := newRig(t)
	code, _ := r.app.codes.issue(roleViewer, 8, time.Minute)
	typed := strings.ToLower(code[:4] + "-" + code[4:])
	r.want(204, "POST", "/api/login", "", `{"code":"`+typed+`","device":"phone"}`)
	r.want(401, "POST", "/api/login", "", `{"code":"`+code+`"}`)
	old, _ := r.app.codes.issue(roleViewer, 8, -time.Second)
	r.want(401, "POST", "/api/login", "", `{"code":"`+old+`"}`)
}

func TestPasswordAndGuessing(t *testing.T) {
	r := newRig(t)
	r.want(401, "POST", "/api/login", "", `{"password":""}`) // none set must never match
	r.app.store.setPassword("correct horse")
	r.want(204, "POST", "/api/login", "", `{"password":"correct horse"}`)
	for range maxFailures {
		r.do("POST", "/api/login", "", `{"code":"WRONG"}`)
	}
	r.want(429, "POST", "/api/login", "", `{"password":"correct horse"}`)
}

func TestRemovedDeviceLosesAccess(t *testing.T) {
	r := newRig(t)
	tok, _ := r.app.store.addDevice("phone", roleViewer)
	d, _ := r.app.store.findDevice(tok)
	r.app.store.removeDevice(d.ID)
	r.want(401, "GET", "/api/library", tok, "")
}

func TestSettingsSurviveRestart(t *testing.T) {
	r := newRig(t)
	tok, _ := r.app.store.addDevice("phone", roleViewer)
	again, err := openStore(r.app.store.dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := again.findDevice(tok); !ok {
		t.Error("device was forgotten")
	}
}
