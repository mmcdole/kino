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
		items, err := fetchAll(context.Background(), func(ctx context.Context, offset, limit int) ([]*media.Item, int, error) {
			calls++
			if offset/limit >= len(pages) {
				return nil, total, nil
			}
			return pages[offset/limit], total, nil
		}, 2)
		if err != nil || len(items) != 3 || calls != 3 {
			t.Fatalf("total=%d: items=%d calls=%d err=%v", total, len(items), calls, err)
		}
	}
}

func TestPaginationRetainsFirstPageTotal(t *testing.T) {
	pages := [][]*media.Item{{{ID: "a"}, {ID: "b"}}, {{ID: "c"}, {ID: "d"}}}
	calls := 0
	items, err := fetchAll(context.Background(), func(ctx context.Context, offset, limit int) ([]*media.Item, int, error) {
		calls++
		page := offset / limit
		total := 0
		if page == 0 {
			total = 4 // Kivo sends total only on page 1
		}
		return pages[page], total, nil
	}, 2)
	if err != nil || len(items) != 4 || calls != 2 {
		t.Fatalf("items=%d calls=%d err=%v", len(items), calls, err)
	}
}

func TestPaginationCancellationDoesNotReturnPartialSuccess(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	items, err := fetchAll(ctx, func(context.Context, int, int) ([]*media.Item, int, error) {
		calls++
		cancel()
		return []*media.Item{{ID: "a"}}, 10, nil
	}, 2)
	if !errors.Is(err, context.Canceled) || items != nil || calls != 1 {
		t.Fatalf("canceled pagination returned partial success: %v %v", items, err)
	}
}

func TestPaginationAdvancesByReceivedPageSize(t *testing.T) {
	source := []*media.Item{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	items, err := fetchAll(context.Background(), func(ctx context.Context, offset, limit int) ([]*media.Item, int, error) {
		if offset >= len(source) {
			return nil, len(source), nil
		}
		return source[offset : offset+1], len(source), nil
	}, 50)
	if err != nil || len(items) != 3 {
		t.Fatalf("server page cap skipped items: %v %v", items, err)
	}
}
