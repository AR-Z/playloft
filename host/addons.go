package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Addons speaks the Stremio add-on protocol: small web services that answer with
// catalogs, details, streams and subtitles as JSON. The host asks them on behalf of
// the devices, because an add-on's address often holds its owner's keys.
type Addons struct {
	store  *Store
	port   int
	secret string // only ffmpeg on this computer is told this

	pictures pictureCache

	mu      sync.Mutex
	answers map[string]answer
	sources map[string]*source
}

// Addon is one installed add-on.
type Addon struct {
	ID       string          `json:"id"`
	URL      string          `json:"url"` // of its manifest
	Local    bool            `json:"local"`
	Manifest json.RawMessage `json:"manifest"`
}

type answer struct {
	body []byte
	at   time.Time
}

// source is a stream that an add-on offered. Devices know it by its ID only.
type source struct {
	item    Item
	address string
	client  *http.Client
	headers map[string]string
	used    time.Time

	mu    sync.Mutex
	parts map[int]string // addresses inside an HLS stream, by number; 0 is the stream itself
	known map[string]int
	next  int
}

func newAddons(store *Store, port int) *Addons {
	return &Addons{store: store, port: port, secret: rand.Text(), answers: map[string]answer{}, sources: map[string]*source{}}
}

// ---- Asking the outside world ----

var errPrivate = errors.New("that address is inside a private network")

var sharedNet = netip.MustParsePrefix("100.64.0.0/10")

func publicOnly(_, address string, _ syscall.RawConn) error {
	ap, err := netip.ParseAddrPort(address)
	if err != nil {
		return err
	}
	ip := ap.Addr().Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || sharedNet.Contains(ip) {
		return errPrivate
	}
	return nil
}

func webClient(control func(string, string, syscall.RawConn) error) *http.Client {
	d := &net.Dialer{Timeout: 10 * time.Second, Control: control}
	return &http.Client{
		Transport: &http.Transport{DialContext: d.DialContext, TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 25 * time.Second, IdleConnTimeout: time.Minute, MaxIdleConnsPerHost: 8, ForceAttemptHTTP2: true},
	}
}

// An add-on from the internet must not steer this host at devices in the home, so its
// links only reach public addresses. One that itself runs at home may link to the home.
var (
	publicClient = webClient(publicOnly)
	homeClient   = webClient(nil)
)

func (x Addon) client() *http.Client {
	if x.Local {
		return homeClient
	}
	return publicClient
}

func webRequest(ctx context.Context, address string, headers map[string]string) (*http.Request, error) {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, errors.New("not a web address")
	}
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Playloft/1.0")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	return req, nil
}

func fetchSmall(ctx context.Context, c *http.Client, address string, limit int64) ([]byte, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	req, err := webRequest(ctx, address, nil)
	if err != nil {
		return nil, "", err
	}
	res, err := c.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, "", fmt.Errorf("it answered %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("the answer is too large")
	}
	return b, res.Header.Get("Content-Type"), err
}

// reason leaves the address out, because it may hold keys.
func reason(err error) string {
	var u *url.Error
	if errors.As(err, &u) {
		err = u.Err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "it took too long"
	}
	return err.Error()
}

// ---- Installing ----

type manifest struct {
	ID, Name, Version, Description, Logo string
	Types                                []string
	IDPrefixes                           []string `json:"idPrefixes"`
	Resources                            []json.RawMessage
	Catalogs                             json.RawMessage
	BehaviorHints                        struct{ Adult, Configurable, ConfigurationRequired bool }
}

func manifestURL(s string) (string, error) {
	s = strings.TrimSpace(s)
	if rest, ok := strings.CutPrefix(s, "stremio://"); ok {
		s = "https://" + rest
	} else if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", errors.New("Enter the plugin's full link. It usually ends in manifest.json.")
	}
	s, query, has := strings.Cut(s, "?")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/"), "/configure")
	if !strings.HasSuffix(s, "/manifest.json") {
		s += "/manifest.json"
	}
	if has {
		s += "?" + query
	}
	return s, nil
}

func readManifest(ctx context.Context, x *Addon) (manifest, error) {
	var m manifest
	b, _, err := fetchSmall(ctx, publicClient, x.URL, 2<<20)
	if errors.Is(err, errPrivate) {
		x.Local = true
		b, _, err = fetchSmall(ctx, homeClient, x.URL, 2<<20)
	}
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(b, &m); err != nil || m.ID == "" || m.Name == "" || len(m.Resources) == 0 {
		return m, errors.New("there is no Stremio plugin at that link")
	}
	x.Manifest = b
	return m, nil
}

func (a *App) addAddon(w http.ResponseWriter, r *http.Request) {
	var in struct{ URL string }
	if !receive(w, r, &in) {
		return
	}
	address, err := manifestURL(in.URL)
	if err != nil {
		fail(w, http.StatusBadRequest, err.Error())
		return
	}
	x := Addon{ID: rand.Text()[:10], URL: address}
	m, err := readManifest(r.Context(), &x)
	if err != nil {
		fail(w, http.StatusBadGateway, "Could not add this plugin: "+reason(err)+".")
		return
	}
	if m.BehaviorHints.ConfigurationRequired {
		fail(w, http.StatusBadRequest, "This plugin has to be set up first. Open "+configureURL(address)+" in a browser, then paste the link that it gives you.")
		return
	}
	full := false
	err = a.store.update(func(c *Config) {
		// The same plugin again, perhaps with other settings, takes the place of the old one.
		for i, old := range c.Addons {
			var o manifest
			if json.Unmarshal(old.Manifest, &o) == nil && o.ID == m.ID {
				x.ID = old.ID
				c.Addons = slices.Clone(c.Addons)
				c.Addons[i] = x
				return
			}
		}
		if full = len(c.Addons) >= 50; !full {
			c.Addons = append(c.Addons, x)
		}
	})
	if full {
		fail(w, http.StatusBadRequest, "This host already has 50 plugins. Remove one first.")
		return
	}
	a.saved(w, err)
}

func (a *App) removeAddon(w http.ResponseWriter, r *http.Request) {
	a.saved(w, a.store.update(func(c *Config) {
		c.Addons = slices.DeleteFunc(slices.Clone(c.Addons), func(x Addon) bool { return x.ID == r.PathValue("id") })
	}))
}

func configureURL(manifest string) string {
	s, _, _ := strings.Cut(manifest, "?")
	return strings.TrimSuffix(s, "/manifest.json") + "/configure"
}

func (a *App) listAddons(w http.ResponseWriter, r *http.Request) {
	out := []map[string]any{}
	for _, x := range a.store.config().Addons {
		var m manifest
		if json.Unmarshal(x.Manifest, &m) != nil {
			continue
		}
		if len(m.Catalogs) == 0 {
			m.Catalogs = json.RawMessage("[]")
		}
		e := map[string]any{
			"id": x.ID, "name": clip(m.Name, 80, "Plugin"), "version": m.Version, "description": clip(m.Description, 400, ""), "logo": x.picture(m.Logo),
			"types": orEmpty(m.Types), "idPrefixes": orEmpty(m.IDPrefixes), "resources": m.Resources, "catalogs": m.Catalogs, "adult": m.BehaviorHints.Adult,
		}
		if deviceOf(r).Role == roleOwner && m.BehaviorHints.Configurable {
			e["configure"] = configureURL(x.URL)
		}
		out = append(out, e)
	}
	sendPacked(w, r, out)
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// keepFresh reads the manifests again, since add-ons gain catalogs over time.
func (x *Addons) keepFresh() {
	for {
		for _, old := range x.store.config().Addons {
			now := old
			if _, err := readManifest(context.Background(), &now); err != nil {
				log.Printf("plugin %s did not answer: %s", old.ID, reason(err))
				continue
			}
			x.store.update(func(c *Config) {
				c.Addons = slices.Clone(c.Addons)
				for i := range c.Addons {
					if c.Addons[i].ID == old.ID && c.Addons[i].URL == old.URL {
						c.Addons[i].Manifest = now.Manifest
					}
				}
			})
		}
		time.Sleep(24 * time.Hour)
	}
}

// ---- Catalogs, details, streams and subtitles ----

// component escapes like JavaScript's encodeURIComponent, which add-ons expect.
func component(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

func (x *Addons) ask(ctx context.Context, ad Addon, resource, kind, id string, extra url.Values) (map[string]any, error) {
	base, query, has := strings.Cut(ad.URL, "?")
	address := strings.TrimSuffix(base, "/manifest.json") + "/" + resource + "/" + component(kind) + "/" + component(id)
	more := []string{}
	for _, k := range []string{"genre", "search", "skip"} {
		if v := extra.Get(k); v != "" {
			more = append(more, k+"="+component(v))
		}
	}
	if len(more) > 0 {
		address += "/" + strings.Join(more, "&")
	}
	address += ".json"
	if has {
		address += "?" + query
	}
	x.mu.Lock()
	got, ok := x.answers[address]
	x.mu.Unlock()
	if !ok || time.Since(got.at) > 10*time.Minute {
		b, _, err := fetchSmall(ctx, ad.client(), address, 16<<20)
		if err != nil {
			return nil, err
		}
		got = answer{b, time.Now()}
	}
	var v map[string]any
	if err := json.Unmarshal(got.body, &v); err != nil {
		return nil, errors.New("its answer makes no sense")
	}
	x.mu.Lock()
	if len(x.answers) > 150 {
		clear(x.answers)
	}
	x.answers[address] = got
	x.mu.Unlock()
	return v, nil
}

func (a *App) askAddon(w http.ResponseWriter, r *http.Request) {
	i := slices.IndexFunc(a.store.config().Addons, func(x Addon) bool { return x.ID == r.PathValue("id") })
	if i < 0 {
		fail(w, http.StatusNotFound, "That plugin was removed.")
		return
	}
	ad := a.store.config().Addons[i]
	resource, q := r.PathValue("resource"), r.URL.Query()
	if !slices.Contains([]string{"catalog", "meta", "stream", "subtitles"}, resource) || q.Get("type") == "" || q.Get("id") == "" {
		fail(w, http.StatusNotFound, "Not found.")
		return
	}
	v, err := a.addons.ask(r.Context(), ad, resource, q.Get("type"), q.Get("id"), q)
	if err != nil {
		if r.Context().Err() == nil {
			fail(w, http.StatusBadGateway, "The plugin did not answer: "+reason(err)+".")
		}
		return
	}
	switch resource {
	case "catalog":
		out := []map[string]any{}
		for _, m := range objects(v["metas"]) {
			if p := ad.preview(m); p != nil {
				out = append(out, p)
			}
		}
		sendPacked(w, r, out)
	case "meta":
		m, _ := v["meta"].(map[string]any)
		out := ad.preview(m)
		if out == nil {
			fail(w, http.StatusNotFound, "The plugin knows nothing about this title.")
			return
		}
		sendPacked(w, r, a.addons.full(ad, m, out))
	case "stream":
		send(w, a.addons.streams(ad, objects(v["streams"])))
	case "subtitles":
		send(w, a.addons.subtitles(ad, objects(v["subtitles"])))
	}
}

// Add-ons are loose with types: years come as text or numbers, and lists as one text.

func str(v any) string {
	switch v := v.(type) {
	case string:
		return strings.TrimSpace(v)
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

func number(v any) int {
	n, _ := strconv.Atoi(str(v))
	return n
}

func texts(v any) []string {
	out := []string{}
	if l, ok := v.([]any); ok {
		for _, e := range l {
			if s := str(e); s != "" && len(out) < 12 {
				out = append(out, s)
			}
		}
	} else if s := str(v); s != "" {
		out = append(out, s)
	}
	return out
}

func objects(v any) []map[string]any {
	l, _ := v.([]any)
	out := []map[string]any{}
	for _, e := range l {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

func object(v any) map[string]any {
	m, _ := v.(map[string]any)
	return m
}

func first(values ...any) string {
	for _, v := range values {
		if s := str(v); s != "" {
			return s
		}
	}
	return ""
}

func (x Addon) picture(address string) string {
	if !strings.HasPrefix(address, "http://") && !strings.HasPrefix(address, "https://") {
		return ""
	}
	return "/api/addons/picture?a=" + x.ID + "&u=" + url.QueryEscape(address)
}

func (x Addon) preview(m map[string]any) map[string]any {
	if str(m["id"]) == "" || str(m["name"]) == "" {
		return nil
	}
	return map[string]any{
		"id": str(m["id"]), "type": str(m["type"]), "name": clip(str(m["name"]), 300, ""), "poster": x.picture(str(m["poster"])),
		"shape": str(m["posterShape"]), "year": first(m["releaseInfo"], m["year"]), "overview": clip(str(m["description"]), 4000, ""),
	}
}

func (x *Addons) full(ad Addon, m, out map[string]any) map[string]any {
	genres := texts(m["genres"])
	if len(genres) == 0 {
		genres = texts(m["genre"])
	}
	out["background"], out["runtime"], out["genres"] = ad.picture(str(m["background"])), str(m["runtime"]), genres
	out["cast"], out["director"], out["rating"] = texts(m["cast"]), texts(m["director"]), str(m["imdbRating"])
	out["video"] = str(object(m["behaviorHints"])["defaultVideoId"])
	videos := []map[string]any{}
	for _, v := range objects(m["videos"]) {
		if str(v["id"]) == "" || len(videos) >= 5000 {
			continue
		}
		e := map[string]any{
			"id": str(v["id"]), "title": first(v["title"], v["name"]), "season": number(v["season"]), "episode": max(number(v["episode"]), number(v["number"])),
			"released": first(v["released"], v["firstAired"]), "overview": clip(first(v["overview"], v["description"]), 2000, ""), "thumbnail": ad.picture(str(v["thumbnail"])),
		}
		if s := objects(v["streams"]); len(s) > 0 {
			e["streams"] = x.streams(ad, s)
		}
		videos = append(videos, e)
	}
	out["videos"] = videos
	return out
}

func isWeb(s string) bool { return strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") }

func (x *Addons) streams(ad Addon, list []map[string]any) []map[string]any {
	out := []map[string]any{}
	for _, s := range list {
		hints := object(s["behaviorHints"])
		e := map[string]any{
			"name": clip(str(s["name"]), 200, ""), "title": clip(first(s["description"], s["title"]), 1000, ""),
			"group": str(hints["bingeGroup"]), "size": hints["videoSize"],
		}
		address := str(s["url"])
		switch {
		case isWeb(address):
			headers := map[string]string{}
			for k, v := range object(object(hints["proxyHeaders"])["request"]) {
				switch http.CanonicalHeaderKey(k) {
				case "Host", "Connection", "Content-Length", "Transfer-Encoding", "Range", "Upgrade", "Accept-Encoding":
				default:
					headers[k] = str(v)
				}
			}
			e["kind"], e["id"] = "play", x.register(ad, address, str(hints["filename"]), headers)
			if subs := objects(s["subtitles"]); len(subs) > 0 {
				e["subtitles"] = x.subtitles(ad, subs)
			}
		case str(s["ytId"]) != "":
			e["kind"], e["url"] = "youtube", "https://www.youtube.com/watch?v="+url.QueryEscape(str(s["ytId"]))
		case isWeb(str(s["externalUrl"])):
			e["kind"], e["url"] = "web", str(s["externalUrl"])
		case str(s["infoHash"]) != "" || strings.HasPrefix(address, "magnet:"):
			e["kind"] = "torrent"
		default:
			continue
		}
		out = append(out, e)
	}
	return out
}

func (x *Addons) subtitles(ad Addon, list []map[string]any) []map[string]any {
	out := []map[string]any{}
	each := map[string]int{}
	for _, s := range list {
		lang := strings.ToLower(str(s["lang"]))
		if !isWeb(str(s["url"])) || each[lang] >= 3 { // some offer hundreds for one language
			continue
		}
		each[lang]++
		out = append(out, map[string]any{"id": x.register(ad, str(s["url"]), "", nil), "lang": lang})
	}
	return out
}

// ---- Playing ----

func (x *Addons) register(ad Addon, address, filename string, headers map[string]string) string {
	h, _ := json.Marshal([]any{ad.ID, address, headers})
	sum := sha256.Sum256(h)
	id := "x" + hex.EncodeToString(sum[:])[:20]
	ext := strings.ToLower(path.Ext(filename))
	if videoMime(ext) == "" {
		if u, err := url.Parse(address); err == nil {
			ext = strings.ToLower(path.Ext(u.Path))
		}
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	if s := x.sources[id]; s != nil {
		s.used = time.Now()
		return id
	}
	if len(x.sources) > 20000 {
		for k, s := range x.sources {
			if time.Since(s.used) > time.Hour {
				delete(x.sources, k)
			}
		}
	}
	x.sources[id] = &source{
		address: address,
		item: Item{
			ID: id, Kind: "video", Title: "Plugin stream", Mime: videoMime(ext),
			// ffmpeg reads through this host too, so the same rules about addresses apply to it.
			path: fmt.Sprintf("http://127.0.0.1:%d/feed/%s/%s/video%s", x.port, x.secret, id, ext),
		},
		client: ad.client(), headers: headers, used: time.Now(),
		parts: map[int]string{0: address}, known: map[string]int{address: 0}, next: 1,
	}
	return id
}

func videoMime(ext string) string {
	return map[string]string{".mp4": "video/mp4", ".m4v": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm", ".mkv": "video/x-matroska",
		".avi": "video/x-msvideo", ".ts": "video/mp2t", ".flv": "video/x-flv", ".wmv": "video/x-ms-wmv", ".mpg": "video/mpeg", ".m3u8": "application/vnd.apple.mpegurl"}[ext]
}

func (x *Addons) source(id string) *source {
	if x == nil {
		return nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	s := x.sources[id]
	if s != nil {
		s.used = time.Now()
	}
	return s
}

// find looks for something to play: a file in the library, or a stream from an add-on.
func (a *App) find(id string) (Item, bool) {
	if s := a.addons.source(id); s != nil {
		return s.item, true
	}
	return a.lib.get(id)
}

const hlsMime = "application/vnd.apple.mpegurl"

func isHLS(mime, address string) bool {
	u, _ := url.Parse(address)
	return strings.Contains(strings.ToLower(mime), "mpegurl") || u != nil && strings.HasSuffix(strings.ToLower(u.Path), ".m3u8")
}

func (s *source) open(r *http.Request, address, byteRange string) (*http.Response, error) {
	req, err := webRequest(r.Context(), address, s.headers)
	if err != nil {
		return nil, err
	}
	if byteRange != "" {
		req.Header.Set("Range", byteRange)
	}
	return s.client.Do(req)
}

// openSource checks that a stream answers, and says how it has to be played.
func (a *App) openSource(w http.ResponseWriter, r *http.Request) {
	s := a.addons.source(r.PathValue("id"))
	if s == nil {
		fail(w, http.StatusNotFound, "This stream is no longer offered. Choose it again.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, err := s.open(r.WithContext(ctx), s.address, "bytes=0-1")
	if err != nil {
		if r.Context().Err() == nil {
			fail(w, http.StatusBadGateway, "This stream did not start: "+reason(err)+". Try another one.")
		}
		return
	}
	res.Body.Close()
	mime := strings.ToLower(res.Header.Get("Content-Type"))
	if res.StatusCode >= 400 || strings.HasPrefix(mime, "text/html") || strings.HasPrefix(mime, "application/json") {
		fail(w, http.StatusBadGateway, "This stream is not available ("+res.Status+"). Try another one.")
		return
	}
	hls := isHLS(mime, s.address)
	format := strings.ToUpper(strings.TrimPrefix(path.Ext(s.item.path), "."))
	if m, _, _ := strings.Cut(mime, ";"); !hls && strings.HasPrefix(m, "video/") {
		format = map[string]string{"video/mp4": "MP4", "video/webm": "WEBM", "video/x-matroska": "MKV", "video/quicktime": "MOV"}[m]
	}
	send(w, map[string]any{"hls": hls, "format": format, "mime": s.item.Mime})
}

// relay passes a stream on, byte ranges included, which seeking needs.
func (s *source) relay(w http.ResponseWriter, r *http.Request, address string) {
	res, err := s.open(r, address, r.Header.Get("Range"))
	if err != nil {
		if r.Context().Err() == nil {
			fail(w, http.StatusBadGateway, "The stream did not answer: "+reason(err)+".")
		}
		return
	}
	defer res.Body.Close()
	s.pass(w, res, nil)
}

func (s *source) pass(w http.ResponseWriter, res *http.Response, begun []byte) {
	h := w.Header()
	for _, k := range []string{"Content-Length", "Content-Range", "Accept-Ranges", "Last-Modified"} {
		if v := res.Header.Get(k); v != "" {
			h.Set(k, v)
		}
	}
	// Whatever an add-on sends, it must never count as a page of this host.
	mime := strings.ToLower(res.Header.Get("Content-Type"))
	if !strings.HasPrefix(mime, "video/") && !strings.HasPrefix(mime, "audio/") && !strings.HasPrefix(mime, "text/vtt") {
		mime = s.item.Mime
		if mime == "" || mime == hlsMime {
			mime = "application/octet-stream"
		}
	}
	h.Set("Content-Type", mime)
	h.Set("Content-Security-Policy", "sandbox; default-src 'none'")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(res.StatusCode)
	w.Write(begun)
	io.Copy(w, res.Body)
}

// feed serves add-on streams to ffmpeg, which runs on this computer.
func (a *App) feed(w http.ResponseWriter, r *http.Request) {
	s := a.addons.source(r.PathValue("id"))
	if ip := net.ParseIP(remoteIP(r)); ip == nil || !ip.IsLoopback() || r.PathValue("secret") != a.addons.secret || s == nil {
		http.NotFound(w, r)
		return
	}
	s.relay(w, r, s.address)
}

// ---- HLS: a list of addresses that has to lead through this host ----

func (s *source) number(address string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if n, ok := s.known[address]; ok {
		return n
	}
	n := s.next
	s.next++
	s.parts[n], s.known[address] = address, n
	if old := n - 20000; old > 0 { // live streams never end
		delete(s.known, s.parts[old])
		delete(s.parts, old)
	}
	return n
}

var hlsURI = regexp.MustCompile(`URI="([^"]*)"`)

func (s *source) rewrite(list, base string) string {
	from, _ := url.Parse(base)
	point := func(ref string) string {
		u, err := from.Parse(ref)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			return ref
		}
		return fmt.Sprintf("/api/addons/hls/%s/%d", s.item.ID, s.number(u.String()))
	}
	lines := strings.Split(strings.ReplaceAll(list, "\r\n", "\n"), "\n")
	for i, l := range lines {
		if l = strings.TrimSpace(l); l == "" {
			continue
		} else if strings.HasPrefix(l, "#") {
			lines[i] = hlsURI.ReplaceAllStringFunc(l, func(m string) string { return `URI="` + point(m[5:len(m)-1]) + `"` })
		} else {
			lines[i] = point(l)
		}
	}
	return strings.Join(lines, "\n")
}

func (a *App) addonHLS(w http.ResponseWriter, r *http.Request) {
	s := a.addons.source(r.PathValue("id"))
	n, err := strconv.Atoi(r.PathValue("n"))
	address, ok := "", false
	if s != nil && err == nil {
		s.mu.Lock()
		address, ok = s.parts[n]
		s.mu.Unlock()
	}
	if !ok {
		fail(w, http.StatusNotFound, "This stream is no longer offered. Choose it again.")
		return
	}
	res, err := s.open(r, address, r.Header.Get("Range"))
	if err != nil {
		if r.Context().Err() == nil {
			fail(w, http.StatusBadGateway, "The stream did not answer.")
		}
		return
	}
	defer res.Body.Close()
	begun := make([]byte, 7)
	k, _ := io.ReadFull(res.Body, begun)
	if begun = begun[:k]; res.StatusCode >= 300 || string(begun) != "#EXTM3U" {
		s.pass(w, res, begun)
		return
	}
	rest, err := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if err != nil {
		fail(w, http.StatusBadGateway, "The stream did not answer.")
		return
	}
	w.Header().Set("Content-Type", hlsMime)
	w.Header().Set("Cache-Control", "no-store")
	io.WriteString(w, s.rewrite(string(begun)+string(rest), res.Request.URL.String()))
}

// ---- Small files ----

func (a *App) addonSubtitles(w http.ResponseWriter, r *http.Request) {
	s := a.addons.source(r.PathValue("id"))
	if s == nil {
		fail(w, http.StatusNotFound, "No subtitles.")
		return
	}
	b, _, err := fetchSmall(r.Context(), s.client, s.address, 5<<20)
	if err != nil {
		fail(w, http.StatusBadGateway, "The subtitles did not arrive.")
		return
	}
	t := toUTF8(b)
	if !strings.HasPrefix(t, "WEBVTT") {
		t = "WEBVTT\n\n" + srtTime.ReplaceAllString(t, "$1.$2")
	}
	w.Header().Set("Content-Type", "text/vtt; charset=utf-8")
	w.Header().Set("Cache-Control", "private, max-age=86400")
	io.WriteString(w, t)
}

// addonPicture fetches posters, so that devices reveal nothing to the sites that hold them.
func (a *App) addonPicture(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	c := publicClient
	for _, x := range a.store.config().Addons {
		home, _ := url.Parse(x.URL)
		if u, err := url.Parse(q.Get("u")); err == nil && x.ID == q.Get("a") && x.Local && u.Host == home.Host {
			c = homeClient
		}
	}
	// Which rules applied is part of the key, so a picture from home stays with its plugin.
	key := fmt.Sprint(c == homeClient, q.Get("u"))
	p, ok := a.addons.pictures.get(key)
	if !ok {
		b, mime, err := fetchSmall(r.Context(), c, q.Get("u"), 12<<20)
		if err != nil || !strings.HasPrefix(mime, "image/") {
			fail(w, http.StatusNotFound, "No picture.")
			return
		}
		p = picture{mime, b}
		a.addons.pictures.put(key, p)
	}
	w.Header().Set("Content-Type", p.mime)
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'; style-src 'unsafe-inline'")
	w.Header().Set("Cache-Control", "private, max-age=604800")
	w.Write(p.data)
}
