package main

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSendPacked(t *testing.T) {
	v := map[string]string{"long": strings.Repeat("playloft ", 500)}
	ask := func(head ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/", nil)
		for i := 0; i < len(head); i += 2 {
			r.Header.Set(head[i], head[i+1])
		}
		w := httptest.NewRecorder()
		sendPacked(w, r, v)
		return w
	}
	plain := ask()
	if plain.Header().Get("Content-Encoding") != "" || !json.Valid(plain.Body.Bytes()) {
		t.Error("a device that cannot unpack got something packed")
	}
	small := ask("Accept-Encoding", "gzip, br")
	if small.Body.Len() >= plain.Body.Len()/10 {
		t.Errorf("packed %d into %d", plain.Body.Len(), small.Body.Len())
	}
	z, err := gzip.NewReader(small.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(z); string(b) != plain.Body.String() {
		t.Error("it unpacks to something else")
	}
	tag := plain.Header().Get("ETag")
	if w := ask("If-None-Match", tag); w.Code != http.StatusNotModified || w.Body.Len() != 0 {
		t.Errorf("the same answer was sent again: %d", w.Code)
	}
	v["long"] += "!"
	if w := ask("If-None-Match", tag); w.Code != 200 {
		t.Errorf("a new answer was held back: %d", w.Code)
	}
}

func TestPictureCache(t *testing.T) {
	c := &pictureCache{}
	for i := range 40 {
		c.put(string(rune('a'+i)), picture{"image/png", make([]byte, 3<<20)})
	}
	total := 0
	for _, p := range c.items {
		total += len(p.data)
	}
	if total != c.size || total > pictureRoom || total < pictureRoom/2 {
		t.Errorf("holds %d, counts %d", total, c.size)
	}
	c.put("huge", picture{"image/png", make([]byte, 5<<20)})
	if _, ok := c.get("huge"); ok {
		t.Error("kept a huge picture")
	}
}

func TestUnchangedLibraryIsNotSentAgain(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	id := r.itemID()
	root := t.TempDir()
	for i := range 30 {
		os.WriteFile(filepath.Join(root, fmt.Sprintf("clip %d.mp4", i)), []byte("x"), 0o600)
	}
	if err := r.app.store.update(func(c *Config) { c.Folders = append(c.Folders, root) }); err != nil {
		t.Fatal(err)
	}
	r.app.lib.scan()
	phone, _ := r.app.store.addDevice("phone", roleViewer)
	res, _ := r.do("GET", "/api/library", phone, "")
	tag := res.Header.Get("ETag")
	for range 5 {
		r.want(304, "GET", "/api/library", phone, "", "If-None-Match", tag)
	}
	r.want(204, "PUT", "/api/progress/"+id, phone, `{"position":7,"duration":10}`)
	r.want(200, "GET", "/api/library", phone, "", "If-None-Match", tag)
}
