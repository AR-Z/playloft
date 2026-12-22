package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestManifestLinks(t *testing.T) {
	for in, want := range map[string]string{
		"stremio://a.example/x/manifest.json":          "https://a.example/x/manifest.json",
		" https://a.example/manifest.json ":            "https://a.example/manifest.json",
		"https://a.example/k%3D1/configure":            "https://a.example/k%3D1/manifest.json",
		"a.example/":                                   "https://a.example/manifest.json",
		"http://192.168.1.4:7000/manifest.json?k=a%2F": "http://192.168.1.4:7000/manifest.json?k=a%2F",
	} {
		if got, err := manifestURL(in); err != nil || got != want {
			t.Errorf("%q became %q, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "file:///etc/passwd", "javascript://x"} {
		if got, err := manifestURL(in); err == nil {
			t.Errorf("%q was accepted as %q", in, got)
		}
	}
}

func TestAddons(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.app.addons = newAddons(r.app.store, 1)
	owner, _ := r.app.store.addDevice("pc", roleOwner)
	phone, _ := r.app.store.addDevice("phone", roleViewer)

	asked := []string{}
	var fake *httptest.Server
	fake = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, q *http.Request) {
		asked = append(asked, q.URL.EscapedPath())
		say := func(s string) { fmt.Fprint(w, strings.ReplaceAll(s, "HERE", fake.URL)) }
		switch q.URL.EscapedPath() {
		case "/s3cret/manifest.json":
			say(`{"id":"t.fake","name":"Fake","version":"1.0.0","types":["movie","series"],"resources":["catalog",{"name":"stream","types":["series"],"idPrefixes":["tt"]}],"catalogs":[{"type":"movie","id":"top"}],"behaviorHints":{"configurable":true}}`)
		case "/setup/manifest.json":
			say(`{"id":"t.setup","name":"Setup","resources":["stream"],"behaviorHints":{"configurationRequired":true}}`)
		case "/page/manifest.json":
			say(`<html>`)
		case "/s3cret/catalog/movie/top/genre=Sci-Fi%20%26%20Fun&skip=100.json":
			say(`{"metas":[{"id":"tt1","type":"movie","name":"One","poster":"HERE/p.svg","releaseInfo":1999},{"name":"no id"},"junk"]}`)
		case "/s3cret/stream/series/tt9%3A1%3A2.json":
			say(`{"streams":[
				{"url":"HERE/v.mp4","name":"Direct","behaviorHints":{"bingeGroup":"g","proxyHeaders":{"request":{"X-Key":"k","Host":"evil"}}}},
				{"url":"HERE/live.m3u8","title":"HLS"},{"infoHash":"abc"},{"ytId":"a b"},{"externalUrl":"javascript:alert(1)"},{"url":"file:///etc/passwd"},{"url":"HERE/page"}]}`)
		case "/v.mp4":
			if q.Header.Get("X-Key") != "k" {
				w.WriteHeader(403)
				return
			}
			w.Header().Set("Content-Type", "video/mp4")
			http.ServeContent(w, q, "", time.Time{}, strings.NewReader("0123456789"))
		case "/live.m3u8":
			w.Header().Set("Content-Type", "application/x-mpegURL")
			say("#EXTM3U\n#EXT-X-KEY:METHOD=AES-128,URI=\"key?a=1\"\n#EXTINF:4,\nsub/1.ts\n#EXTINF:4,\nHERE/2.ts\n")
		case "/sub/1.ts", "/page":
			w.Header().Set("Content-Type", "text/html")
			say("<script>alert(1)</script>")
		case "/p.svg":
			w.Header().Set("Content-Type", "image/svg+xml")
			say("<svg/>")
		default:
			http.NotFound(w, q)
		}
	}))
	defer fake.Close()

	add := func(path string) string { return `{"url":"` + fake.URL + path + `"}` }
	r.want(403, "POST", "/api/addons", phone, add("/s3cret/manifest.json"))
	r.want(502, "POST", "/api/addons", owner, add("/page/manifest.json"))
	if b := r.want(400, "POST", "/api/addons", owner, add("/setup/manifest.json")); !strings.Contains(b, "/setup/configure") {
		t.Errorf("no way to set up: %s", b)
	}
	r.want(204, "POST", "/api/addons", owner, add("/s3cret/manifest.json"))
	r.want(204, "POST", "/api/addons", owner, add("/s3cret/manifest.json")) // again: replaces itself

	var list []struct{ ID, Configure string }
	json.Unmarshal([]byte(r.want(200, "GET", "/api/addons", owner, "")), &list)
	if len(list) != 1 || list[0].Configure != fake.URL+"/s3cret/configure" {
		t.Fatalf("installed: %+v", list)
	}
	if b := r.want(200, "GET", "/api/addons", phone, ""); strings.Contains(b, "s3cret") {
		t.Errorf("a viewer sees the plugin's private link: %s", b)
	}
	r.want(401, "GET", "/api/addons", "", "")

	ask := "/api/addons/ask/" + list[0].ID
	b := r.want(200, "GET", ask+"/catalog?type=movie&id=top&genre=Sci-Fi+%26+Fun&skip=100", phone, "")
	if !strings.Contains(b, `"year":"1999"`) || strings.Count(b, `"id"`) != 1 || strings.Contains(b, `"poster":"http`) {
		t.Errorf("catalog: %s (asked %v)", b, asked)
	}
	var streams []struct{ Kind, ID, URL, Group string }
	b = r.want(200, "GET", ask+"/stream?type=series&id=tt9:1:2", phone, "")
	json.Unmarshal([]byte(b), &streams)
	kinds := ""
	for _, s := range streams {
		kinds += s.Kind + " "
	}
	if kinds != "play play torrent youtube play " || strings.Contains(b, fake.URL) || streams[0].Group != "g" {
		t.Fatalf("streams: %s", b)
	}

	// A plain file: headers go along, ranges work, and nothing counts as a page of this host.
	if b := r.want(200, "GET", "/api/addons/source/"+streams[0].ID, phone, ""); !strings.Contains(b, `"format":"MP4"`) {
		t.Errorf("source: %s", b)
	}
	if b := r.want(206, "GET", "/api/stream/"+streams[0].ID, phone, "", "Range", "bytes=2-4"); b != "234" {
		t.Errorf("range: %q", b)
	}
	r.want(502, "GET", "/api/addons/source/"+streams[4].ID, phone, "")
	res, _ := r.do("GET", "/api/stream/"+streams[4].ID, phone, "")
	if ct := res.Header.Get("Content-Type"); ct != "application/octet-stream" || !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Errorf("a page came through as %s", ct)
	}
	r.want(401, "GET", "/api/stream/"+streams[0].ID, "", "")

	// HLS: every address inside leads through the host.
	hls := "/api/addons/hls/" + streams[1].ID
	b = r.want(200, "GET", hls+"/0", phone, "")
	if strings.Contains(b, fake.URL) || !strings.Contains(b, `URI="`+hls+`/1"`) || !strings.Contains(b, "\n"+hls+"/2\n") {
		t.Errorf("playlist: %s", b)
	}
	res, _ = r.do("GET", hls+"/2", phone, "")
	if ct := res.Header.Get("Content-Type"); ct != "application/octet-stream" {
		t.Errorf("a piece came through as %s", ct)
	}
	r.want(404, "GET", hls+"/99", phone, "")

	// ffmpeg's private way in needs the secret.
	r.want(404, "GET", "/feed/guess/"+streams[0].ID+"/video.mp4", phone, "")
	r.want(200, "GET", "/feed/"+r.app.addons.secret+"/"+streams[0].ID+"/video.mp4", "", "")

	// An add-on from the internet cannot point this host at the home network.
	far := Addon{ID: "far", URL: "https://a.example/manifest.json"}
	id := r.app.addons.register(far, fake.URL+"/v.mp4", "", map[string]string{"X-Key": "k"})
	if b := r.want(502, "GET", "/api/addons/source/"+id, phone, ""); !strings.Contains(b, "private network") {
		t.Errorf("reached home: %s", b)
	}
	r.want(502, "GET", "/api/stream/"+id, phone, "")
	r.want(404, "GET", "/api/addons/picture?a=far&u="+fake.URL+"/p.svg", phone, "")
	r.want(200, "GET", "/api/addons/picture?a="+list[0].ID+"&u="+fake.URL+"/p.svg", phone, "")
	for _, a := range []string{"127.0.0.1:80", "10.0.0.1:80", "192.168.1.1:80", "169.254.169.254:80", "[::1]:80", "[fd00::1]:80", "[::ffff:10.0.0.1]:80", "100.64.0.1:80", "0.0.0.0:80"} {
		if publicOnly("tcp", a, nil) == nil {
			t.Errorf("%s counts as public", a)
		}
	}
	if err := publicOnly("tcp", "1.1.1.1:443", nil); err != nil {
		t.Error(err)
	}

	// Places in plugin videos.
	r.want(204, "PUT", "/api/progress/x:series:tt9%3A1%3A2", phone, `{"position":20,"duration":90,"remote":{"type":"series","id":"tt9","video":"tt9:1:2","title":"Two","poster":"https://evil"}}`)
	r.want(400, "PUT", "/api/progress/x:series:other", phone, `{"position":20,"duration":90,"remote":{"type":"series","id":"tt9","video":"tt9:1:2","title":"Two"}}`)
	if b := r.want(200, "GET", "/api/library", phone, ""); !strings.Contains(b, `"x:series:tt9:1:2"`) || strings.Contains(b, "https://evil") {
		t.Errorf("progress: %s", b)
	}

	r.want(403, "DELETE", "/api/addons/"+list[0].ID, phone, "")
	r.want(204, "DELETE", "/api/addons/"+list[0].ID, owner, "")
	r.want(404, "GET", ask+"/catalog?type=movie&id=top", phone, "")
}
