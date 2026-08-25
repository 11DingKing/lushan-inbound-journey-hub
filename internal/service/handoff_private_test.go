package service

import (
	"context"
	"testing"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
)

func TestPlanningHandoffTransfersOwnerToReceivingCenter(t *testing.T) {
	fixture := newServiceFixture(t)
	created := fixture.createCase(t, "private-planning-handoff")
	planning, err := fixture.cases.Transition(context.Background(), fixture.promoter, created.ID, created.Version, domain.CasePlanning)
	if err != nil { t.Fatal(err) }
	handoff, err := fixture.handoffs.Request(context.Background(), fixture.promoter, RequestHandoffInput{CaseID: created.ID, ToOrganization: fixture.receiver.Organization.ID, ExpectedCaseVersion: planning.Version, ExpiresAt: fixture.clock.Now().Add(time.Hour)})
	if err != nil { t.Fatal(err) }
	_, updated, err := fixture.handoffs.Accept(context.Background(), fixture.receiver, handoff.ID, handoff.Version, planning.Version)
	if err != nil { t.Fatal(err) }
	if updated.OwnerOrganization != fixture.receiver.Organization.ID { t.Fatalf("planning handoff retained old owner %q", updated.OwnerOrganization) }
}
