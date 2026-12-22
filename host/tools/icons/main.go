// Draws every Playloft icon from one shape. Run from host/: go run ./tools/icons
package main

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
)

var (
	wall  = color.NRGBA{0x0f, 0x5c, 0x4a, 255}
	cream = color.NRGBA{0xff, 0xe9, 0xc7, 255}
	lamp  = color.NRGBA{0xe4, 0x57, 0x2e, 255}
)

type point struct{ x, y float64 }

var (
	house = []point{{.50, .22}, {.80, .47}, {.80, .76}, {.20, .76}, {.20, .47}}
	play  = []point{{.43, .435}, {.625, .56}, {.43, .685}}
)

// distance to a polygon's edge, negative inside it.
func distance(p point, v []point) float64 {
	d, s := math.Inf(1), 1.0
	for i, j := 0, len(v)-1; i < len(v); i, j = i+1, i {
		ex, ey := v[j].x-v[i].x, v[j].y-v[i].y
		wx, wy := p.x-v[i].x, p.y-v[i].y
		k := math.Max(0, math.Min(1, (wx*ex+wy*ey)/(ex*ex+ey*ey)))
		d = math.Min(d, math.Hypot(wx-ex*k, wy-ey*k))
		a, b, c := p.y >= v[i].y, p.y < v[j].y, ex*wy > ey*wx
		if a && b && c || !a && !b && !c {
			s = -s
		}
	}
	return s * d
}

// at gives the colour at a point in the unit square: a loft with a play button for its window.
func at(x, y, corner float64) color.NRGBA {
	dx, dy := math.Max(math.Abs(x-.5)-(.5-corner), 0), math.Max(math.Abs(y-.5)-(.5-corner), 0)
	if math.Hypot(dx, dy) > corner && corner > 0 {
		return color.NRGBA{}
	}
	p := point{x, y}
	if distance(p, play) < .03 {
		return lamp
	}
	if distance(p, house) < .035 {
		return cream
	}
	return wall
}

func draw(n int, corner float64) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	const s = 6
	for py := range n {
		for px := range n {
			var r, g, b, al float64
			for i := range s * s {
				c := at((float64(px)+(float64(i%s)+.5)/s)/float64(n), (float64(py)+(float64(i/s)+.5)/s)/float64(n), corner)
				w := float64(c.A)
				r, g, b, al = r+float64(c.R)*w, g+float64(c.G)*w, b+float64(c.B)*w, al+w
			}
			if al > 0 {
				img.SetNRGBA(px, py, color.NRGBA{uint8(r/al + .5), uint8(g/al + .5), uint8(b/al + .5), uint8(al/(s*s) + .5)})
			}
		}
	}
	return img
}

func encode(n int, corner float64) []byte {
	var b bytes.Buffer
	if err := png.Encode(&b, draw(n, corner)); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func save(path string, b []byte) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		panic(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		panic(err)
	}
}

func ico(sizes ...int) []byte {
	var head, body bytes.Buffer
	binary.Write(&head, binary.LittleEndian, []uint16{0, 1, uint16(len(sizes))})
	off := 6 + 16*len(sizes)
	for _, n := range sizes {
		p := encode(n, .22)
		head.Write([]byte{byte(n % 256), byte(n % 256), 0, 0})
		binary.Write(&head, binary.LittleEndian, []uint16{1, 32})
		binary.Write(&head, binary.LittleEndian, []uint32{uint32(len(p)), uint32(off)})
		off += len(p)
		body.Write(p)
	}
	return append(head.Bytes(), body.Bytes()...)
}

func main() {
	save("icons/tray.ico", ico(16, 24, 32, 48, 256))
	save("icons/tray.png", encode(64, .22))
	save("../web/public/icon-192.png", encode(192, .22))
	save("../web/public/icon-512.png", encode(512, .22))
	save("../web/public/apple-touch-icon.png", encode(180, 0)) // iOS rounds these itself
	save("../ios/Playloft/Assets.xcassets/AppIcon.appiconset/icon-1024.png", opaque(1024))
}

// opaque drops the alpha channel, which Apple rejects in app icons.
func opaque(n int) []byte {
	src := draw(n, 0)
	dst := image.NewRGBA(src.Bounds())
	copy(dst.Pix, src.Pix)
	var b bytes.Buffer
	if err := png.Encode(&b, dst); err != nil {
		panic(err)
	}
	return b.Bytes()
}
