package main

import (
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

var (
	episodeName  = regexp.MustCompile(`(?i)^(.*?)[ ._\-\[(]*(?:s(\d{1,2})[ ._\-]*e(\d{1,3})|\b(\d{1,2})x(\d{2,3})\b)(.*)$`)
	movieYear    = regexp.MustCompile(`^(.+?)[ ._]*[ ._(\[]((?:19|20)\d{2})(?:[)\] ._\-].*)?$`)
	seasonFolder = regexp.MustCompile(`(?i)^(season|series|staffel|saison|temporada|s)[ ._\-]*\d{1,2}$|^specials$`)
	movieFolder  = regexp.MustCompile(`(?i)^(movies?|films?)$`)
	releaseNoise = regexp.MustCompile(`(?i)[ ._\-\[(]+(2160p|1080p|720p|480p|4k|uhd|bluray|blu-ray|brrip|bdrip|web-?dl|webrip|hdtv|dvdrip|x26[45]|h\.?26[45]|hevc|remux)\b.*$`)
)

// classify tells movies, episodes and home videos apart by name and folder.
func classify(it *Item, root string) {
	base := strings.TrimSuffix(it.File, filepath.Ext(it.File))
	folder := filepath.Base(filepath.Dir(it.path))

	if m := episodeName.FindStringSubmatch(base); m != nil {
		show := spaced(m[1])
		if show == "" { // "S01E02.mkv" inside "Show Name/Season 1"
			dir := filepath.Dir(it.path)
			if seasonFolder.MatchString(filepath.Base(dir)) {
				dir = filepath.Dir(dir)
			}
			show = spaced(filepath.Base(dir))
		}
		if y := movieYear.FindStringSubmatch(show); y != nil {
			show = spaced(y[1])
			it.Year, _ = strconv.Atoi(y[2])
		}
		it.Season, _ = strconv.Atoi(m[2] + m[4])
		it.Episode, _ = strconv.Atoi(m[3] + m[5])
		it.Type, it.Show, it.Work = "episode", show, workKey("show", show)
		if t := spaced(releaseNoise.ReplaceAllString(m[6], "")); t != "" {
			it.Title = t
		} else {
			it.Title = "Episode " + strconv.Itoa(it.Episode)
		}
		return
	}

	it.Type = "clip"
	if m := movieYear.FindStringSubmatch(base); m != nil {
		it.Type, it.Title = "movie", spaced(m[1])
		it.Year, _ = strconv.Atoi(m[2])
	} else if m := movieYear.FindStringSubmatch(folder); m != nil && plain(m[1]) == plain(releaseNoise.ReplaceAllString(base, "")) {
		it.Type, it.Title = "movie", spaced(m[1]) // "Heat (1995)/Heat.mkv"
		it.Year, _ = strconv.Atoi(m[2])
	} else {
		// Without a year, only a folder called Movies says that this is one.
		for dir := filepath.Dir(it.path); len(dir) >= len(root); dir = filepath.Dir(dir) {
			if movieFolder.MatchString(filepath.Base(dir)) {
				it.Type, it.Title = "movie", spaced(releaseNoise.ReplaceAllString(base, ""))
				break
			}
			if dir == filepath.Dir(dir) {
				break
			}
		}
	}
	if it.Type == "movie" {
		it.Work = workKey("movie", it.Title, strconv.Itoa(it.Year))
	}
}

func spaced(s string) string {
	s = strings.NewReplacer("_", " ", ".", " ").Replace(s)
	return strings.Trim(strings.Join(strings.Fields(s), " "), " -–([")
}

// plain reduces a title to what matters when comparing two spellings of it.
func plain(s string) string {
	s = strings.ReplaceAll(strings.ToLower(s), "&", " and ")
	var b strings.Builder
	for _, w := range strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' && r != '’' }) {
		w = strings.NewReplacer("'", "", "’", "").Replace(w)
		if b.Len() == 0 && (w == "the" || w == "a" || w == "an") {
			continue
		}
		b.WriteString(w)
	}
	if b.Len() == 0 {
		return strings.ToLower(strings.TrimSpace(s))
	}
	return b.String()
}

func workKey(kind string, parts ...string) string {
	for i, p := range parts {
		parts[i] = plain(p)
	}
	return kind + ":" + strings.Join(parts, "|")
}
