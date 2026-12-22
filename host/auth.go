package main

import (
	"context"
	"crypto/rand"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const cookieName = "playloft_session"

// Codes are single-use sign-in codes: shown to pair a phone, or passed to the
// browser window that the desktop app opens.
type Codes struct {
	mu sync.Mutex
	m  map[string]codeGrant
}

type codeGrant struct {
	role    string
	expires time.Time
}

const codeAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789" // no look-alikes

func (c *Codes) issue(role string, length int, ttl time.Duration) (string, time.Time) {
	b := make([]byte, 0, length)
	buf := make([]byte, 1)
	for len(b) < length {
		rand.Read(buf)
		if int(buf[0]) < 256-256%len(codeAlphabet) { // keep every letter equally likely
			b = append(b, codeAlphabet[int(buf[0])%len(codeAlphabet)])
		}
	}
	exp := time.Now().Add(ttl)
	c.mu.Lock()
	defer c.mu.Unlock()
	for k, g := range c.m {
		if time.Now().After(g.expires) {
			delete(c.m, k)
		}
	}
	c.m[string(b)] = codeGrant{role, exp}
	return string(b), exp
}

func (c *Codes) redeem(code string) (string, bool) {
	code = strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(code))
	c.mu.Lock()
	defer c.mu.Unlock()
	g, ok := c.m[code]
	if !ok {
		return "", false
	}
	delete(c.m, code)
	return g.role, time.Now().Before(g.expires)
}

// Limiter slows down guessing: 10 failed sign-ins per address in 5 minutes.
type Limiter struct {
	mu sync.Mutex
	m  map[string][]time.Time
}

const (
	maxFailures   = 10
	failureWindow = 5 * time.Minute
)

func (l *Limiter) blocked(ip string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	recent := l.m[ip][:0]
	for _, t := range l.m[ip] {
		if time.Since(t) < failureWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) == 0 {
		delete(l.m, ip)
		return false
	}
	l.m[ip] = recent
	return len(recent) >= maxFailures
}

func (l *Limiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.m[ip] = append(l.m[ip], time.Now())
}

func remoteIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

// profileOf is whose history and playlists this device uses.
func (a *App) profileOf(r *http.Request) string {
	ps := a.store.config().Profiles
	for _, p := range ps {
		if p.ID == deviceOf(r).Profile {
			return p.ID
		}
	}
	return ps[0].ID
}

type ctxKey struct{}

func deviceOf(r *http.Request) Device {
	d, _ := r.Context().Value(ctxKey{}).(Device)
	return d
}

func (a *App) currentDevice(r *http.Request) (Device, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return Device{}, false
	}
	return a.store.findDevice(c.Value)
}

func (a *App) signedIn(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		d, ok := a.currentDevice(r)
		if !ok {
			fail(w, http.StatusUnauthorized, "Sign in to continue.")
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, d)))
	}
}

func (a *App) owner(h http.HandlerFunc) http.HandlerFunc {
	return a.signedIn(func(w http.ResponseWriter, r *http.Request) {
		if deviceOf(r).Role != roleOwner {
			fail(w, http.StatusForbidden, "Only the host's owner can change this. Sign in with the host password.")
			return
		}
		h(w, r)
	})
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, token string) {
	age := 365 * 24 * 3600
	if token == "" {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: token, Path: "/", MaxAge: age,
		HttpOnly: true, SameSite: http.SameSiteLaxMode,
		Secure: r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https",
	})
}
