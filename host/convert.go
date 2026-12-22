package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Converter runs ffmpeg for files that a device cannot play as they are. Video is
// made in short pieces (HLS) while it plays, so watching starts within seconds and
// seeking works. Without ffmpeg everything else still works.
type Converter struct {
	ffmpeg string
	dir    string

	mu     sync.Mutex
	jobs   map[string]*job
	probes map[string]Probe
	single map[string]*sync.Mutex // one conversion of the same file at a time
}

type Probe struct {
	Converter bool    `json:"converter"`
	Duration  float64 `json:"duration"`
	Video     string  `json:"video"`
	Audio     string  `json:"audio"`
	Height    int     `json:"height"`
	Subtitles bool    `json:"subtitles"` // has a text subtitle track inside

	subtitle int
}

type job struct {
	cancel  context.CancelFunc
	done    chan struct{}
	err     error
	next    int // first piece that is not written yet
	asked   int // latest piece a player wanted
	used    time.Time
	stopped bool
}

const (
	pieceSeconds = 4
	maxJobs      = 3
	runAhead     = 45 // pieces to prepare beyond the one being watched
)

var heights = map[int]string{1080: "6M", 720: "3M", 480: "1200k"}

func newConverter(dataDir string) *Converter {
	c := &Converter{dir: filepath.Join(dataDir, "convert"), jobs: map[string]*job{}, probes: map[string]Probe{}, single: map[string]*sync.Mutex{}}
	os.RemoveAll(c.dir) // leftovers from the last run
	exe := "ffmpeg"
	if self, err := os.Executable(); err == nil {
		for _, n := range []string{"ffmpeg.exe", "ffmpeg"} {
			if p := filepath.Join(filepath.Dir(self), n); fileExists(p) {
				exe = p
				break
			}
		}
	}
	if p, err := exec.LookPath(exe); err == nil {
		c.ffmpeg = p
	} else {
		log.Print("ffmpeg was not found, so files play only on devices that support their format")
	}
	go func() {
		for range time.Tick(5 * time.Second) {
			c.tidy()
		}
	}()
	return c
}

// input limits ffmpeg to plain media files: some formats can point at other files or at the network.
func input(p string) []string {
	protocols, from := "file", "file:"+p
	if strings.HasPrefix(p, "http://127.0.0.1:") { // a plugin's stream, passed on by this host
		protocols, from = "http,tcp", p
	}
	return []string{"-protocol_whitelist", protocols, "-format_whitelist",
		"mov,mp4,m4a,matroska,webm,avi,mpeg,mpegts,mpegvideo,asf,flv,ogg,mp3,aac,flac,wav,aiff", "-i", from}
}

func (c *Converter) command(ctx context.Context, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.ffmpeg, append([]string{"-nostdin", "-hide_banner", "-y"}, args...)...)
	hideWindow(cmd)
	cmd.WaitDelay = 3 * time.Second
	return cmd
}

var (
	probeDuration = regexp.MustCompile(`Duration: (\d+):(\d\d):(\d\d(?:\.\d+)?)`)
	probeStream   = regexp.MustCompile(`Stream #0:\d+.*?: (Video|Audio|Subtitle): (\w+)(.*)`)
	probeSize     = regexp.MustCompile(`, (\d{2,5})x(\d{2,5})`)
	textSubtitles = map[string]bool{"subrip": true, "ass": true, "ssa": true, "mov_text": true, "webvtt": true, "text": true}
)

func (c *Converter) probe(ctx context.Context, it Item) Probe {
	if c == nil || c.ffmpeg == "" {
		return Probe{}
	}
	key := it.ID + it.Modified.String()
	c.mu.Lock()
	p, ok := c.probes[key]
	c.mu.Unlock()
	if ok {
		return p
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	out, _ := c.command(ctx, input(it.path)...).CombinedOutput() // "no output file" is the expected complaint
	if ctx.Err() != nil {
		return Probe{Converter: true}
	}
	p = parseProbe(string(out))
	c.mu.Lock()
	c.probes[key] = p
	c.mu.Unlock()
	return p
}

func parseProbe(s string) Probe {
	p := Probe{Converter: true}
	if m := probeDuration.FindStringSubmatch(s); m != nil {
		h, _ := strconv.ParseFloat(m[1], 64)
		mi, _ := strconv.ParseFloat(m[2], 64)
		sec, _ := strconv.ParseFloat(m[3], 64)
		p.Duration = h*3600 + mi*60 + sec
	}
	subs := 0
	for _, m := range probeStream.FindAllStringSubmatch(s, -1) {
		switch {
		case m[1] == "Video" && p.Video == "" && !strings.Contains(m[3], "attached pic"):
			p.Video = m[2]
			if z := probeSize.FindStringSubmatch(m[3]); z != nil {
				p.Height, _ = strconv.Atoi(z[2])
			}
		case m[1] == "Audio" && p.Audio == "":
			p.Audio = m[2]
		case m[1] == "Subtitle":
			if textSubtitles[m[2]] && !p.Subtitles {
				p.Subtitles, p.subtitle = true, subs
			}
			subs++
		}
	}
	return p
}

// ---- Video in pieces ----

func playlist(duration float64) string {
	var b strings.Builder
	fmt.Fprintf(&b, "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n", pieceSeconds)
	for i := 0; float64(i*pieceSeconds) < duration-0.05; i++ {
		fmt.Fprintf(&b, "#EXTINF:%.3f,\n%d.ts\n", math.Min(pieceSeconds, duration-float64(i*pieceSeconds)), i)
	}
	b.WriteString("#EXT-X-ENDLIST\n")
	return b.String()
}

func (c *Converter) start(it Item, height, piece int, dir string) *job {
	ctx, cancel := context.WithCancel(context.Background())
	j := &job{cancel: cancel, done: make(chan struct{}), next: piece, asked: piece, used: time.Now()}
	at := strconv.Itoa(piece * pieceSeconds)
	args := append([]string{"-loglevel", "error", "-ss", at}, input(it.path)...)
	args = append(args,
		"-map", "0:V:0", "-map", "0:a:0?", "-sn", "-dn",
		"-c:v", "libx264", "-preset", "veryfast", "-crf", "22", "-maxrate", heights[height], "-bufsize", heights[height],
		"-pix_fmt", "yuv420p", "-vf", fmt.Sprintf("scale=-2:'trunc(min(%d,ih)/2)*2'", height),
		"-sc_threshold", "0", "-force_key_frames", fmt.Sprintf("expr:gte(t,n_forced*%d)", pieceSeconds),
		"-c:a", "aac", "-b:a", "160k", "-ac", "2",
		"-output_ts_offset", at, "-muxdelay", "0",
		"-f", "hls", "-hls_time", strconv.Itoa(pieceSeconds), "-hls_list_size", "0", "-hls_flags", "temp_file",
		"-start_number", strconv.Itoa(piece), "-hls_segment_filename", filepath.Join(dir, "%d.ts"), filepath.Join(dir, "run.m3u8"))
	cmd := c.command(ctx, args...)
	var said strings.Builder
	cmd.Stderr = &said
	go func() {
		err := cmd.Run()
		if err != nil && ctx.Err() == nil {
			j.err = fmt.Errorf("%w: %s", err, strings.TrimSpace(said.String()))
			log.Printf("converting %s failed: %v", it.path, j.err)
		}
		cancel()
		close(j.done)
	}()
	return j
}

func (j *job) finished() bool {
	select {
	case <-j.done:
		return true
	default:
		return false
	}
}

func (j *job) advance(dir string) {
	for fileExists(filepath.Join(dir, strconv.Itoa(j.next)+".ts")) {
		j.next++
	}
}

// piece returns the file for one stretch of video, converting from there when it is not ready.
func (c *Converter) piece(ctx context.Context, it Item, height, n int, session string) (string, error) {
	if c.ffmpeg == "" {
		return "", errors.New("no converter")
	}
	key := fmt.Sprintf("%s-%d-%s", it.ID, height, session)
	dir := filepath.Join(c.dir, key)
	file := filepath.Join(dir, strconv.Itoa(n)+".ts")
	deadline := time.Now().Add(45 * time.Second)
	for {
		c.mu.Lock()
		j := c.jobs[key]
		if j != nil {
			j.used, j.asked = time.Now(), n
			j.advance(dir)
		}
		if fileExists(file) {
			c.mu.Unlock()
			return file, nil
		}
		if j != nil && j.finished() && j.err != nil && n >= j.next {
			err := j.err
			c.mu.Unlock()
			return "", err
		}
		if j == nil || j.finished() || n < j.next || n > j.next+6 {
			if j != nil {
				j.cancel()
				<-j.done
			}
			c.makeRoom(key)
			if err := os.MkdirAll(dir, 0o700); err != nil {
				c.mu.Unlock()
				return "", err
			}
			c.jobs[key] = c.start(it, height, n, dir)
		}
		c.mu.Unlock()
		if time.Now().After(deadline) {
			return "", errors.New("the host took too long")
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(80 * time.Millisecond):
		}
	}
}

// makeRoom stops the conversion that was watched longest ago when too many run at once.
func (c *Converter) makeRoom(keep string) {
	running, oldest := 0, ""
	for k, j := range c.jobs {
		if k == keep || j.finished() {
			continue
		}
		running++
		if oldest == "" || j.used.Before(c.jobs[oldest].used) {
			oldest = k
		}
	}
	if running >= maxJobs {
		c.jobs[oldest].cancel()
	}
}

// tidy pauses work nobody is waiting for and deletes pieces nobody watches any more.
func (c *Converter) tidy() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, j := range c.jobs {
		dir := filepath.Join(c.dir, k)
		j.advance(dir)
		idle := time.Since(j.used)
		if !j.finished() && (idle > 90*time.Second || j.next > j.asked+runAhead) {
			j.cancel()
		}
		if j.finished() && idle > 30*time.Minute {
			os.RemoveAll(dir)
			delete(c.jobs, k)
		}
	}
}

func (c *Converter) stop() {
	c.mu.Lock()
	for _, j := range c.jobs {
		j.cancel()
		<-j.done
	}
	c.mu.Unlock()
	os.RemoveAll(c.dir)
}

// ---- Whole files ----

// file makes one converted file and keeps it: an MP3, or subtitles taken out of a video.
func (c *Converter) file(ctx context.Context, it Item, ext string, args ...string) (string, error) {
	if c == nil || c.ffmpeg == "" {
		return "", errors.New("no converter")
	}
	name := it.ID + "-" + it.Modified.UTC().Format("20060102150405") + ext
	out := filepath.Join(c.dir, "files", name)
	c.mu.Lock()
	m := c.single[name]
	if m == nil {
		m = &sync.Mutex{}
		c.single[name] = m
	}
	c.mu.Unlock()
	m.Lock()
	defer m.Unlock()
	if fileExists(out) {
		return out, nil
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o700); err != nil {
		return "", err
	}
	tmp := out + ".part" + ext
	all := append(append([]string{"-loglevel", "error"}, input(it.path)...), args...)
	if b, err := c.command(ctx, append(all, tmp)...).CombinedOutput(); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("%w: %s", err, b)
	}
	return out, os.Rename(tmp, out)
}

func (c *Converter) mp3(ctx context.Context, it Item) (string, error) {
	return c.file(ctx, it, ".mp3", "-map", "0:a:0", "-c:a", "libmp3lame", "-b:a", "256k")
}

func (c *Converter) poster(ctx context.Context, it Item, out string) error {
	at := math.Min(c.probe(ctx, it).Duration*0.15, 240)
	args := append([]string{"-loglevel", "error", "-ss", strconv.FormatFloat(at, 'f', 2, 64)}, input(it.path)...)
	// "thumbnail" picks the most typical of a second's frames, which avoids black ones.
	b, err := c.command(ctx, append(args, "-map", "0:V:0", "-vf", "thumbnail=30,scale=640:-2", "-frames:v", "1", "-q:v", "4", "-update", "1", out)...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%w: %s", err, b)
	}
	if !fileExists(out) {
		return errors.New("no picture")
	}
	return nil
}

// pour converts to the end and writes as it goes, for downloads and for TVs that want one stream.
func (c *Converter) pour(ctx context.Context, w io.Writer, it Item, format string) error {
	args := append([]string{"-loglevel", "error"}, input(it.path)...)
	args = append(args, "-map", "0:V:0", "-map", "0:a:0?", "-sn", "-dn", "-c:v", "libx264", "-preset", "veryfast", "-crf", "22",
		"-pix_fmt", "yuv420p", "-vf", "scale=-2:'trunc(min(1080,ih)/2)*2'", "-c:a", "aac", "-b:a", "160k", "-ac", "2", "-f", format)
	if format == "mp4" {
		args = append(args, "-movflags", "frag_keyframe+empty_moov+default_base_moof")
	}
	cmd := c.command(ctx, append(args, "pipe:1")...)
	cmd.Stdout = w
	return cmd.Run()
}

// ---- HTTP ----

var sessionName = regexp.MustCompile(`^[a-z0-9]{1,16}$`)

func (a *App) getProbe(w http.ResponseWriter, r *http.Request) {
	it, ok := a.find(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusNotFound, "That file is no longer in the library.")
		return
	}
	send(w, a.conv.probe(r.Context(), it))
}

// hls serves /api/hls/{id}/{height}/{session}/{file}.
func (a *App) hls(w http.ResponseWriter, r *http.Request) {
	it, ok := a.find(r.PathValue("id"))
	height, _ := strconv.Atoi(r.PathValue("height"))
	if !ok || heights[height] == "" || !sessionName.MatchString(r.PathValue("session")) {
		fail(w, http.StatusNotFound, "That file is no longer in the library.")
		return
	}
	a.serveHLS(w, r, it, height, r.PathValue("session"), r.PathValue("file"))
}

func (a *App) serveHLS(w http.ResponseWriter, r *http.Request, it Item, height int, session, name string) {
	p := a.conv.probe(r.Context(), it)
	w.Header().Set("Cache-Control", "no-store")
	if name == "index.m3u8" {
		if p.Duration <= 0 || p.Video == "" {
			fail(w, http.StatusUnprocessableEntity, "The host cannot convert this file.")
			return
		}
		w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
		io.WriteString(w, playlist(p.Duration))
		return
	}
	n, err := strconv.Atoi(strings.TrimSuffix(name, ".ts"))
	if err != nil || n < 0 || float64(n*pieceSeconds) >= p.Duration {
		fail(w, http.StatusNotFound, "Not found.")
		return
	}
	file, err := a.conv.piece(r.Context(), it, height, n, session)
	if err != nil {
		fail(w, http.StatusInternalServerError, "The host could not convert this file.")
		return
	}
	w.Header().Set("Content-Type", "video/mp2t")
	http.ServeFile(w, r, file)
}
