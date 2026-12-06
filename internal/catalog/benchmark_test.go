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
			disk, err := cache.OpenDisk(b.TempDir())
			if err != nil {
				b.Fatal(err)
			}
			defer disk.Close()
			svc := NewService(context.Background(), fakeBackend{}, disk)
			defer svc.Close()
			items := make([]media.ListItem, size)
			for i := range items {
				items[i] = &media.Item{ID: fmt.Sprint(i), Title: "Movie title"}
			}
			r := Resource{Kind: Movies, ID: "lib", LibraryID: "lib"}
			if err := disk.Save(r.Key(), cache.Entry{Items: items, FetchedAt: time.Now()}); err != nil {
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
