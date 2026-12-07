package catalog

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

func TestDiskCacheRoundTripAndCrossProcessSharing(t *testing.T) {
	dir := t.TempDir()
	a, err := openDiskCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	b, err := openDiskCache(dir)
	if err != nil {
		t.Fatal(err)
	}

	fetchedAt := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)
	orig := cacheEntry{
		Items: []media.ListItem{
			&media.Library{ID: "lib1", Name: "Movies", Type: media.LibraryMovie},
			&media.Show{ID: "show1", Title: "Andor", EpisodeCount: 12, UnwatchedCount: 5},
			&media.Season{ID: "s1", ShowID: "show1", SeasonNum: 1, EpisodeCount: 12, UnwatchedCount: 5},
			&media.Item{ID: "ep1", Title: "Kassa", Type: media.TypeEpisode, ViewOffset: time.Minute},
			&media.Playlist{ID: "p1", Title: "Favorites", ItemCount: 3},
		},
		FetchedAt: fetchedAt,
		Version:   42,
	}
	if err := a.put("mixed", orig); err != nil {
		t.Fatal(err)
	}

	loaded, ok := b.get("mixed")
	if !ok || !loaded.FetchedAt.Equal(fetchedAt) || loaded.Version != 42 || len(loaded.Items) != 5 {
		t.Fatalf("round-trip mismatch: ok=%v entry=%+v", ok, loaded)
	}
	// Mutating a decoded item does not corrupt disk.
	loaded.Items[4].(*media.Playlist).Title = "mutated"
	again, _ := b.get("mixed")
	if again.Items[4].GetTitle() != "Favorites" {
		t.Fatalf("disk entry was mutated: %q", again.Items[4].GetTitle())
	}
}

func TestDiskFailedWritePreservesExistingEntry(t *testing.T) {
	dir := t.TempDir()
	d, err := openDiskCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.put("k", cacheEntry{Items: []media.ListItem{&media.Item{ID: "orig"}}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	if err := d.put("k", cacheEntry{Items: []media.ListItem{&media.Item{ID: "new"}}}); err == nil {
		t.Fatal("expected write to read-only directory to fail")
	}
	got, ok := d.get("k")
	if !ok || len(got.Items) != 1 || got.Items[0].GetID() != "orig" {
		t.Fatalf("failed write corrupted existing entry: %+v", got)
	}
}

func TestNewFallsBackToMemoryOnlyWhenCacheDirUnavailable(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	cat := New(&stubBackend{
		libraries: func(context.Context) ([]media.Library, error) {
			return []media.Library{{ID: "1", Name: "Movies"}}, nil
		},
	}, filepath.Join(blocker, "subdir"))

	libs, err := cat.Libraries(context.Background(), false)
	if err != nil || len(libs) != 1 {
		t.Fatalf("memory-only fallback failed: libs=%v err=%v", libs, err)
	}
	if cached, ok := cat.CachedLibraries(); !ok || len(cached) != 1 {
		t.Fatalf("memory cache miss: %v %v", cached, ok)
	}
}

func TestCacheDirNormalizesTrailingSlash(t *testing.T) {
	if a, b := CacheDir("http://host:8096/", "user1"), CacheDir("http://host:8096", "user1"); a != b {
		t.Fatalf("trailing slash changed cache dir: %q vs %q", a, b)
	}
	if a, b := CacheDir("http://host:32400/", ""), CacheDir("http://host:32400", ""); a != b {
		t.Fatalf("trailing slash changed Plex cache dir: %q vs %q", a, b)
	}
}
