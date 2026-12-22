package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
)

func pack(b []byte, level int) []byte {
	var out bytes.Buffer
	z, _ := gzip.NewWriterLevel(&out, level)
	z.Write(b)
	z.Close()
	return out.Bytes()
}

func takesGzip(r *http.Request) bool {
	return strings.Contains(r.Header.Get("Accept-Encoding"), "gzip")
}

// sendPacked is send for the long answers: compressed, and left out altogether when
// the device says it already has this very one.
func sendPacked(w http.ResponseWriter, r *http.Request, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		fail(w, http.StatusInternalServerError, "The host could not put its answer together.")
		return
	}
	sum := sha256.Sum256(b)
	tag := `"` + hex.EncodeToString(sum[:12]) + `"`
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("ETag", tag)
	h.Set("Vary", "Accept-Encoding")
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", "application/json")
	if len(b) > 1400 && takesGzip(r) {
		h.Set("Content-Encoding", "gzip")
		b = pack(b, gzip.BestSpeed)
	}
	w.Write(b)
}

// packedFiles holds the interface's scripts and styles, compressed once.
var packedFiles sync.Map

func packedFile(name string, b []byte) []byte {
	if got, ok := packedFiles.Load(name); ok {
		return got.([]byte)
	}
	out := pack(b, gzip.BestCompression)
	packedFiles.Store(name, out)
	return out
}

// pictureCache keeps the posters that plugins link to, so that a second device, or a
// second look, does not wait for the internet again.
type pictureCache struct {
	mu    sync.Mutex
	size  int
	items map[string]picture
}

type picture struct {
	mime string
	data []byte
}

const pictureRoom = 48 << 20

func (c *pictureCache) get(key string) (picture, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, ok := c.items[key]
	return p, ok
}

func (c *pictureCache) put(key string, p picture) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, ok := c.items[key]; ok || len(p.data) > 4<<20 {
		return
	}
	if c.items == nil {
		c.items = map[string]picture{}
	}
	for k, old := range c.items { // any will do: they are quick to fetch again
		if c.size+len(p.data) <= pictureRoom {
			break
		}
		c.size -= len(old.data)
		delete(c.items, k)
	}
	c.items[key] = p
	c.size += len(p.data)
}
