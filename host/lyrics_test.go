package main

import (
	"reflect"
	"testing"
)

func TestParseLyrics(t *testing.T) {
	got, synced := parseLyrics("\ufeff[ar:Someone]\r\n[00:12.50]Second\r\n[00:01.00][01:02:25]Twice\r\n[00:20]<00:20.10>By <00:20.50>word\r\n")
	want := []LyricLine{{1, "Twice"}, {12.5, "Second"}, {20, "By word"}, {62.25, "Twice"}}
	if !synced || !reflect.DeepEqual(got, want) {
		t.Errorf("synced: %v %v", synced, got)
	}
	got, synced = parseLyrics("First\n\nSecond")
	if synced || len(got) != 3 || got[2].Text != "Second" {
		t.Errorf("plain: %v %v", synced, got)
	}
	if got, _ := parseLyrics(""); got == nil || len(got) != 0 {
		t.Errorf("empty: %v", got)
	}
}
