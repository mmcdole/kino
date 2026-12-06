package catalog

import "context"

// FetchesSummaries reports whether the inspector must ask for synopses on demand.
func (c *Catalog) FetchesSummaries() bool { return c.summaryBackend != nil }

// Summary returns an item's synopsis, empty when it has none.
func (c *Catalog) Summary(ctx context.Context, itemID string) (string, error) {
	if c.summaryBackend == nil {
		return "", ErrNoSummaries
	}
	ctx, finish, err := c.operation(ctx, requestTimeout)
	if err != nil {
		return "", err
	}
	defer finish()
	return c.summaryBackend.GetSummary(ctx, itemID)
}
