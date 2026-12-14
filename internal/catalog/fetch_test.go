package catalog

import (
	"context"
	"errors"
	"testing"

	"github.com/mmcdole/kino/internal/media"
)

func TestPaginationDeduplicatesAndHandlesUnknownTotal(t *testing.T) {
	for _, total := range []int{0, 4} {
		pages := [][]*media.Item{{{ID: "a"}, {ID: "b"}}, {{ID: "b"}, {ID: "c"}}}
		calls := 0
		cat := New(&stubBackend{items: func(_ context.Context, _ media.Library, offset, _ int) ([]media.ListItem, int, error) {
			calls++
			if offset/2 >= len(pages) {
				return nil, total, nil
			}
			return media.ListItems(pages[offset/2]), total, nil
		}}, "")
		items, err := cat.LibraryItems(t.Context(), media.Library{ID: "movies"}, false)
		if err != nil || len(items) != 3 || calls != 3 {
			t.Fatalf("total=%d: items=%d calls=%d err=%v", total, len(items), calls, err)
		}
	}
}

func TestPaginationRetainsFirstPageTotal(t *testing.T) {
	pages := [][]*media.Item{{{ID: "a"}, {ID: "b"}}, {{ID: "c"}, {ID: "d"}}}
	calls := 0
	cat := New(&stubBackend{items: func(_ context.Context, _ media.Library, offset, _ int) ([]media.ListItem, int, error) {
		calls++
		page := offset / 2
		total := 0
		if page == 0 {
			total = 4 // Kivo sends total only on page 1
		}
		return media.ListItems(pages[page]), total, nil
	}}, "")
	items, err := cat.LibraryItems(t.Context(), media.Library{ID: "movies"}, false)
	if err != nil || len(items) != 4 || calls != 2 {
		t.Fatalf("items=%d calls=%d err=%v", len(items), calls, err)
	}
}

func TestPaginationCancellationDoesNotReturnPartialSuccess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	cat := New(&stubBackend{items: func(context.Context, media.Library, int, int) ([]media.ListItem, int, error) {
		calls++
		cancel()
		return []media.ListItem{&media.Item{ID: "a"}}, 10, nil
	}}, "")
	items, err := cat.LibraryItems(ctx, media.Library{ID: "movies"}, false)
	if !errors.Is(err, context.Canceled) || items != nil || calls != 1 {
		t.Fatalf("canceled pagination returned partial success: %v %v", items, err)
	}
}

func TestPaginationAdvancesByReceivedPageSize(t *testing.T) {
	source := []*media.Item{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	cat := New(&stubBackend{items: func(_ context.Context, _ media.Library, offset, _ int) ([]media.ListItem, int, error) {
		if offset >= len(source) {
			return nil, len(source), nil
		}
		return media.ListItems(source[offset : offset+1]), len(source), nil
	}}, "")
	items, err := cat.LibraryItems(t.Context(), media.Library{ID: "movies"}, false)
	if err != nil || len(items) != 3 {
		t.Fatalf("server page cap skipped items: %v %v", items, err)
	}
}
