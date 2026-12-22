package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io/fs"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dhowden/tag"
)

var mediaTypes = map[string]string{
	".mp4": "video/mp4", ".m4v": "video/mp4", ".mov": "video/quicktime", ".webm": "video/webm",
	".mkv": "video/x-matroska", ".avi": "video/x-msvideo", ".ogv": "video/ogg", ".ts": "video/mp2t",
	".mpg": "video/mpeg", ".mpeg": "video/mpeg", ".wmv": "video/x-ms-wmv", ".flv": "video/x-flv",
	".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".m4b": "audio/mp4", ".aac": "audio/aac",
	".flac": "audio/flac", ".wav": "audio/wav", ".ogg": "audio/ogg", ".oga": "audio/ogg",
	".opus": "audio/ogg", ".aif": "audio/aiff", ".aiff": "audio/aiff", ".wma": "audio/x-ms-wma",
}

type Item struct {
	ID        string    `json:"id"`
	Kind      string    `json:"kind"` // "video" or "audio"
	Title     string    `json:"title"`
	File      string    `json:"file"` // sorting by file name keeps albums and episodes in order
	Artist    string    `json:"artist,omitempty"`
	Album     string    `json:"album,omitempty"`
	Group     string    `json:"group"` // folder shown as the section heading
	Format    string    `json:"format"`
	Mime      string    `json:"mime"`
	Size      int64     `json:"size"`
	Modified  time.Time `json:"modified"`
	HasArt    bool      `json:"hasArt"`
	Subtitles bool      `json:"subtitles"`

	// What the file is, worked out from its name, folder and tags.
	Type        string `json:"type"`           // "movie", "episode", "clip" or "track"
	Work        string `json:"work,omitempty"` // key of the movie, show or album it belongs to
	Year        int    `json:"year,omitempty"`
	Show        string `json:"show,omitempty"`
	Season      int    `json:"season,omitempty"`
	Episode     int    `json:"episode,omitempty"`
	AlbumArtist string `json:"albumArtist,omitempty"`
	ArtistKey   string `json:"artistKey,omitempty"`
	Disc        int    `json:"disc,omitempty"`
	Track       int    `json:"track,omitempty"`
	Genre       string `json:"genre,omitempty"`

	path        string
	embeddedArt bool
}

type Library struct {
	mu       sync.RWMutex
	scanMu   sync.Mutex
	store    *Store
	items    map[string]*Item
	missing  []string // folders that could not be read on the last scan
	scanning bool
	scanned  time.Time
	plainIDs map[string]bool // videos that no poster can be made for
}

func (l *Library) noPoster(it Item) bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return l.plainIDs[l.artPath(it)]
}

func (l *Library) skipPoster(it Item) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.plainIDs[l.artPath(it)] = true
}

func newLibrary(s *Store) *Library {
	return &Library{store: s, items: map[string]*Item{}, plainIDs: map[string]bool{}}
}

func (l *Library) get(id string) (Item, bool) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	it, ok := l.items[id]
	if !ok {
		return Item{}, false
	}
	return *it, true
}

func (l *Library) snapshot() (items []Item, missing []string, scanning bool, at time.Time) {
	l.mu.RLock()
	defer l.mu.RUnlock()
	items = make([]Item, 0, len(l.items))
	for _, it := range l.items {
		c := *it
		c.HasArt = c.embeddedArt || fileExists(l.artPath(c))
		items = append(items, c)
	}
	// A lasting order, so that an unchanged library gives an unchanged answer.
	slices.SortFunc(items, func(a, b Item) int { return strings.Compare(a.ID, b.ID) })
	return items, append([]string{}, l.missing...), l.scanning, l.scanned
}

// artPath is where a captured video frame lives. It changes when the file does.
func (l *Library) artPath(it Item) string {
	return filepath.Join(l.store.dir, "art", it.ID+"-"+it.Modified.UTC().Format("20060102150405")+".jpg")
}

func (l *Library) scan() {
	l.scanMu.Lock()
	defer l.scanMu.Unlock()
	l.mu.Lock()
	l.scanning = true
	old := l.items
	l.mu.Unlock()

	found := map[string]*Item{}
	missing := []string{}
	for _, root := range l.store.config().Folders {
		if _, err := os.ReadDir(root); err != nil {
			missing = append(missing, root)
			log.Printf("cannot read %s: %v", root, err)
			continue
		}
		filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil // skip what we cannot read, keep the rest
			}
			if strings.HasPrefix(d.Name(), ".") && p != root {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
			mime, ok := mediaTypes[strings.ToLower(filepath.Ext(p))]
			if !ok || !d.Type().IsRegular() {
				return nil // also leaves out symlinks, which could point outside the folder
			}
			info, err := d.Info()
			if err != nil {
				return nil
			}
			sum := sha256.Sum256([]byte(p))
			id := hex.EncodeToString(sum[:10])
			if prev, ok := old[id]; ok && prev.Size == info.Size() && prev.Modified.Equal(info.ModTime()) {
				c := *prev
				c.Subtitles = subtitlePath(p) != ""
				found[id] = &c
				return nil
			}
			found[id] = describe(id, root, p, mime, info)
			return nil
		})
	}

	l.mu.Lock()
	l.items, l.missing, l.scanning, l.scanned = found, missing, false, time.Now()
	l.mu.Unlock()
}

func describe(id, root, p, mime string, info fs.FileInfo) *Item {
	ext := filepath.Ext(p)
	it := &Item{
		ID: id, Kind: strings.SplitN(mime, "/", 2)[0], Title: tidyTitle(strings.TrimSuffix(filepath.Base(p), ext)),
		Format: strings.ToUpper(strings.TrimPrefix(ext, ".")), Mime: mime,
		File: filepath.Base(p), Size: info.Size(), Modified: info.ModTime(), path: p, Subtitles: subtitlePath(p) != "",
	}
	it.Group = filepath.Base(root)
	if rel, err := filepath.Rel(root, filepath.Dir(p)); err == nil && rel != "." {
		it.Group += " / " + strings.ReplaceAll(filepath.ToSlash(rel), "/", " / ")
	}
	if it.Kind == "video" {
		classify(it, root)
	} else {
		it.Type = "track"
		if m := readTags(p); m != nil {
			if t := strings.TrimSpace(m.Title()); t != "" {
				it.Title = t
			}
			it.Artist, it.Album = strings.TrimSpace(m.Artist()), strings.TrimSpace(m.Album())
			it.embeddedArt = m.Picture() != nil
			it.AlbumArtist, it.Genre, it.Year = strings.TrimSpace(m.AlbumArtist()), strings.TrimSpace(m.Genre()), m.Year()
			it.Track, _ = m.Track()
			it.Disc, _ = m.Disc()
		}
		if it.Artist == "" { // "Artist - Title.mp3" says who it is by
			if a, t, ok := strings.Cut(it.Title, " - "); ok && strings.TrimSpace(a) != "" && strings.TrimSpace(t) != "" && strings.Trim(a, "0123456789 ") != "" {
				it.Artist, it.Title = strings.TrimSpace(a), strings.TrimSpace(t)
			}
		}
		if it.AlbumArtist == "" {
			it.AlbumArtist = it.Artist
		}
		if it.AlbumArtist != "" {
			it.ArtistKey = workKey("artist", it.AlbumArtist)
		}
		if it.Album != "" {
			it.Work = workKey("album", it.AlbumArtist, it.Album)
		}
	}
	return it
}

// readTags never lets a damaged file take the scan down.
func readTags(p string) (m tag.Metadata) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("unreadable tags in %s: %v", p, r)
			m = nil
		}
	}()
	f, err := os.Open(p)
	if err != nil {
		return nil
	}
	defer f.Close()
	m, err = tag.ReadFrom(f)
	if err != nil {
		return nil
	}
	return m
}

func tidyTitle(s string) string {
	s = strings.ReplaceAll(s, "_", " ")
	if !strings.Contains(s, " ") {
		s = strings.ReplaceAll(s, ".", " ")
	}
	return strings.TrimSpace(s)
}

func subtitlePath(p string) string {
	base := strings.TrimSuffix(p, filepath.Ext(p))
	for _, s := range []string{".vtt", ".srt", ".en.vtt", ".en.srt"} {
		if fileExists(base + s) {
			return base + s
		}
	}
	return ""
}

func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}
