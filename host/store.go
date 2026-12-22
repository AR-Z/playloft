package main

import (
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Roles. Owners can change settings and browse the host's folders; viewers can only play.
const (
	roleOwner  = "owner"
	roleViewer = "viewer"
)

type Device struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Role      string    `json:"role"`
	Profile   string    `json:"profile,omitempty"`
	TokenHash string    `json:"tokenHash"`
	Created   time.Time `json:"created"`
	LastSeen  time.Time `json:"lastSeen"`
}

type Progress struct {
	Position float64   `json:"position"`
	Duration float64   `json:"duration"`
	At       time.Time `json:"at"`
	Remote   *Remote   `json:"remote,omitempty"` // for plugin videos, which are not in the library
}

// Remote says what a plugin video was, to offer it under Keep Watching.
type Remote struct {
	Type    string `json:"type"`
	ID      string `json:"id"`
	Video   string `json:"video"`
	Title   string `json:"title"`
	Show    string `json:"show,omitempty"`
	Season  int    `json:"season,omitempty"`
	Episode int    `json:"episode,omitempty"`
	Poster  string `json:"poster,omitempty"`
}

func (r *Remote) key() string { return "x:" + r.Type + ":" + r.Video }

func (r *Remote) tidy() bool {
	r.Title, r.Show = clip(r.Title, 300, "Video"), clip(r.Show, 300, "")
	if !strings.HasPrefix(r.Poster, "/api/addons/picture?") || len(r.Poster) > 3000 {
		r.Poster = ""
	}
	return r.Type != "" && r.ID != "" && r.Video != "" && len(r.Type)+len(r.ID)+len(r.Video) < 1500
}

// forgetOldRemotes keeps the history of plugin videos from growing without end.
func (p *Person) forgetOldRemotes() {
	n, oldest := 0, ""
	for k, v := range p.Progress {
		if v.Remote != nil {
			if n++; oldest == "" || v.At.Before(p.Progress[oldest].At) {
				oldest = k
			}
		}
	}
	if n > 1000 {
		delete(p.Progress, oldest)
	}
}

// Profile is one person in the home. Each keeps their own places, favorites and playlists.
type Profile struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Color string `json:"color"`
	Photo string `json:"photo,omitempty"` // changes with the picture, which is a file of its own
}

type Playlist struct {
	ID    string   `json:"id"`
	Name  string   `json:"name"`
	Items []string `json:"items"`
}

type Person struct {
	Progress  map[string]Progress `json:"progress"`
	Favorites []string            `json:"favorites"`
	Playlists []Playlist          `json:"playlists"`
}

type Config struct {
	Name         string    `json:"name"`
	Folders      []string  `json:"folders"`
	PublicURL    string    `json:"publicUrl"`
	PasswordSalt string    `json:"passwordSalt,omitempty"`
	PasswordHash string    `json:"passwordHash,omitempty"`
	Devices      []Device  `json:"devices"`
	Profiles     []Profile `json:"profiles"`
	AllowUploads bool      `json:"allowUploads"` // paired devices may add files; owners always can
	NoLookup     bool      `json:"noLookup"`     // do not ask online services for details
	Addons       []Addon   `json:"addons,omitempty"`
}

// Store holds everything that survives a restart, in JSON files.
type Store struct {
	mu     sync.RWMutex
	dir    string
	cfg    Config
	people map[string]*Person
}

func openStore(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "art"), 0o700); err != nil {
		return nil, err
	}
	s := &Store{dir: dir, people: map[string]*Person{}}
	if err := readJSON(filepath.Join(dir, "config.json"), &s.cfg); err != nil {
		return nil, err
	}
	if err := readJSON(filepath.Join(dir, "people.json"), &s.people); err != nil {
		return nil, err
	}
	if len(s.cfg.Profiles) == 0 {
		s.cfg.Profiles = []Profile{{ID: "home", Name: "Home", Color: profileColors[0]}}
		// Before profiles, everyone shared one history. The first profile inherits it.
		old := map[string]Progress{}
		if readJSON(filepath.Join(dir, "progress.json"), &old) == nil && len(old) > 0 && s.people["home"] == nil {
			s.people["home"] = &Person{Progress: old}
		}
	}
	if s.cfg.Name == "" {
		s.cfg.Name, _ = os.Hostname()
		if s.cfg.Name == "" {
			s.cfg.Name = "Playloft"
		}
	}
	return s, nil
}

func readJSON(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// writeJSON replaces the file in one step, so a crash never leaves half a file.
func writeJSON(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Store) config() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	c := s.cfg
	c.Folders = append([]string{}, s.cfg.Folders...)
	c.Devices = append([]Device{}, s.cfg.Devices...)
	c.Profiles = append([]Profile{}, s.cfg.Profiles...)
	c.Addons = append([]Addon{}, s.cfg.Addons...)
	return c
}

func (s *Store) update(fn func(*Config)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn(&s.cfg)
	return writeJSON(filepath.Join(s.dir, "config.json"), s.cfg)
}

var profileColors = []string{"#e4572e", "#0f7a61", "#c98a1b", "#7a4b8f", "#2f6fa8", "#b23a5e", "#4d7a2a", "#5a5fc0"}

// person returns a copy, safe to read while others write.
func (s *Store) person(id string) Person {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := Person{Progress: map[string]Progress{}, Favorites: []string{}, Playlists: []Playlist{}}
	if p := s.people[id]; p != nil {
		for k, v := range p.Progress {
			out.Progress[k] = v
		}
		out.Favorites = append(out.Favorites, p.Favorites...)
		for _, l := range p.Playlists {
			l.Items = append([]string{}, l.Items...)
			out.Playlists = append(out.Playlists, l)
		}
	}
	return out
}

func (s *Store) changePerson(id string, fn func(*Person)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.people[id]
	if p == nil {
		p = &Person{}
		s.people[id] = p
	}
	if p.Progress == nil {
		p.Progress = map[string]Progress{}
	}
	fn(p)
	return writeJSON(filepath.Join(s.dir, "people.json"), s.people)
}

func (s *Store) forgetPerson(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.people, id)
	return writeJSON(filepath.Join(s.dir, "people.json"), s.people)
}

// ---- Passwords and device tokens ----

func hashToken(t string) string {
	h := sha256.Sum256([]byte(t))
	return hex.EncodeToString(h[:])
}

func derive(password string, salt []byte) (string, error) {
	k, err := pbkdf2.Key(sha256.New, password, salt, 600_000, 32)
	return hex.EncodeToString(k), err
}

func (s *Store) setPassword(password string) error {
	salt := make([]byte, 16)
	rand.Read(salt)
	h, err := derive(password, salt)
	if err != nil {
		return err
	}
	return s.update(func(c *Config) {
		c.PasswordSalt, c.PasswordHash = hex.EncodeToString(salt), h
	})
}

func (s *Store) checkPassword(password string) bool {
	c := s.config()
	if c.PasswordHash == "" {
		return false
	}
	salt, err := hex.DecodeString(c.PasswordSalt)
	if err != nil {
		return false
	}
	h, err := derive(password, salt)
	return err == nil && subtle.ConstantTimeCompare([]byte(h), []byte(c.PasswordHash)) == 1
}

// addDevice signs a device in and returns its token. Only the token's hash is stored.
func (s *Store) addDevice(name, role string) (string, error) {
	token := rand.Text() + rand.Text()
	now := time.Now()
	d := Device{ID: rand.Text()[:12], Name: name, Role: role, TokenHash: hashToken(token), Created: now, LastSeen: now}
	return token, s.update(func(c *Config) { c.Devices = append(c.Devices, d) })
}

func (s *Store) findDevice(token string) (Device, bool) {
	if token == "" {
		return Device{}, false
	}
	h := hashToken(token)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cfg.Devices {
		d := &s.cfg.Devices[i]
		if subtle.ConstantTimeCompare([]byte(d.TokenHash), []byte(h)) == 1 {
			d.LastSeen = time.Now()
			return *d, true
		}
	}
	return Device{}, false
}

func (s *Store) removeDevice(id string) error {
	return s.update(func(c *Config) {
		kept := c.Devices[:0]
		for _, d := range c.Devices {
			if d.ID != id {
				kept = append(kept, d)
			}
		}
		c.Devices = kept
	})
}
