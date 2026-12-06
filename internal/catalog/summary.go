package catalog

import (
	"context"
	"errors"
)

// SummaryBackend is a Backend whose listings leave out synopses, so the
// inspector asks for one item's at a time.
type SummaryBackend interface {
	GetSummary(ctx context.Context, itemID string) (string, error)
}

// ErrNoSummaries is a summary request on a server whose listings already
// carry them.
var ErrNoSummaries = errors.New("this server lists summaries with items")

// FetchesSummaries reports whether the inspector must ask for synopses.
func (s *Catalog) FetchesSummaries() bool { return s.summaryBackend != nil }

// Summary returns an item's synopsis, empty when it has none.
func (s *Catalog) Summary(ctx context.Context, itemID string) (string, error) {
	if s.summaryBackend == nil {
		return "", ErrNoSummaries
	}
	ctx, finish, err := s.operation(ctx, requestTimeout)
	if err != nil {
		return "", err
	}
	defer finish()
	return s.summaryBackend.GetSummary(ctx, itemID)
}
