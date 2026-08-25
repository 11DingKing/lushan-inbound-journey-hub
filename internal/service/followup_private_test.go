package service

import (
	"context"
	"errors"
	"testing"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
)

func TestDepartureFollowupDoesNotRunBeforeDeparturePending(t *testing.T) {
	fixture := newServiceFixture(t)
	created := fixture.createCase(t, "private-followup-boundary")
	planning, err := fixture.cases.Transition(context.Background(), fixture.promoter, created.ID, created.Version, domain.CasePlanning)
	if err != nil { t.Fatal(err) }
	arrival, err := fixture.cases.Transition(context.Background(), fixture.promoter, created.ID, planning.Version, domain.CaseArrivalReady)
	if err != nil { t.Fatal(err) }
	inService, err := fixture.cases.Transition(context.Background(), fixture.promoter, created.ID, arrival.Version, domain.CaseInService)
	if err != nil { t.Fatal(err) }
	if err = fixture.cases.RecordDepartureFollowup(context.Background(), inService.ID); !errors.Is(err, domain.ErrPermanent) { t.Fatalf("expected premature followup rejection, got %v", err) }
}
