package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Details about movies, shows, albums and artists, from services that are free and
// need no account: Wikipedia, TVmaze, MusicBrainz with the Cover Art Archive, and
// LRCLIB for lyrics. Only titles and names are sent, never anything about the user.
type Detail struct {
	Title    string             `json:"title,omitempty"`
	Year     int                `json:"year,omitempty"`
	Line     string             `json:"line,omitempty"` // one short line, such as "1968 American horror film"
	Overview string             `json:"overview,omitempty"`
	Genres   []string           `json:"genres,omitempty"`
	Album    string             `json:"album,omitempty"` // for loose tracks: the album they are from
	Image    string             `json:"image,omitempty"` // changes with the picture, so browsers can cache it
	Source   string             `json:"source,omitempty"`
	Link     string             `json:"link,omitempty"`
	Episodes map[string]Episode `json:"episodes,omitempty"` // by "season-episode"
	None     bool               `json:"none,omitempty"`     // looked, found nothing
	Chosen   bool               `json:"chosen,omitempty"`   // picked by hand, so never replaced
	At       time.Time          `json:"at"`

	picture string
}

type Episode struct {
	Title    string `json:"title"`
	Overview string `json:"overview,omitempty"`
	Date     string `json:"date,omitempty"`
}

type Candidate struct {
	Ref   string `json:"ref"`
	Title string `json:"title"`
	Year  int    `json:"year,omitempty"`
	Line  string `json:"line,omitempty"`
	page  wikiPage
}

type Details struct {
	mu     sync.RWMutex
	run    sync.Mutex
	dir    string
	m      map[string]Detail
	client *http.Client
	last   map[string]time.Time // per service, to keep within their limits
	pace   sync.Mutex
	web    struct{ wiki, tvmaze, musicbrainz, covers, lyrics string }
}

func newDetails(dataDir string) *Details {
	d := &Details{dir: dataDir, m: map[string]Detail{}, last: map[string]time.Time{}}
	d.client = &http.Client{Timeout: 25 * time.Second}
	d.web.wiki, d.web.tvmaze = "https://en.wikipedia.org/w/api.php", "https://api.tvmaze.com"
	d.web.musicbrainz, d.web.covers, d.web.lyrics = "https://musicbrainz.org/ws/2", "https://coverartarchive.org", "https://lrclib.net/api"
	os.MkdirAll(filepath.Join(dataDir, "pictures"), 0o700)
	if err := readJSON(filepath.Join(dataDir, "details.json"), &d.m); err != nil {
		log.Printf("starting without saved details: %v", err)
		d.m = map[string]Detail{}
	}
	return d
}

func (d *Details) all() map[string]Detail {
	d.mu.RLock()
	defer d.mu.RUnlock()
	out := make(map[string]Detail, len(d.m))
	for k, v := range d.m {
		if !v.None {
			out[k] = v
		}
	}
	return out
}

func (d *Details) set(key string, v Detail) error {
	v.At = time.Now()
	d.mu.Lock()
	defer d.mu.Unlock()
	d.m[key] = v
	return writeJSON(filepath.Join(d.dir, "details.json"), d.m)
}

func (d *Details) picturePath(key string) string {
	h := sha256.Sum256([]byte(key))
	return filepath.Join(d.dir, "pictures", hex.EncodeToString(h[:12]))
}

// ---- Talking to the services ----

var errNothing = errors.New("nothing found")

var errBusy = errors.New("busy")

// fetch waits and asks again when a service says that it is busy.
func (d *Details) fetch(ctx context.Context, address string, limit int64) (b []byte, err error) {
	for try := range 4 {
		if b, err = d.fetchOnce(ctx, address, limit); !errors.Is(err, errBusy) {
			return b, err
		}
		select {
		case <-time.After(time.Duration(2+3*try) * time.Second):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return b, err
}

func (d *Details) fetchOnce(ctx context.Context, address string, limit int64) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil {
		return nil, err
	}
	gap := 250 * time.Millisecond
	if u.Host == "musicbrainz.org" {
		gap = 1100 * time.Millisecond // they ask for one request a second
	}
	d.pace.Lock()
	at := time.Now()
	if next := d.last[u.Host].Add(gap); next.After(at) {
		at = next
	}
	d.last[u.Host] = at
	d.pace.Unlock()
	select {
	case <-time.After(time.Until(at)):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Playloft/1.0 (self-hosted media player)")
	res, err := d.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return nil, errNothing
	}
	if res.StatusCode == 503 || res.StatusCode == 429 {
		return nil, fmt.Errorf("%s: %w", u.Host, errBusy)
	}
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("%s answered %s", u.Host, res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err == nil && int64(len(b)) > limit {
		err = errors.New("answer too large")
	}
	return b, err
}

func (d *Details) json(ctx context.Context, address string, v any) error {
	b, err := d.fetch(ctx, address, 16<<20)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

type wikiPage struct {
	PageID      int    `json:"pageid"`
	Index       int    `json:"index"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Extract     string `json:"extract"`
	Thumbnail   struct {
		Source string `json:"source"`
	} `json:"thumbnail"`
}

func (d *Details) wiki(ctx context.Context, params url.Values) ([]wikiPage, error) {
	for k, v := range map[string]string{"action": "query", "format": "json", "formatversion": "2", "prop": "pageimages|description|extracts",
		"piprop": "thumbnail", "pithumbsize": "600", "pilicense": "any", "exintro": "1", "explaintext": "1", "exlimit": "max"} {
		params.Set(k, v)
	}
	var out struct {
		Query struct{ Pages []wikiPage }
	}
	if err := d.json(ctx, d.web.wiki+"?"+params.Encode(), &out); err != nil {
		return nil, err
	}
	pages := out.Query.Pages
	for i := range pages { // answers come sorted by page number, not by relevance
		for j := i + 1; j < len(pages); j++ {
			if pages[j].Index < pages[i].Index {
				pages[i], pages[j] = pages[j], pages[i]
			}
		}
	}
	return pages, nil
}

var (
	yearIn     = regexp.MustCompile(`\b(1[89]|20)\d{2}\b`)
	bracketed  = regexp.MustCompile(`\s*\([^)]*\)\s*$`)
	musicWords = regexp.MustCompile(`(?i)\b(music\w*|singer|band|rapper|composer|duo|group|dj|producer|orchestra|pianist|guitarist|violinist|cellist|drummer|trumpeter|saxophonist|songwriter|trio|quartet|choir|ensemble|conductor)\b`)
	htmlTag    = regexp.MustCompile(`<[^>]*>`)
	mbid       = regexp.MustCompile(`^[0-9a-f-]{36}$`)
)

func firstYear(s string) int { y, _ := strconv.Atoi(yearIn.FindString(s)); return y }

// search lists possible matches, best first. Kinds: movie, show, album, artist.
func (d *Details) search(ctx context.Context, kind, q string) ([]Candidate, error) {
	out := []Candidate{}
	switch kind {
	case "movie", "artist":
		words := " film"
		if kind == "artist" {
			words = " music"
		}
		pages, err := d.wiki(ctx, url.Values{"generator": {"search"}, "gsrsearch": {q + words}, "gsrlimit": {"8"}})
		if err != nil {
			return nil, err
		}
		for _, p := range pages {
			c := Candidate{Ref: strconv.Itoa(p.PageID), Title: bracketed.ReplaceAllString(p.Title, ""), Line: p.Description, page: p}
			if kind == "movie" {
				c.Year = firstYear(p.Description + " " + p.Title)
			}
			out = append(out, c)
		}
	case "show":
		var res []struct{ Show tvShow }
		if err := d.json(ctx, d.web.tvmaze+"/search/shows?q="+url.QueryEscape(q), &res); err != nil {
			return nil, err
		}
		for _, r := range res {
			out = append(out, Candidate{Ref: strconv.Itoa(r.Show.ID), Title: r.Show.Name, Year: firstYear(r.Show.Premiered), Line: r.Show.line()})
		}
	case "album":
		var res struct {
			Groups []mbGroup `json:"release-groups"`
		}
		if err := d.json(ctx, d.web.musicbrainz+"/release-group?fmt=json&limit=8&query="+url.QueryEscape(q), &res); err != nil {
			return nil, err
		}
		for _, g := range res.Groups {
			out = append(out, Candidate{Ref: g.ID, Title: g.Title, Year: firstYear(g.Date), Line: strings.TrimSpace(g.artist() + ", " + g.Type)})
		}
	default:
		return nil, errNothing
	}
	return out, nil
}

type tvShow struct {
	ID        int
	Name      string
	URL       string
	Premiered string
	Ended     string
	Genres    []string
	Summary   string
	Network   struct{ Name string }
	Channel   struct{ Name string } `json:"webChannel"`
	Image     struct{ Medium, Original string }
	Embedded  struct {
		Episodes []struct {
			Name, Summary, Airdate string
			Season, Number         int
		}
	} `json:"_embedded"`
}

func (s tvShow) line() string {
	years := strings.Trim(firstFour(s.Premiered)+"–"+firstFour(s.Ended), "–")
	parts := []string{}
	for _, p := range []string{years, s.Network.Name + s.Channel.Name} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, ", ")
}

func firstFour(s string) string {
	if len(s) < 4 {
		return ""
	}
	return s[:4]
}

type mbCredit []struct{ Name string }
type mbGroup struct {
	ID     string
	Title  string
	Score  int
	Type   string   `json:"primary-type"`
	Date   string   `json:"first-release-date"`
	Credit mbCredit `json:"artist-credit"`
	Genres []struct {
		Name  string
		Count int
	}
}

func (g mbGroup) artist() string {
	n := []string{}
	for _, c := range g.Credit {
		n = append(n, c.Name)
	}
	return strings.Join(n, ", ")
}

func text(h string) string {
	return strings.TrimSpace(html.UnescapeString(htmlTag.ReplaceAllString(h, "")))
}

// load reads everything about one match.
func (d *Details) load(ctx context.Context, kind, ref string) (Detail, error) {
	switch kind {
	case "movie", "artist":
		if _, err := strconv.Atoi(ref); err != nil {
			return Detail{}, errNothing
		}
		pages, err := d.wiki(ctx, url.Values{"pageids": {ref}})
		if err != nil {
			return Detail{}, err
		}
		if len(pages) == 0 || pages[0].Title == "" {
			return Detail{}, errNothing
		}
		return fromWiki(kind, pages[0]), nil
	case "show":
		if _, err := strconv.Atoi(ref); err != nil {
			return Detail{}, errNothing
		}
		var s tvShow
		if err := d.json(ctx, d.web.tvmaze+"/shows/"+ref+"?embed=episodes", &s); err != nil {
			return Detail{}, err
		}
		v := Detail{Title: s.Name, Year: firstYear(s.Premiered), Line: s.line(), Overview: text(s.Summary), Genres: s.Genres,
			Source: "TVmaze", Link: s.URL, picture: s.Image.Original, Episodes: map[string]Episode{}}
		for _, e := range s.Embedded.Episodes {
			v.Episodes[fmt.Sprintf("%d-%d", e.Season, e.Number)] = Episode{e.Name, text(e.Summary), e.Airdate}
		}
		return v, nil
	case "album":
		if !mbid.MatchString(ref) {
			return Detail{}, errNothing
		}
		var g mbGroup
		if err := d.json(ctx, d.web.musicbrainz+"/release-group/"+ref+"?fmt=json&inc=artist-credits+genres", &g); err != nil {
			return Detail{}, err
		}
		v := Detail{Title: g.Title, Year: firstYear(g.Date), Source: "MusicBrainz", Link: "https://musicbrainz.org/release-group/" + ref,
			picture: d.web.covers + "/release-group/" + ref + "/front-500"}
		for _, t := range g.Genres {
			if len(v.Genres) < 3 && t.Count > 0 {
				v.Genres = append(v.Genres, t.Name)
			}
		}
		return v, nil
	}
	return Detail{}, errNothing
}

func fromWiki(kind string, p wikiPage) Detail {
	v := Detail{Title: bracketed.ReplaceAllString(p.Title, ""), Line: p.Description, Source: "Wikipedia",
		Link: "https://en.wikipedia.org/?curid=" + strconv.Itoa(p.PageID), picture: p.Thumbnail.Source}
	v.Overview, _, _ = strings.Cut(strings.TrimSpace(p.Extract), "\n")
	if kind == "movie" {
		v.Year = firstYear(p.Description + " " + p.Title)
	}
	return v
}

// match finds details for something in the library, and prefers nothing over a wrong guess.
func (d *Details) match(ctx context.Context, key string, it Item) (Detail, error) {
	kind, _, _ := strings.Cut(key, ":")
	switch kind {
	case "movie":
		q := it.Title
		if it.Year > 0 {
			q += " " + strconv.Itoa(it.Year)
		}
		cs, err := d.search(ctx, "movie", q)
		if err != nil {
			return Detail{}, err
		}
		for _, c := range cs {
			about := strings.ToLower(c.page.Description + " " + c.page.Title)
			if plain(c.Title) == plain(it.Title) && strings.Contains(about, "film") &&
				(it.Year == 0 || c.Year == 0 || (c.Year-it.Year <= 1 && it.Year-c.Year <= 1)) {
				return fromWiki("movie", c.page), nil
			}
		}
	case "artist":
		cs, err := d.search(ctx, "artist", it.AlbumArtist)
		if err != nil {
			return Detail{}, err
		}
		for _, c := range cs {
			if plain(c.Title) == plain(it.AlbumArtist) && musicWords.MatchString(c.page.Description+" "+c.page.Title) {
				return fromWiki("artist", c.page), nil
			}
		}
	case "show":
		cs, err := d.search(ctx, "show", it.Show)
		if err != nil {
			return Detail{}, err
		}
		for _, c := range cs {
			if plain(c.Title) == plain(it.Show) && (it.Year == 0 || c.Year == it.Year) {
				return d.load(ctx, "show", c.Ref)
			}
		}
	case "album":
		q := fmt.Sprintf("releasegroup:%q AND artist:%q", it.Album, it.AlbumArtist)
		cs, err := d.search(ctx, "album", q)
		if err != nil {
			return Detail{}, err
		}
		for _, c := range cs {
			if plain(bracketed.ReplaceAllString(c.Title, "")) == plain(bracketed.ReplaceAllString(it.Album, "")) {
				return d.load(ctx, "album", c.Ref)
			}
		}
	case "track": // a loose file: which album is it from?
		var res struct {
			Recordings []struct {
				Title    string
				Credit   mbCredit `json:"artist-credit"`
				Releases []struct {
					Title string
					Date  string
					Group struct {
						Type      string   `json:"primary-type"`
						Secondary []string `json:"secondary-types"`
					} `json:"release-group"`
				}
			}
		}
		q := fmt.Sprintf("recording:%q AND artist:%q AND primarytype:album AND status:official", it.Title, it.Artist)
		if err := d.json(ctx, d.web.musicbrainz+"/recording?fmt=json&limit=10&query="+url.QueryEscape(q), &res); err != nil {
			return Detail{}, err
		}
		for _, r := range res.Recordings {
			if plain(r.Title) != plain(it.Title) || len(r.Credit) == 0 || plain(r.Credit[0].Name) != plain(it.Artist) {
				continue
			}
			for _, rel := range r.Releases {
				if rel.Group.Type == "Album" && len(rel.Group.Secondary) == 0 { // not a live album or a compilation
					return Detail{Album: rel.Title, Source: "MusicBrainz"}, nil
				}
			}
		}
	}
	return Detail{}, errNothing
}

func (d *Details) keep(ctx context.Context, key string, v Detail) error {
	if v.picture != "" {
		if err := d.savePicture(ctx, key, v.picture); err == nil {
			v.Image = strconv.FormatInt(time.Now().Unix(), 36)
		} else if !errors.Is(err, errNothing) {
			log.Printf("no picture for %s: %v", key, err)
		}
	}
	return d.set(key, v)
}

func (d *Details) savePicture(ctx context.Context, key, address string) error {
	if !strings.HasPrefix(address, "https://") && !strings.HasPrefix(address, d.web.covers) {
		return errNothing
	}
	b, err := d.fetch(ctx, address, 12<<20)
	if err != nil {
		return err
	}
	switch http.DetectContentType(b) {
	case "image/jpeg", "image/png", "image/webp", "image/gif":
		return os.WriteFile(d.picturePath(key), b, 0o600)
	}
	return errNothing
}

// place puts loose tracks on the album that was found for them.
func (d *Details) place(items []Item) []Item {
	d.mu.RLock()
	defer d.mu.RUnlock()
	for i := range items {
		it := &items[i]
		if it.Type != "track" || it.Album != "" || it.Artist == "" {
			continue
		}
		if v := d.m[workKey("track", it.Artist, it.Title)]; v.Album != "" {
			it.Album, it.Work = v.Album, workKey("album", it.AlbumArtist, v.Album)
		}
	}
	return items
}

// fill looks up everything in the library that has no details yet.
func (d *Details) fill(ctx context.Context, items []Item, on func() bool) {
	if !d.run.TryLock() {
		return
	}
	defer d.run.Unlock()
	todo, order := map[string]Item{}, []string{}
	add := func(key string, it Item) {
		d.mu.RLock()
		v, ok := d.m[key]
		d.mu.RUnlock()
		if ok && (!v.None || v.Chosen || time.Since(v.At) < 7*24*time.Hour) {
			return
		}
		if _, ok := todo[key]; !ok {
			todo[key] = it
			order = append(order, key)
		}
	}
	for _, it := range items {
		if it.Work != "" && (it.Type != "track" || it.AlbumArtist != "") {
			add(it.Work, it)
		}
		if it.Type == "track" && it.Artist != "" {
			if it.Album == "" {
				add(workKey("track", it.Artist, it.Title), it)
			}
			add(workKey("artist", it.AlbumArtist), it)
		}
	}
	misses := 0
	for _, key := range order {
		if ctx.Err() != nil || !on() {
			return
		}
		v, err := d.match(ctx, key, todo[key])
		switch {
		case errors.Is(err, errNothing):
			d.set(key, Detail{None: true})
		case err != nil:
			log.Printf("could not look up %s: %v", key, err)
			if misses++; misses >= 5 {
				return // offline, most likely; the next scan tries again
			}
		default:
			misses = 0
			if err := d.keep(ctx, key, v); err != nil {
				log.Printf("could not keep details: %v", err)
			}
		}
	}
}

// lyrics asks LRCLIB and remembers the answer.
func (d *Details) lyrics(ctx context.Context, it Item) string {
	file := d.picturePath("lyrics:" + it.ID)
	if b, err := os.ReadFile(file); err == nil {
		return string(b)
	}
	if it.Artist == "" {
		return ""
	}
	q := url.Values{"artist_name": {it.Artist}, "track_name": {it.Title}}
	if it.Album != "" {
		q.Set("album_name", it.Album)
	}
	var out struct{ SyncedLyrics, PlainLyrics string }
	err := d.json(ctx, d.web.lyrics+"/get?"+q.Encode(), &out)
	if err != nil && !errors.Is(err, errNothing) {
		return ""
	}
	s := out.SyncedLyrics
	if s == "" {
		s = out.PlainLyrics
	}
	os.WriteFile(file, []byte(s), 0o600)
	return s
}

// ---- HTTP ----

var kinds = map[string]bool{"movie": true, "show": true, "album": true, "artist": true}

func (a *App) getPicture(w http.ResponseWriter, r *http.Request) {
	b, err := os.ReadFile(a.details.picturePath(r.URL.Query().Get("key")))
	ct := http.DetectContentType(b)
	if err != nil || !strings.HasPrefix(ct, "image/") {
		fail(w, http.StatusNotFound, "No picture.")
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=31536000")
	w.Write(b)
}

func (a *App) searchDetails(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	kind := r.URL.Query().Get("kind")
	if q == "" || !kinds[kind] {
		fail(w, http.StatusBadRequest, "Type a title to search for.")
		return
	}
	cs, err := a.details.search(r.Context(), kind, clip(q, 200, ""))
	if err != nil && !errors.Is(err, errNothing) {
		fail(w, http.StatusBadGateway, "The host could not reach the online catalog. Check its internet connection.")
		return
	}
	send(w, cs)
}

// chooseDetails sets a match by hand, or removes one when ref is empty.
func (a *App) chooseDetails(w http.ResponseWriter, r *http.Request) {
	var in struct{ Key, Ref string }
	if !receive(w, r, &in) {
		return
	}
	kind, _, _ := strings.Cut(in.Key, ":")
	if !kinds[kind] || len(in.Key) > 1000 {
		fail(w, http.StatusBadRequest, "That request was not valid.")
		return
	}
	v := Detail{None: true}
	if in.Ref != "" {
		var err error
		if v, err = a.details.load(r.Context(), kind, in.Ref); err != nil {
			fail(w, http.StatusBadGateway, "Could not load those details. Try again in a moment.")
			return
		}
	}
	v.Chosen = true
	a.saved(w, a.details.keep(r.Context(), in.Key, v))
}
