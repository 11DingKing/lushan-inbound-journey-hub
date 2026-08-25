package domain

import (
	"testing"
	"time"
)

func TestCaseTransitionNormalizesTimestampToUTC(t *testing.T) {
	value := TravelerCase{Status: CaseConsentPending, Version: 4}
	local := time.FixedZone("visitor", 8*60*60)
	updated, err := value.Transition(CasePlanning, time.Date(2026, 8, 25, 16, 0, 0, 0, local))
	if err != nil { t.Fatal(err) }
	if updated.UpdatedAt.Location() != time.UTC || updated.UpdatedAt.Hour() != 8 { t.Fatalf("transition timestamp was not normalized: %s (%s)", updated.UpdatedAt, updated.UpdatedAt.Location()) }
}
