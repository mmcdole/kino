package catalog

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mmcdole/kino/internal/media"
)

type gatedCache struct {
	diskStore
	key              string
	started, release chan struct{}
	blocked          atomic.Bool
}

func (c *gatedCache) get(key string) (cachedEntry, bool) {
	entry, ok := c.diskStore.get(key)
	if key == c.key && c.blocked.CompareAndSwap(false, true) {
		close(c.started)
		<-c.release
	}
	return entry, ok
}

func TestCacheDecodeDoesNotBlockUnrelatedLoads(t *testing.T) {
	mem := newMemDisk()
	a := Collection{Kind: KindLibrary, ID: "a", LibraryID: "a"}
	b := Collection{Kind: KindLibrary, ID: "b", LibraryID: "b"}
	for _, r := range []Collection{a, b} {
		if err := mem.put(r.Key(), cachedEntry{FetchedAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
	}
	gate := &gatedCache{diskStore: mem, key: a.Key(), started: make(chan struct{}), release: make(chan struct{})}
	svc := newCatalog(context.Background(), fakeBackend{}, gate)
	defer svc.Close()
	defer close(gate.release)
	go func() { _, _ = svc.Load(context.Background(), a, UseCache) }()
	<-gate.started
	done := make(chan error, 1)
	go func() { _, err := svc.Load(context.Background(), b, UseCache); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("decoding one collection blocked another collection's cache hit")
	}
}

func TestMutationDuringCacheDecodeRejectsOldPayload(t *testing.T) {
	mem := newMemDisk()
	r := Collection{Kind: KindLibrary, ID: "a", LibraryID: "a"}
	if err := mem.put(r.Key(), cachedEntry{FetchedAt: time.Now(), Items: []media.ListItem{&media.Item{ID: "movie"}}}); err != nil {
		t.Fatal(err)
	}
	gate := &gatedCache{diskStore: mem, key: r.Key(), started: make(chan struct{}), release: make(chan struct{})}
	svc := newCatalog(context.Background(), watchBackend{watch: func(context.Context) error { return nil }}, gate)
	defer svc.Close()
	done := make(chan State, 1)
	go func() { res, _ := svc.Load(context.Background(), r, UseCache); done <- res }()
	<-gate.started
	_, err := svc.SetWatched(context.Background(), media.Item{ID: "movie"}, "a", true)
	close(gate.release)
	if err != nil {
		t.Fatal(err)
	}
	res := <-done
	if !res.Items[0].(*media.Item).IsPlayed || res.Revision != svc.state(r).Revision {
		t.Fatal("cache payload decoded before the mutation escaped its revision fence")
	}
}

type slowSaveCache struct {
	diskStore
	started, release chan struct{}
}

func (c *slowSaveCache) put(key string, l cachedEntry) error {
	close(c.started)
	<-c.release
	return c.diskStore.put(key, l)
}

func TestSlowCacheWriteDoesNotBlockCacheHits(t *testing.T) {
	mem := newMemDisk()
	a := Collection{Kind: KindLibrary, ID: "a", LibraryID: "a"}
	b := Collection{Kind: KindLibrary, ID: "b", LibraryID: "b"}
	if err := mem.put(b.Key(), cachedEntry{FetchedAt: time.Now()}); err != nil {
		t.Fatal(err)
	}
	slow := &slowSaveCache{diskStore: mem, started: make(chan struct{}), release: make(chan struct{})}
	backend := fakeBackend{movies: func(context.Context) ([]*media.Item, int, error) {
		return []*media.Item{{ID: "m"}}, 1, nil
	}}
	svc := newCatalog(context.Background(), backend, slow)
	defer svc.Close()
	defer close(slow.release)
	go func() { _, _ = svc.Load(context.Background(), a, Refresh) }()
	<-slow.started

	done := make(chan error, 1)
	go func() { _, err := svc.Load(context.Background(), b, UseCache); done <- err }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("a cache hit waited on another collection's disk write")
	}
}
