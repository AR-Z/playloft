package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/grandcat/zeroconf"
)

// Playing on a TV: Chromecast and Google TV, and the DLNA renderers built into most
// other TVs. The TV fetches the file from this host with a one-off address.

type TV struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Kind    string `json:"kind"` // "Chromecast" or "DLNA"
	address string // host:port, or the control URL
}

type tvMedia struct {
	url, mime, title string
	at               float64
	video            bool
}

type tvStatus struct {
	State    string  `json:"state"` // "playing", "paused", "loading" or "stopped"
	Position float64 `json:"position"`
	Duration float64 `json:"duration"`
}

type remote interface {
	play(tvMedia) error
	do(action string, position float64) error
	status() (tvStatus, error)
	close()
}

type TVs struct {
	mu      sync.Mutex
	known   map[string]TV
	tickets map[string]ticket
	current map[string]*showing // by TV
}

type ticket struct {
	item    Item
	expires time.Time
}

type showing struct {
	tv     TV
	item   Item
	ticket string
	remote remote
}

func newTVs() *TVs {
	return &TVs{known: map[string]TV{}, tickets: map[string]ticket{}, current: map[string]*showing{}}
}

func (t *TVs) find(ctx context.Context) []TV {
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	var mu sync.Mutex
	out := []TV{}
	add := func(tv TV) {
		mu.Lock()
		defer mu.Unlock()
		if !slices.ContainsFunc(out, func(o TV) bool { return o.ID == tv.ID }) {
			out = append(out, tv)
		}
	}
	wg.Go(func() { findCasts(ctx, add) })
	wg.Go(func() { findRenderers(ctx, add) })
	wg.Wait()
	slices.SortFunc(out, func(a, b TV) int { return strings.Compare(a.Name, b.Name) })
	t.mu.Lock()
	for _, tv := range out {
		t.known[tv.ID] = tv
	}
	t.mu.Unlock()
	return out
}

func (t *TVs) stop(id string) {
	t.mu.Lock()
	s := t.current[id]
	delete(t.current, id)
	if s != nil {
		delete(t.tickets, s.ticket)
	}
	t.mu.Unlock()
	if s != nil {
		s.remote.do("stop", 0)
		s.remote.close()
	}
}

// ---- Chromecast: length-prefixed messages over TLS, JSON inside ----

func findCasts(ctx context.Context, add func(TV)) {
	res, err := zeroconf.NewResolver(nil)
	if err != nil {
		return
	}
	found := make(chan *zeroconf.ServiceEntry)
	if res.Browse(ctx, "_googlecast._tcp", "local.", found) != nil {
		return
	}
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-found:
			if !ok {
				return
			}
			if len(e.AddrIPv4) == 0 {
				continue
			}
			name, id := e.Instance, e.Instance
			for _, kv := range e.Text {
				if v, ok := strings.CutPrefix(kv, "fn="); ok {
					name = v
				}
				if v, ok := strings.CutPrefix(kv, "id="); ok {
					id = v
				}
			}
			add(TV{"cast-" + id, name, "Chromecast", net.JoinHostPort(e.AddrIPv4[0].String(), strconv.Itoa(e.Port))})
		}
	}
}

const (
	castConnection = "urn:x-cast:com.google.cast.tp.connection"
	castHeartbeat  = "urn:x-cast:com.google.cast.tp.heartbeat"
	castReceiver   = "urn:x-cast:com.google.cast.receiver"
	castMedia      = "urn:x-cast:com.google.cast.media"
)

type castMessage struct{ source, dest, space, body string }

// The message is a small protobuf with six fields, written by hand here.
func (m castMessage) encode() []byte {
	b := []byte{0x08, 0} // protocol version 0
	for i, s := range []string{m.source, m.dest, m.space} {
		b = append(b, byte(i+2)<<3|2)
		b = binary.AppendUvarint(b, uint64(len(s)))
		b = append(b, s...)
	}
	b = append(b, 5<<3, 0) // the payload is text
	b = append(b, 6<<3|2)
	b = binary.AppendUvarint(b, uint64(len(m.body)))
	b = append(b, m.body...)
	return append(binary.BigEndian.AppendUint32(nil, uint32(len(b))), b...)
}

func readCast(r io.Reader) (m castMessage, err error) {
	var head [4]byte
	if _, err = io.ReadFull(r, head[:]); err != nil {
		return
	}
	n := binary.BigEndian.Uint32(head[:])
	if n > 1<<20 {
		return m, errors.New("message too large")
	}
	b := make([]byte, n)
	if _, err = io.ReadFull(r, b); err != nil {
		return
	}
	for len(b) > 0 {
		tag, k := binary.Uvarint(b)
		if k <= 0 {
			return m, errors.New("bad message")
		}
		v, k2 := binary.Uvarint(b[k:])
		if k2 <= 0 {
			return m, errors.New("bad message")
		}
		b = b[k+k2:]
		if tag&7 != 2 {
			continue
		}
		if v > uint64(len(b)) {
			return m, errors.New("bad message")
		}
		s := string(b[:v])
		b = b[v:]
		switch tag >> 3 {
		case 2:
			m.source = s
		case 3:
			m.dest = s
		case 4:
			m.space = s
		case 6:
			m.body = s
		}
	}
	return m, nil
}

type cast struct {
	conn      net.Conn
	mu        sync.Mutex
	request   int
	transport string
	session   string
	media     int
	last      tvStatus
	lastAt    time.Time
	err       error
	changed   chan struct{}
}

func dialCast(address string) (*cast, error) {
	// Chromecasts sign their own certificates, so there is no name to check.
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: 5 * time.Second}, "tcp", address, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		return nil, err
	}
	c := &cast{conn: conn, last: tvStatus{State: "loading"}, changed: make(chan struct{}, 1)}
	go c.listen()
	return c, c.send("receiver-0", castConnection, map[string]any{"type": "CONNECT"})
}

func (c *cast) send(dest, space string, body map[string]any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.err != nil {
		return c.err
	}
	if space == castReceiver || space == castMedia {
		c.request++
		body["requestId"] = c.request
	}
	b, _ := json.Marshal(body)
	c.conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err := c.conn.Write(castMessage{"sender-0", dest, space, string(b)}.encode())
	return err
}

func (c *cast) listen() {
	r := bufio.NewReader(c.conn)
	for {
		m, err := readCast(r)
		if err != nil {
			c.mu.Lock()
			c.err = errors.New("the TV disconnected")
			c.last.State = "stopped"
			c.mu.Unlock()
			c.poke()
			return
		}
		var body struct {
			Type   string
			Status json.RawMessage
		}
		if json.Unmarshal([]byte(m.body), &body) != nil {
			continue
		}
		switch body.Type {
		case "PING":
			c.send(m.source, castHeartbeat, map[string]any{"type": "PONG"})
		case "RECEIVER_STATUS":
			var s struct {
				Applications []struct{ AppID, SessionID, TransportID string }
			}
			json.Unmarshal(body.Status, &s)
			c.mu.Lock()
			for _, app := range s.Applications {
				if app.AppID == "CC1AD845" {
					c.transport, c.session = app.TransportID, app.SessionID
				}
			}
			c.mu.Unlock()
		case "MEDIA_STATUS":
			var s []struct {
				MediaSessionID int
				PlayerState    string
				IdleReason     string
				CurrentTime    float64
				Media          struct{ Duration float64 }
			}
			if json.Unmarshal(body.Status, &s) != nil || len(s) == 0 {
				continue
			}
			c.mu.Lock()
			c.media = s[0].MediaSessionID
			c.last.Position, c.lastAt = s[0].CurrentTime, time.Now()
			if s[0].Media.Duration > 0 {
				c.last.Duration = s[0].Media.Duration
			}
			c.last.State = map[string]string{"PLAYING": "playing", "PAUSED": "paused", "BUFFERING": "loading", "LOADING": "loading"}[s[0].PlayerState]
			if c.last.State == "" {
				c.last.State = "stopped"
			}
			c.mu.Unlock()
		case "LOAD_FAILED", "LAUNCH_ERROR":
			c.mu.Lock()
			c.err = errors.New("the TV could not play this")
			c.mu.Unlock()
		}
		c.poke()
	}
}

func (c *cast) poke() {
	select {
	case c.changed <- struct{}{}:
	default:
	}
}

func (c *cast) wait(ok func() bool) error {
	end := time.After(15 * time.Second)
	for {
		c.mu.Lock()
		done, err := ok(), c.err
		c.mu.Unlock()
		if done || err != nil {
			return err
		}
		select {
		case <-c.changed:
		case <-end:
			return errors.New("the TV did not answer")
		}
	}
}

func (c *cast) play(m tvMedia) error {
	if err := c.send("receiver-0", castReceiver, map[string]any{"type": "LAUNCH", "appId": "CC1AD845"}); err != nil {
		return err
	}
	if err := c.wait(func() bool { return c.transport != "" }); err != nil {
		return err
	}
	if err := c.send(c.transport, castConnection, map[string]any{"type": "CONNECT"}); err != nil {
		return err
	}
	kind := 3 // a music track
	if m.video {
		kind = 1 // a movie
	}
	err := c.send(c.transport, castMedia, map[string]any{"type": "LOAD", "sessionId": c.session, "autoplay": true, "currentTime": m.at,
		"media": map[string]any{"contentId": m.url, "contentType": m.mime, "streamType": "BUFFERED", "hlsSegmentFormat": "ts",
			"metadata": map[string]any{"metadataType": kind, "title": m.title}}})
	if err != nil {
		return err
	}
	return c.wait(func() bool { return c.media != 0 })
}

func (c *cast) do(action string, position float64) error {
	c.mu.Lock()
	media, to, session := c.media, c.transport, c.session
	c.mu.Unlock()
	switch action {
	case "pause", "resume", "seek":
		msg := map[string]any{"type": map[string]string{"pause": "PAUSE", "resume": "PLAY", "seek": "SEEK"}[action], "mediaSessionId": media}
		if action == "seek" {
			msg["currentTime"] = position
		}
		return c.send(to, castMedia, msg)
	case "stop":
		return c.send("receiver-0", castReceiver, map[string]any{"type": "STOP", "sessionId": session})
	}
	return errors.New("unknown action")
}

func (c *cast) status() (tvStatus, error) {
	c.mu.Lock()
	s, err, at, to := c.last, c.err, c.lastAt, c.transport
	c.mu.Unlock()
	if s.State == "playing" { // the TV reports changes only, so count on from the last one
		s.Position += time.Since(at).Seconds()
	}
	if err == nil && time.Since(at) > 5*time.Second {
		c.send(to, castMedia, map[string]any{"type": "GET_STATUS"})
	}
	return s, err
}

func (c *cast) close() { c.conn.Close() }

// ---- DLNA ----

func findRenderers(ctx context.Context, add func(TV)) {
	conn, err := net.ListenPacket("udp4", ":0")
	if err != nil {
		return
	}
	defer conn.Close()
	deadline, _ := ctx.Deadline()
	conn.SetDeadline(deadline)
	group := &net.UDPAddr{IP: net.IPv4(239, 255, 255, 250), Port: 1900}
	ask := "M-SEARCH * HTTP/1.1\r\nHOST: 239.255.255.250:1900\r\nMAN: \"ssdp:discover\"\r\nMX: 2\r\nST: urn:schemas-upnp-org:service:AVTransport:1\r\n\r\n"
	conn.WriteTo([]byte(ask), group)
	conn.WriteTo([]byte(ask), group) // UDP gets lost now and then
	var wg sync.WaitGroup
	defer wg.Wait()
	seen := map[string]bool{}
	buf := make([]byte, 4096)
	for {
		n, from, err := conn.ReadFrom(buf)
		if err != nil {
			return
		}
		res, err := http.ReadResponse(bufio.NewReader(strings.NewReader(string(buf[:n]))), nil)
		if err != nil {
			continue
		}
		loc := res.Header.Get("Location")
		u, err := url.Parse(loc)
		// A device may only describe itself, not send this host to other addresses.
		if err != nil || u.Scheme != "http" || u.Hostname() != from.(*net.UDPAddr).IP.String() || seen[loc] {
			continue
		}
		seen[loc] = true
		wg.Go(func() {
			if tv, err := describeRenderer(ctx, loc); err == nil {
				add(tv)
			}
		})
	}
}

var tvClient = &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

type upnpDevice struct {
	Name     string `xml:"friendlyName"`
	UDN      string `xml:"UDN"`
	Services []struct {
		Type    string `xml:"serviceType"`
		Control string `xml:"controlURL"`
	} `xml:"serviceList>service"`
	Inner []upnpDevice `xml:"deviceList>device"`
}

func describeRenderer(ctx context.Context, location string) (TV, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", location, nil)
	if err != nil {
		return TV{}, err
	}
	res, err := tvClient.Do(req)
	if err != nil {
		return TV{}, err
	}
	defer res.Body.Close()
	var doc struct {
		Device upnpDevice `xml:"device"`
	}
	if err := xml.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&doc); err != nil {
		return TV{}, err
	}
	base, _ := url.Parse(location)
	for _, d := range append([]upnpDevice{doc.Device}, doc.Device.Inner...) {
		for _, s := range d.Services {
			if strings.Contains(s.Type, "AVTransport") {
				c, err := base.Parse(strings.TrimSpace(s.Control))
				if err != nil || c.Hostname() != base.Hostname() {
					return TV{}, errors.New("bad control address")
				}
				return TV{"dlna-" + strings.TrimPrefix(d.UDN, "uuid:"), doc.Device.Name, "DLNA", c.String()}, nil
			}
		}
	}
	return TV{}, errors.New("not a renderer")
}

type dlna struct{ control string }

func (d *dlna) call(action, args string) (string, error) {
	body := `<?xml version="1.0" encoding="utf-8"?><s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:` +
		action + ` xmlns:u="urn:schemas-upnp-org:service:AVTransport:1"><InstanceID>0</InstanceID>` + args + `</u:` + action + `></s:Body></s:Envelope>`
	req, err := http.NewRequest("POST", d.control, strings.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("SOAPAction", `"urn:schemas-upnp-org:service:AVTransport:1#`+action+`"`)
	res, err := tvClient.Do(req)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if res.StatusCode != 200 {
		return "", fmt.Errorf("the TV refused (%s)", res.Status)
	}
	return string(b), nil
}

func (d *dlna) play(m tvMedia) error {
	class := "object.item.audioItem.musicTrack"
	if m.video {
		class = "object.item.videoItem"
	}
	about := `<DIDL-Lite xmlns="urn:schemas-upnp-org:metadata-1-0/DIDL-Lite/" xmlns:dc="http://purl.org/dc/elements/1.1/" xmlns:upnp="urn:schemas-upnp-org:metadata-1-0/upnp/"><item id="0" parentID="-1" restricted="1"><dc:title>` +
		html.EscapeString(m.title) + `</dc:title><upnp:class>` + class + `</upnp:class><res protocolInfo="http-get:*:` + m.mime + `:*">` + html.EscapeString(m.url) + `</res></item></DIDL-Lite>`
	if _, err := d.call("SetAVTransportURI", "<CurrentURI>"+html.EscapeString(m.url)+"</CurrentURI><CurrentURIMetaData>"+html.EscapeString(about)+"</CurrentURIMetaData>"); err != nil {
		return err
	}
	if _, err := d.call("Play", "<Speed>1</Speed>"); err != nil {
		return err
	}
	if m.at > 0 {
		time.Sleep(time.Second) // TVs ignore a seek before they have opened the file
		d.do("seek", m.at)
	}
	return nil
}

func (d *dlna) do(action string, position float64) error {
	var err error
	switch action {
	case "pause":
		_, err = d.call("Pause", "")
	case "resume":
		_, err = d.call("Play", "<Speed>1</Speed>")
	case "stop":
		_, err = d.call("Stop", "")
	case "seek":
		_, err = d.call("Seek", "<Unit>REL_TIME</Unit><Target>"+clock(position)+"</Target>")
	default:
		err = errors.New("unknown action")
	}
	return err
}

func (d *dlna) status() (tvStatus, error) {
	info, err := d.call("GetTransportInfo", "")
	if err != nil {
		return tvStatus{}, err
	}
	s := tvStatus{State: map[string]string{"PLAYING": "playing", "PAUSED_PLAYBACK": "paused", "TRANSITIONING": "loading"}[between(info, "CurrentTransportState")]}
	if s.State == "" {
		s.State = "stopped"
	}
	if pos, err := d.call("GetPositionInfo", ""); err == nil {
		s.Position, s.Duration = unclock(between(pos, "RelTime")), unclock(between(pos, "TrackDuration"))
	}
	return s, nil
}

func (d *dlna) close() {}

func between(s, tag string) string {
	_, s, _ = strings.Cut(s, "<"+tag+">")
	s, _, _ = strings.Cut(s, "</"+tag+">")
	return s
}

func clock(s float64) string {
	n := int(s)
	return fmt.Sprintf("%d:%02d:%02d", n/3600, n/60%60, n%60)
}

func unclock(s string) float64 {
	t := 0.0
	for _, p := range strings.Split(s, ":") {
		v, err := strconv.ParseFloat(p, 64)
		if err != nil {
			return 0
		}
		t = t*60 + v
	}
	return t
}

// ---- HTTP ----

func (a *App) listTVs(w http.ResponseWriter, r *http.Request) { send(w, a.tvs.find(r.Context())) }

func (a *App) playOnTV(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TV, ID   string
		Position float64
	}
	if !receive(w, r, &in) {
		return
	}
	it, ok := a.find(in.ID)
	a.tvs.mu.Lock()
	tv, known := a.tvs.known[in.TV]
	a.tvs.mu.Unlock()
	if !ok || !known {
		fail(w, http.StatusNotFound, "That TV is no longer on the network. Look for TVs again.")
		return
	}
	a.tvs.stop(tv.ID)

	host := tv.address
	if u, err := url.Parse(tv.address); err == nil && u.Host != "" {
		host = u.Host
	}
	c, err := net.Dial("udp4", host) // sends nothing, only finds which of our addresses the TV can reach
	if err != nil {
		fail(w, http.StatusBadGateway, "The host cannot reach that TV.")
		return
	}
	mine := c.LocalAddr().(*net.UDPAddr).IP.String()
	c.Close()

	name, mime := a.tvFormat(r.Context(), tv, it)
	id := rand.Text()
	a.tvs.mu.Lock()
	for k, t := range a.tvs.tickets {
		if time.Now().After(t.expires) {
			delete(a.tvs.tickets, k)
		}
	}
	a.tvs.tickets[id] = ticket{it, time.Now().Add(12 * time.Hour)}
	a.tvs.mu.Unlock()

	var out remote = &dlna{tv.address}
	if tv.Kind == "Chromecast" {
		var cc *cast
		if cc, err = dialCast(tv.address); cc != nil {
			out = cc
		}
	}
	if err == nil {
		err = out.play(tvMedia{url: fmt.Sprintf("http://%s:%d/tv/%s/%s", mine, a.port, id, name), mime: mime, title: it.Title, at: in.Position, video: it.Kind == "video"})
	}
	if err != nil {
		log.Printf("cannot play on %s: %v", tv.Name, err)
		out.close()
		a.tvs.mu.Lock()
		delete(a.tvs.tickets, id)
		a.tvs.mu.Unlock()
		fail(w, http.StatusBadGateway, tv.Name+" did not start playing. Check that it is on, then try again.")
		return
	}
	a.tvs.mu.Lock()
	a.tvs.current[tv.ID] = &showing{tv, it, id, out}
	a.tvs.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

// tvFormat picks the file name the TV asks for: the original when it can play that.
func (a *App) tvFormat(ctx context.Context, tv TV, it Item) (name, mime string) {
	ext := strings.ToLower(filepath.Ext(it.path))
	p := a.conv.probe(ctx, it)
	if tv.Kind == "Chromecast" {
		ok := slices.Contains([]string{".mp4", ".m4v", ".webm", ".mp3", ".m4a", ".m4b", ".aac", ".flac", ".wav", ".ogg", ".opus"}, ext)
		if ok && it.Kind == "video" && p.Converter {
			ok = slices.Contains([]string{"h264", "vp8", "vp9"}, p.Video) && slices.Contains([]string{"", "aac", "mp3", "opus", "vorbis"}, p.Audio)
		}
		if !ok && p.Converter {
			if it.Kind == "video" {
				return "index.m3u8", "application/x-mpegURL"
			}
			return "track.mp3", "audio/mpeg"
		}
	} else if p.Converter && slices.Contains([]string{".webm", ".ogv", ".flv", ".wmv", ".mov"}, ext) {
		return "video.ts", "video/mp2t"
	} else if p.Converter && slices.Contains([]string{".wma", ".aif", ".aiff", ".opus"}, ext) {
		return "track.mp3", "audio/mpeg"
	}
	return "file" + ext, it.Mime
}

// tvFile serves TVs, which cannot sign in. The random ticket stands in for that.
func (a *App) tvFile(w http.ResponseWriter, r *http.Request) {
	a.tvs.mu.Lock()
	t, ok := a.tvs.tickets[r.PathValue("ticket")]
	a.tvs.mu.Unlock()
	if !ok || time.Now().After(t.expires) {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Access-Control-Allow-Origin", "*") // Chromecast loads streams from a web page
	name := r.PathValue("file")
	switch {
	case name == "video.ts":
		w.Header().Set("Content-Type", "video/mp2t")
		if r.Method != "HEAD" {
			a.conv.pour(r.Context(), w, t.item, "mpegts")
		}
	case name == "track.mp3":
		p, err := a.conv.mp3(r.Context(), t.item)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, p)
	case strings.HasPrefix(name, "file"):
		a.sendFile(w, r, t.item)
	default:
		a.serveHLS(w, r, t.item, 1080, "tv", name)
	}
}

func (a *App) tvStatus(w http.ResponseWriter, r *http.Request) {
	a.tvs.mu.Lock()
	list := []*showing{}
	for _, s := range a.tvs.current {
		list = append(list, s)
	}
	a.tvs.mu.Unlock()
	out := []map[string]any{}
	for _, s := range list {
		st, err := s.remote.status()
		if err != nil {
			a.tvs.stop(s.tv.ID)
			continue
		}
		out = append(out, map[string]any{"tv": s.tv, "id": s.item.ID, "title": s.item.Title, "status": st})
	}
	send(w, out)
}

func (a *App) controlTV(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TV, Action string
		Position   float64
	}
	if !receive(w, r, &in) {
		return
	}
	a.tvs.mu.Lock()
	s := a.tvs.current[in.TV]
	a.tvs.mu.Unlock()
	if s == nil {
		fail(w, http.StatusNotFound, "Nothing is playing on that TV.")
		return
	}
	if in.Action == "stop" {
		a.tvs.stop(in.TV)
	} else if err := s.remote.do(in.Action, max(0, in.Position)); err != nil {
		fail(w, http.StatusBadGateway, "The TV did not respond.")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
