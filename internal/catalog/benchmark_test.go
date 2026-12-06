package catalog

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/mmcdole/kino/internal/cache"
	"github.com/mmcdole/kino/internal/media"
)

// Run with -mutexprofile to measure contention separately from total decode cost.
func BenchmarkCachedLibraries(b *testing.B) {
	for _, size := range []int{100, 10000} {
		b.Run(fmt.Sprint(size), func(b *testing.B) {
			store, err := cache.Open(b.TempDir())
			if err != nil {
				b.Fatal(err)
			}
			svc := New(context.Background(), fakeBackend{}, store)
			defer svc.Close()
			items := make([]media.ListItem, size)
			for i := range items {
				items[i] = &media.Item{ID: fmt.Sprint(i), Title: "Movie title"}
			}
			r := Collection{Kind: KindMovies, ID: "lib", LibraryID: "lib"}
			if err := store.Put(r.Key(), cache.Entry{Items: items, FetchedAt: time.Now()}); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			b.RunParallel(func(pb *testing.PB) {
				for pb.Next() {
					if _, err := svc.Load(context.Background(), r, Browse); err != nil {
						b.Error(err)
					}
				}
			})
		})
	}
}
