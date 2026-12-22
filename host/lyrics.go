package main

import (
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

type LyricLine struct {
	Time float64 `json:"time"` // seconds; meaningless when the lyrics are not synced
	Text string  `json:"text"`
}

var (
	lrcStamp = regexp.MustCompile(`^\s*\[(\d{1,3}):(\d{2}(?:[.:]\d{1,3})?)\]`)
	lrcTag   = regexp.MustCompile(`^\s*\[[a-zA-Z#]+:.*\]\s*$`) // [ar:…], [ti:…] and the like
	lrcWord  = regexp.MustCompile(`<\d{1,3}:\d{2}(?:[.:]\d{1,3})?>`)
)

// parseLyrics reads LRC, or plain text when no line carries a time.
func parseLyrics(s string) (lines []LyricLine, synced bool) {
	s = strings.TrimPrefix(strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n"), "\ufeff")
	timed, plain := []LyricLine{}, []LyricLine{}
	for _, raw := range strings.Split(s, "\n") {
		if lrcTag.MatchString(raw) {
			continue
		}
		times := []float64{}
		for {
			m := lrcStamp.FindStringSubmatch(raw)
			if m == nil {
				break
			}
			mins, _ := strconv.ParseFloat(m[1], 64)
			secs, _ := strconv.ParseFloat(strings.Replace(m[2], ":", ".", 1), 64)
			times = append(times, mins*60+secs)
			raw = raw[len(m[0]):]
		}
		text := strings.TrimSpace(lrcWord.ReplaceAllString(raw, ""))
		for _, t := range times {
			timed = append(timed, LyricLine{t, text})
		}
		if len(times) == 0 {
			plain = append(plain, LyricLine{0, text})
		}
	}
	if len(timed) > 0 {
		slices.SortStableFunc(timed, func(a, b LyricLine) int {
			if a.Time < b.Time {
				return -1
			} else if a.Time > b.Time {
				return 1
			}
			return 0
		})
		return timed, true
	}
	if strings.TrimSpace(s) == "" {
		return []LyricLine{}, false
	}
	return plain, false
}

// lyrics prefers a .lrc file beside the track, then lyrics stored in its tags.
func (a *App) lyrics(w http.ResponseWriter, r *http.Request) {
	it, ok := a.lib.get(r.PathValue("id"))
	if !ok {
		fail(w, http.StatusNotFound, "That file is no longer in the library.")
		return
	}
	text := ""
	if b, err := os.ReadFile(strings.TrimSuffix(it.path, filepath.Ext(it.path)) + ".lrc"); err == nil {
		text = toUTF8(b)
	} else if m := readTags(it.path); m != nil {
		text = m.Lyrics()
	}
	if strings.TrimSpace(text) == "" && !a.store.config().NoLookup {
		text = a.details.lyrics(r.Context(), it)
	}
	lines, synced := parseLyrics(text)
	send(w, map[string]any{"lines": lines, "synced": synced})
}
