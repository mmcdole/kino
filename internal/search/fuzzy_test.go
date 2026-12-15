package search

import (
	"fmt"
	"slices"
	"testing"

	"github.com/mmcdole/kino/internal/media"
)

func TestMatchTitlesQualityAndUTF8(t *testing.T) {
	titles := []string{
		"Mr. Robot",
		"Inception",
		"Amélie",
		"Breaking Bad",
		"The Dark Knight",
	}

	t.Run("word order independent", func(t *testing.T) {
		got := MatchTitles("robot mr", titles)
		if len(got) == 0 || titles[got[0].Index] != "Mr. Robot" {
			t.Fatalf("got %+v, want Mr. Robot", got)
		}
	})

	t.Run("typo tolerance", func(t *testing.T) {
		got := MatchTitles("incpetion", titles)
		if len(got) == 0 || titles[got[0].Index] != "Inception" {
			t.Fatalf("got %+v, want Inception", got)
		}
	})

	t.Run("subsequence fallback", func(t *testing.T) {
		got := MatchTitles("mrrbt", titles)
		if len(got) == 0 || titles[got[0].Index] != "Mr. Robot" {
			t.Fatalf("got %+v, want Mr. Robot", got)
		}
	})

	t.Run("UTF-8 substring highlights use rune offsets", func(t *testing.T) {
		// "Amélie" runes: 0:A, 1:m, 2:é (2 bytes!), 3:l, 4:i, 5:e
		got := MatchTitles("lie", titles)
		if len(got) != 1 || titles[got[0].Index] != "Amélie" {
			t.Fatalf("got %+v, want Amélie", got)
		}
		ix := NewIndex()
		ix.ReplaceLibrary("films", []media.ListItem{&media.Item{Title: "Amélie"}})
		results := ix.Search("lie", []media.Library{{ID: "films"}})
		if len(results) != 1 {
			t.Fatalf("expected one global result, got %v", results)
		}
		want := []int{3, 4, 5}
		if !slices.Equal(got[0].MatchedIndexes, want) || !slices.Equal(results[0].MatchedIndexes, want) {
			t.Fatalf("MatchedIndexes = %v, want %v", results[0].MatchedIndexes, want)
		}
	})
}

func TestAccentInsensitiveSearch(t *testing.T) {
	for _, tc := range []struct {
		title, query string
		want         []int
	}{
		{"Shōgun", "sho", []int{0, 1, 2}},
		{"SHŌGUN", "shogun", []int{0, 1, 2, 3, 4, 5}},
		{"Shogun", "Shōgun", []int{0, 1, 2, 3, 4, 5}},
		{"Sho\u0304gun", "sho", []int{0, 1, 2, 3}},
		{"Sho\u0304gun", "gun", []int{4, 5, 6}},
		{"Shōgun", "sho\u0304gun", []int{0, 1, 2, 3, 4, 5}},
		{"Sho\u0304gun", "shogun", []int{0, 1, 2, 3, 4, 5, 6}},
		{"Shōgun", "sgn", []int{0, 3, 5}},
		{"Amélie", "ame", []int{0, 1, 2}},
		{"São Tomé", "sao tome", []int{0, 1, 2, 4, 5, 6, 7}},
	} {
		t.Run(tc.title+"/"+tc.query, func(t *testing.T) {
			local := MatchTitles(tc.query, []string{tc.title})
			if len(local) != 1 || !slices.Equal(local[0].MatchedIndexes, tc.want) {
				t.Errorf("local = %+v, want %v", local, tc.want)
			}
			ix := NewIndex()
			ix.ReplaceLibrary("tv", []media.ListItem{&media.Show{Title: tc.title}})
			global := ix.Search(tc.query, []media.Library{{ID: "tv"}})
			if len(global) != 1 || global[0].Title != tc.title || !slices.Equal(global[0].MatchedIndexes, tc.want) {
				t.Errorf("global = %+v, want %q at %v", global, tc.title, tc.want)
			}
		})
	}
}

func TestAccentsDoNotConsumeTypoAllowance(t *testing.T) {
	got := MatchTitles("shogun", []string{"Shogan", "Shōgun"})
	if len(got) != 2 || got[0].Index != 1 {
		t.Fatalf("expected Shōgun before Shogan, got %+v", got)
	}
}

func BenchmarkSearch10kTitles(b *testing.B) {
	ix := NewIndex()
	items := make([]media.ListItem, 10000)
	words := []string{"The", "Dark", "Knight", "Blade", "Runner", "Star", "Wars", "Matrix", "Dune", "Alien", "Amélie", "Robot", "Inception", "Interstellar", "Severance", "Breaking", "Bad", "Solaris", "Arrival", "Drive"}
	for i := range items {
		title := fmt.Sprintf("%s %s %s %d", words[i%len(words)], words[(i*3+7)%len(words)], words[(i*5+11)%len(words)], i)
		items[i] = &media.Item{ID: fmt.Sprintf("m%d", i), Title: title, Type: media.TypeMovie}
	}
	ix.ReplaceLibrary("movies", items)
	libs := []media.Library{{ID: "movies"}}

	for _, query := range []string{"incpetion", "robot dark", "mrrbt", "a"} {
		b.Run(query, func(b *testing.B) {
			for b.Loop() {
				_ = ix.Search(query, libs)
			}
		})
	}
}
