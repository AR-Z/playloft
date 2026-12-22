package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"image"
	"image/jpeg"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// ---- Profiles ----

func (a *App) addProfile(w http.ResponseWriter, r *http.Request) {
	var in struct{ Name string }
	if !receive(w, r, &in) {
		return
	}
	p := Profile{ID: rand.Text()[:10], Name: clip(in.Name, 30, "")}
	if p.Name == "" {
		fail(w, http.StatusBadRequest, "Enter a name.")
		return
	}
	full := false
	err := a.store.update(func(c *Config) {
		if full = len(c.Profiles) >= 20; full {
			return
		}
		p.Color = profileColors[len(c.Profiles)%len(profileColors)]
		c.Profiles = append(c.Profiles, p)
	})
	if full {
		fail(w, http.StatusBadRequest, "This host already has 20 profiles. Delete one first.")
		return
	}
	if err != nil {
		a.saved(w, err)
		return
	}
	send(w, p)
}

// photoPath is where a profile's picture lives. The ID always comes from the host's own list.
func (a *App) photoPath(p Profile) string {
	return filepath.Join(a.store.dir, "people", p.ID+".jpg")
}

func (a *App) profile(id string) (Profile, bool) {
	list := a.store.config().Profiles
	i := slices.IndexFunc(list, func(p Profile) bool { return p.ID == id })
	if i < 0 {
		return Profile{}, false
	}
	return list[i], true
}

// editProfile changes a name, color or picture. People edit the profile their device
// uses; the owner can edit them all.
func (a *App) editProfile(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Name, Color string
		Photo       *string // a JPEG in base64, or empty to remove the picture
	}
	p, ok := a.profile(r.PathValue("id"))
	if d := deviceOf(r); d.Role != roleOwner && (!ok || d.Profile != p.ID && len(a.store.config().Profiles) > 1) {
		fail(w, http.StatusForbidden, "You can only edit the profile that this device uses.")
		return
	}
	if !ok {
		fail(w, http.StatusNotFound, "That profile was deleted.")
		return
	}
	if !receive(w, r, &in) {
		return
	}
	if in.Photo != nil {
		p.Photo = ""
		if *in.Photo != "" {
			b, err := base64.StdEncoding.DecodeString(*in.Photo)
			if err == nil {
				var c image.Config
				if c, err = jpeg.DecodeConfig(bytes.NewReader(b)); err == nil && (c.Width > 1024 || c.Height > 1024) {
					err = errors.New("too large")
				}
			}
			if err != nil {
				fail(w, http.StatusBadRequest, "That picture can't be used. Try another one.")
				return
			}
			if err = os.MkdirAll(filepath.Dir(a.photoPath(p)), 0o700); err == nil {
				err = os.WriteFile(a.photoPath(p), b, 0o600)
			}
			if err != nil {
				a.saved(w, err)
				return
			}
			sum := sha256.Sum256(b)
			p.Photo = hex.EncodeToString(sum[:6])
		}
	}
	p.Name = clip(in.Name, 30, p.Name)
	if slices.Contains(profileColors, in.Color) {
		p.Color = in.Color
	}
	err := a.store.update(func(c *Config) {
		for i := range c.Profiles {
			if c.Profiles[i].ID == p.ID {
				c.Profiles[i] = p
			}
		}
	})
	if err == nil && p.Photo == "" {
		os.Remove(a.photoPath(p))
	}
	a.saved(w, err)
}

func (a *App) getProfilePhoto(w http.ResponseWriter, r *http.Request) {
	p, ok := a.profile(r.PathValue("id"))
	b, err := os.ReadFile(a.photoPath(p))
	if !ok || p.Photo == "" || err != nil {
		fail(w, http.StatusNotFound, "No picture.")
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=31536000")
	w.Write(b)
}

func (a *App) removeProfile(w http.ResponseWriter, r *http.Request) {
	id, removed := r.PathValue("id"), false
	old, _ := a.profile(id)
	err := a.store.update(func(c *Config) {
		if len(c.Profiles) > 1 {
			n := len(c.Profiles)
			c.Profiles = slices.DeleteFunc(c.Profiles, func(p Profile) bool { return p.ID == id })
			removed = len(c.Profiles) < n
		}
	})
	if err == nil && !removed {
		fail(w, http.StatusBadRequest, "A host needs at least one profile.")
		return
	}
	if err == nil {
		os.Remove(a.photoPath(old))
		err = a.store.forgetPerson(id)
	}
	a.saved(w, err)
}

// useProfile sets who is using this device.
func (a *App) useProfile(w http.ResponseWriter, r *http.Request) {
	var in struct{ ID string }
	if !receive(w, r, &in) {
		return
	}
	if !slices.ContainsFunc(a.store.config().Profiles, func(p Profile) bool { return p.ID == in.ID }) {
		fail(w, http.StatusNotFound, "That profile was deleted.")
		return
	}
	me := deviceOf(r).ID
	a.saved(w, a.store.update(func(c *Config) {
		for i := range c.Devices {
			if c.Devices[i].ID == me {
				c.Devices[i].Profile = in.ID
			}
		}
	}))
}

// ---- Favorites and playlists ----

func (a *App) putFavorite(w http.ResponseWriter, r *http.Request) {
	var in struct{ On bool }
	id := r.PathValue("id")
	if !receive(w, r, &in) {
		return
	}
	if _, ok := a.lib.get(id); !ok {
		fail(w, http.StatusNotFound, "That file is no longer in the library.")
		return
	}
	a.saved(w, a.store.changePerson(a.profileOf(r), func(p *Person) {
		p.Favorites = slices.DeleteFunc(p.Favorites, func(f string) bool { return f == id })
		if in.On {
			p.Favorites = append(p.Favorites, id)
		}
	}))
}

func (a *App) putPlaylist(w http.ResponseWriter, r *http.Request) {
	var in Playlist
	if !receive(w, r, &in) {
		return
	}
	in.Name = clip(in.Name, 80, "New Playlist")
	if in.Items == nil {
		in.Items = []string{}
	}
	in.ID = r.PathValue("id") // empty when creating
	found := in.ID == ""
	if found {
		in.ID = rand.Text()[:10]
	}
	creating := found
	err := a.store.changePerson(a.profileOf(r), func(p *Person) {
		if creating {
			p.Playlists = append(p.Playlists, in)
			return
		}
		for i := range p.Playlists {
			if p.Playlists[i].ID == in.ID {
				p.Playlists[i], found = in, true
			}
		}
	})
	if err != nil {
		a.saved(w, err)
		return
	}
	if !found {
		fail(w, http.StatusNotFound, "That playlist was deleted.")
		return
	}
	send(w, in)
}

func (a *App) removePlaylist(w http.ResponseWriter, r *http.Request) {
	a.saved(w, a.store.changePerson(a.profileOf(r), func(p *Person) {
		p.Playlists = slices.DeleteFunc(p.Playlists, func(l Playlist) bool { return l.ID == r.PathValue("id") })
	}))
}

// ---- Adding files from another device ----

func (a *App) mayUpload(r *http.Request) bool {
	return deviceOf(r).Role == roleOwner || a.store.config().AllowUploads
}

// getUploadFolders names the hosted folders. Paired devices do not get to see full paths.
func (a *App) getUploadFolders(w http.ResponseWriter, r *http.Request) {
	if !a.mayUpload(r) {
		fail(w, http.StatusForbidden, "The host’s owner has not turned on adding files from other devices.")
		return
	}
	names := []string{}
	for _, f := range a.store.config().Folders {
		names = append(names, filepath.Base(f))
	}
	send(w, names)
}

func (a *App) upload(w http.ResponseWriter, r *http.Request) {
	if !a.mayUpload(r) {
		fail(w, http.StatusForbidden, "The host’s owner has not turned on adding files from other devices.")
		return
	}
	folders := a.store.config().Folders
	at, err := strconv.Atoi(r.URL.Query().Get("folder"))
	if err != nil || at < 0 || at >= len(folders) {
		fail(w, http.StatusBadRequest, "Choose a folder on the host.")
		return
	}
	name, ok := safeName(r.URL.Query().Get("name"))
	if !ok {
		fail(w, http.StatusBadRequest, "Only video, audio, subtitle and lyrics files can be added.")
		return
	}
	// The name starts with a dot until the file is complete, so a scan never lists half of it.
	tmp, err := os.CreateTemp(folders[at], ".playloft-*")
	if err != nil {
		log.Printf("cannot write to %s: %v", folders[at], err)
		fail(w, http.StatusInternalServerError, "The host cannot write to that folder.")
		return
	}
	defer os.Remove(tmp.Name()) // does nothing once it has its real name
	_, err = io.Copy(tmp, r.Body)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		os.Chmod(tmp.Name(), 0o644)
		err = placeFile(tmp.Name(), filepath.Join(folders[at], name))
	}
	if err != nil {
		log.Printf("upload of %s failed: %v", name, err)
		fail(w, http.StatusInternalServerError, "The file did not arrive in full. Check the space on the host’s drive, then try again.")
		return
	}
	go a.refresh()
	w.WriteHeader(http.StatusNoContent)
}

// placeFile never replaces a file: "Song.mp3" becomes "Song (2).mp3" when it exists.
func placeFile(from, to string) error {
	ext := filepath.Ext(to)
	base := strings.TrimSuffix(to, ext)
	for i := 1; i < 1000; i++ {
		p := to
		if i > 1 {
			p = base + " (" + strconv.Itoa(i) + ")" + ext
		}
		// Claiming the name first keeps two uploads from picking the same one.
		f, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return err
		}
		f.Close()
		if err := os.Rename(from, p); err != nil {
			os.Remove(p) // the empty file made just above
			return err
		}
		return nil
	}
	return errors.New("too many files with that name")
}

func safeName(s string) (string, bool) {
	if i := strings.LastIndexAny(s, `/\`); i >= 0 {
		s = s[i+1:]
	}
	s = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune(`<>:"|?*`, r) {
			return '_'
		}
		return r
	}, s)
	s = strings.TrimLeft(strings.TrimSpace(s), ".")
	ext := strings.ToLower(filepath.Ext(s))
	_, media := mediaTypes[ext]
	base := strings.TrimSuffix(s, filepath.Ext(s))
	if rs := []rune(base); len(rs) > 150 {
		base = string(rs[:150])
	}
	base = strings.TrimRight(base, " .")
	switch strings.ToUpper(strings.SplitN(base, ".", 2)[0]) {
	case "", "CON", "PRN", "AUX", "NUL", "COM1", "COM2", "COM3", "COM4", "LPT1", "LPT2", "LPT3": // names Windows reserves
		base = "_" + base
	}
	return base + ext, (media || ext == ".srt" || ext == ".vtt" || ext == ".lrc") && base != "_"
}
