package catalog

import (
	"context"
	"errors"
	"testing"
)

type summaryServer struct {
	fakeBackend
	calls int
}

func (s *summaryServer) GetSummary(_ context.Context, id string) (string, error) {
	s.calls++
	if id == "bad" {
		return "", errors.New("offline")
	}
	if id == "none" {
		return "", nil
	}
	return "about " + id, nil
}

func TestSummaryForwardsToSummaryBackend(t *testing.T) {
	backend := &summaryServer{}
	svc, _ := testService(t, backend)
	if !svc.FetchesSummaries() {
		t.Fatal("summary backend not detected")
	}
	ctx := context.Background()
	if text, err := svc.Summary(ctx, "m"); err != nil || text != "about m" {
		t.Fatalf("summary = %q, %v", text, err)
	}
	if text, err := svc.Summary(ctx, "none"); err != nil || text != "" {
		t.Fatalf("summary = %q, %v", text, err)
	}
	if _, err := svc.Summary(ctx, "bad"); err == nil {
		t.Fatal("expected backend error")
	}
}

func TestSummaryWithoutBackend(t *testing.T) {
	svc, _ := testService(t, fakeBackend{})
	if svc.FetchesSummaries() {
		t.Fatal("listing backend asks for summaries")
	}
	if _, err := svc.Summary(context.Background(), "m"); !errors.Is(err, ErrNoSummaries) {
		t.Fatalf("err = %v", err)
	}
}
