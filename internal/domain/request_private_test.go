package domain

import (
	"testing"
	"time"
)

func TestReassigningEscalatedRequestClearsResolutionMarker(t *testing.T) {
	resolvedAt := time.Date(2026, 8, 25, 9, 0, 0, 0, time.UTC)
	value := ServiceRequest{Status: RequestEscalated, Version: 2, ResolvedAt: &resolvedAt}
	updated, err := value.Transition(RequestAssigned, resolvedAt.Add(time.Hour))
	if err != nil { t.Fatal(err) }
	if updated.ResolvedAt != nil { t.Fatalf("reassigned request kept resolved_at=%s", updated.ResolvedAt) }
}
