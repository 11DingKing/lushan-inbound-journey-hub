package service

import (
	"context"
	"testing"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
)

func TestPaymentDeadlineEscalatesTravelerCaseWithRequest(t *testing.T) {
	fixture := newServiceFixture(t)
	created := fixture.createCase(t, "private-payment-escalation")
	request, _, err := fixture.requests.Create(context.Background(), fixture.promoter, CreateRequestInput{CaseID: created.ID, Kind: domain.RequestPayment, Channel: "chat", ExternalReference: "pay-private-1", DueAt: fixture.clock.Now().Add(time.Minute)})
	if err != nil { t.Fatal(err) }
	fixture.clock.Advance(2 * time.Minute)
	if err = fixture.requests.EscalateOverdue(context.Background(), request.ID); err != nil { t.Fatal(err) }
	stored, err := fixture.store.GetCase(context.Background(), created.ID)
	if err != nil { t.Fatal(err) }
	if stored.Status != domain.CaseEscalated { t.Fatalf("payment escalation left case in %s", stored.Status) }
}
