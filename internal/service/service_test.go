package service

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/audit"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/idempotency"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/storage/sqlite"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/timeutil"
)

type serviceFixture struct {
	store       *sqlite.Store
	clock       *timeutil.ManualClock
	cases       *CaseService
	requests    *RequestService
	handoffs    *HandoffService
	itineraries *ItineraryService
	audits      *AuditService
	promoter    domain.User
	receiver    domain.User
	operator    domain.User
}

func TestCreateCaseCommitsRelatedEntitiesAuditAndIdempotency(t *testing.T) {
	fixture := newServiceFixture(t)
	ctx := audit.WithRequestID(context.Background(), "request-create")
	input := fixture.validCreateInput()
	created, replayed, err := fixture.cases.Create(ctx, fixture.promoter, "case-key-1", input)
	if err != nil {
		t.Fatalf("create case: %v", err)
	}
	if replayed {
		t.Fatal("first request unexpectedly replayed")
	}
	if created.Status != domain.CaseConsentPending || created.OwnerOrganization != fixture.promoter.Organization.ID {
		t.Fatalf("unexpected case: %+v", created)
	}
	if created.PassportFingerprint == input.PassportNumber || len(created.PassportFingerprint) != 64 {
		t.Fatalf("passport was not irreversibly fingerprinted: %q", created.PassportFingerprint)
	}
	details, err := fixture.cases.Get(ctx, fixture.promoter, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(details.Segments) != 1 || details.Segments[0].Kind != domain.SegmentArrivalTransfer {
		t.Fatalf("expected initial arrival segment, got %+v", details.Segments)
	}
	active, err := fixture.store.HasActiveConsent(ctx, created.ID, fixture.receiver.Organization.ID,
		domain.ConsentPassportVerification, fixture.clock.Now())
	if err != nil || !active {
		t.Fatalf("expected initial consent, active=%v err=%v", active, err)
	}
	events, total, err := fixture.audits.List(ctx, fixture.promoter, repository.AuditFilter{ObjectID: created.ID, Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(events) != 1 || events[0].RequestID != "request-create" {
		t.Fatalf("unexpected audit events: total=%d values=%+v", total, events)
	}
}

func TestCreateCaseReplaysSameRequestAndRejectsChangedPayload(t *testing.T) {
	fixture := newServiceFixture(t)
	input := fixture.validCreateInput()
	first, replayed, err := fixture.cases.Create(context.Background(), fixture.promoter, "stable-key", input)
	if err != nil || replayed {
		t.Fatalf("first create: replayed=%v err=%v", replayed, err)
	}
	second, replayed, err := fixture.cases.Create(context.Background(), fixture.promoter, "stable-key", input)
	if err != nil || !replayed {
		t.Fatalf("second create: replayed=%v err=%v", replayed, err)
	}
	if second.ID != first.ID {
		t.Fatalf("expected replayed id %s, got %s", first.ID, second.ID)
	}
	input.PartySize++
	if _, _, err = fixture.cases.Create(context.Background(), fixture.promoter, "stable-key", input); !errors.Is(err, domain.ErrIdempotencyReuse) {
		t.Fatalf("expected changed payload conflict, got %v", err)
	}
	values, total, err := fixture.cases.List(context.Background(), fixture.promoter, repository.CaseFilter{Limit: 20})
	if err != nil {
		t.Fatal(err)
	}
	if total != 1 || len(values) != 1 {
		t.Fatalf("idempotency created duplicates: total=%d len=%d", total, len(values))
	}
}

func TestCreateCaseRejectsUnauthorizedRoleAndMissingKey(t *testing.T) {
	fixture := newServiceFixture(t)
	input := fixture.validCreateInput()
	if _, _, err := fixture.cases.Create(context.Background(), fixture.operator, "operator-key", input); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected operator forbidden, got %v", err)
	}
	if _, _, err := fixture.cases.Create(context.Background(), fixture.promoter, "", input); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("expected missing idempotency key validation, got %v", err)
	}
	input.PassportNumber = ""
	if _, _, err := fixture.cases.Create(context.Background(), fixture.promoter, "blank-passport", input); !errors.Is(err, domain.ErrValidation) {
		t.Fatalf("expected blank passport validation, got %v", err)
	}
}

func TestCaseReadRequiresOwnershipOrPurposeSpecificConsent(t *testing.T) {
	fixture := newServiceFixture(t)
	created := fixture.createCase(t, "visibility-key")
	if _, err := fixture.cases.Get(context.Background(), fixture.receiver, created.ID); err != nil {
		t.Fatalf("immigration consent should allow read: %v", err)
	}
	if _, err := fixture.cases.Get(context.Background(), fixture.operator, created.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("operator without consent should be forbidden, got %v", err)
	}
	filterValues, total, err := fixture.cases.List(context.Background(), fixture.operator, repository.CaseFilter{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if total != 0 || len(filterValues) != 0 {
		t.Fatalf("operator list leaked case: total=%d values=%+v", total, filterValues)
	}
}

func TestCaseTransitionEnforcesOwnerRoleVersionAndStateMachine(t *testing.T) {
	fixture := newServiceFixture(t)
	created := fixture.createCase(t, "transition-key")
	if _, err := fixture.cases.Transition(context.Background(), fixture.receiver, created.ID, created.Version, domain.CasePlanning); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("expected non-owner forbidden, got %v", err)
	}
	if _, err := fixture.cases.Transition(context.Background(), fixture.promoter, created.ID, created.Version+1, domain.CasePlanning); !errors.Is(err, domain.ErrVersionConflict) {
		t.Fatalf("expected stale version conflict, got %v", err)
	}
	if _, err := fixture.cases.Transition(context.Background(), fixture.promoter, created.ID, created.Version, domain.CaseArrivalReady); !errors.Is(err, domain.ErrInvalidTransition) {
		t.Fatalf("expected skipped state rejected, got %v", err)
	}
	planning, err := fixture.cases.Transition(context.Background(), fixture.promoter, created.ID, created.Version, domain.CasePlanning)
	if err != nil {
		t.Fatal(err)
	}
	if planning.Version != created.Version+1 || planning.Status != domain.CasePlanning {
		t.Fatalf("unexpected planning state: %+v", planning)
	}
}

func TestItineraryBatchIsAtomicAndRejectsOverlap(t *testing.T) {
	fixture := newServiceFixture(t)
	created := fixture.createCase(t, "itinerary-key")
	planning, err := fixture.cases.Transition(context.Background(), fixture.promoter, created.ID, created.Version, domain.CasePlanning)
	if err != nil {
		t.Fatal(err)
	}
	start := created.ArrivalAt.Add(2 * time.Hour)
	inputs := []AddSegmentInput{
		{Kind: domain.SegmentScenicVisit, StartsAt: start, EndsAt: start.Add(2 * time.Hour), Capacity: created.PartySize},
		{Kind: domain.SegmentAccommodation, StartsAt: start.Add(time.Hour), EndsAt: start.Add(4 * time.Hour), Capacity: created.PartySize},
	}
	if _, _, err = fixture.itineraries.AddBatch(context.Background(), fixture.promoter, created.ID, planning.Version, inputs); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected overlap conflict, got %v", err)
	}
	details, err := fixture.cases.Get(context.Background(), fixture.promoter, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(details.Segments) != 1 {
		t.Fatalf("failed batch left partial segments: %+v", details.Segments)
	}
	if details.Case.Version != planning.Version {
		t.Fatalf("failed batch changed case version: %d", details.Case.Version)
	}
}

func TestItineraryBatchAddsOrderedSegmentsAndAdvancesCaseVersion(t *testing.T) {
	fixture := newServiceFixture(t)
	created := fixture.createCase(t, "itinerary-success-key")
	planning, err := fixture.cases.Transition(context.Background(), fixture.promoter, created.ID, created.Version, domain.CasePlanning)
	if err != nil {
		t.Fatal(err)
	}
	start := created.ArrivalAt.Add(2 * time.Hour)
	inputs := []AddSegmentInput{
		{Kind: domain.SegmentScenicVisit, StartsAt: start, EndsAt: start.Add(time.Hour), Capacity: created.PartySize},
		{Kind: domain.SegmentAccommodation, StartsAt: start.Add(time.Hour), EndsAt: start.Add(5 * time.Hour), Capacity: created.PartySize},
	}
	segments, updated, err := fixture.itineraries.AddBatch(context.Background(), fixture.promoter, created.ID, planning.Version, inputs)
	if err != nil {
		t.Fatal(err)
	}
	if len(segments) != 2 || updated.Version != planning.Version+1 {
		t.Fatalf("unexpected itinerary result: segments=%+v case=%+v", segments, updated)
	}
	details, err := fixture.cases.Get(context.Background(), fixture.promoter, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(details.Segments) != 3 {
		t.Fatalf("expected initial plus two segments, got %d", len(details.Segments))
	}
	for index := 1; index < len(details.Segments); index++ {
		if details.Segments[index].StartsAt.Before(details.Segments[index-1].StartsAt) {
			t.Fatalf("segments not ordered: %+v", details.Segments)
		}
	}
}

func TestRequestDeduplicationAndKindMismatch(t *testing.T) {
	fixture := newServiceFixture(t)
	created := fixture.createCase(t, "request-case-key")
	input := CreateRequestInput{CaseID: created.ID, Kind: domain.RequestPayment, Channel: "email",
		ExternalReference: "payment-42", DueAt: fixture.clock.Now().Add(time.Hour)}
	first, replayed, err := fixture.requests.Create(context.Background(), fixture.promoter, input)
	if err != nil || replayed {
		t.Fatalf("first request: replayed=%v err=%v", replayed, err)
	}
	second, replayed, err := fixture.requests.Create(context.Background(), fixture.promoter, input)
	if err != nil || !replayed || second.ID != first.ID {
		t.Fatalf("duplicate request: value=%+v replayed=%v err=%v", second, replayed, err)
	}
	input.Kind = domain.RequestTicketing
	if _, _, err = fixture.requests.Create(context.Background(), fixture.promoter, input); !errors.Is(err, domain.ErrIdempotencyReuse) {
		t.Fatalf("expected external reference mismatch, got %v", err)
	}
}

func TestLostContactRequestEscalatesRequestAndCaseAtomically(t *testing.T) {
	fixture := newServiceFixture(t)
	created := fixture.createCase(t, "lost-contact-key")
	request, _, err := fixture.requests.Create(context.Background(), fixture.promoter, CreateRequestInput{
		CaseID: created.ID, Kind: domain.RequestLostContact, Channel: "phone", ExternalReference: "call-42",
		DueAt: fixture.clock.Now().Add(30 * time.Minute),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = fixture.requests.EscalateOverdue(context.Background(), request.ID); !domain.IsRetryable(err) {
		t.Fatalf("expected early escalation retryable, got %v", err)
	}
	fixture.clock.Advance(31 * time.Minute)
	if err = fixture.requests.EscalateOverdue(context.Background(), request.ID); err != nil {
		t.Fatalf("escalate overdue: %v", err)
	}
	storedRequest, err := fixture.store.GetRequest(context.Background(), request.ID)
	if err != nil {
		t.Fatal(err)
	}
	storedCase, err := fixture.store.GetCase(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if storedRequest.Status != domain.RequestEscalated || storedCase.Status != domain.CaseEscalated {
		t.Fatalf("expected both escalated, request=%s case=%s", storedRequest.Status, storedCase.Status)
	}
}

func TestHandoffAcceptanceTransfersOwnershipExactlyOnce(t *testing.T) {
	fixture := newServiceFixture(t)
	created := fixture.createCase(t, "handoff-key")
	handoff, err := fixture.handoffs.Request(context.Background(), fixture.promoter, RequestHandoffInput{
		CaseID: created.ID, ToOrganization: fixture.receiver.Organization.ID,
		ExpectedCaseVersion: created.Version, ExpiresAt: fixture.clock.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	accepted, caseValue, err := fixture.handoffs.Accept(context.Background(), fixture.receiver, handoff.ID, handoff.Version, created.Version)
	if err != nil {
		t.Fatal(err)
	}
	if accepted.Status != domain.HandoffAccepted || caseValue.OwnerOrganization != fixture.receiver.Organization.ID {
		t.Fatalf("handoff did not transfer ownership: handoff=%+v case=%+v", accepted, caseValue)
	}
	if _, _, err = fixture.handoffs.Accept(context.Background(), fixture.receiver, handoff.ID, handoff.Version, created.Version); !errors.Is(err, domain.ErrVersionConflict) {
		t.Fatalf("expected repeated accept version conflict, got %v", err)
	}
	if _, err = fixture.cases.Transition(context.Background(), fixture.promoter, created.ID, caseValue.Version, domain.CasePlanning); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("old owner retained write access: %v", err)
	}
}

func TestConcurrentHandoffAcceptanceHasSingleWinner(t *testing.T) {
	fixture := newServiceFixture(t)
	created := fixture.createCase(t, "handoff-concurrent-key")
	handoff, err := fixture.handoffs.Request(context.Background(), fixture.promoter, RequestHandoffInput{
		CaseID: created.ID, ToOrganization: fixture.receiver.Organization.ID,
		ExpectedCaseVersion: created.Version, ExpiresAt: fixture.clock.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var wait sync.WaitGroup
	for index := 0; index < 2; index++ {
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			_, _, acceptErr := fixture.handoffs.Accept(context.Background(), fixture.receiver, handoff.ID, handoff.Version, created.Version)
			results <- acceptErr
		}()
	}
	close(start)
	wait.Wait()
	close(results)
	var success, rejected int
	for result := range results {
		if result == nil {
			success++
		} else if errors.Is(result, domain.ErrVersionConflict) || domain.IsRetryable(result) {
			rejected++
		} else {
			t.Fatalf("unexpected result: %v", result)
		}
	}
	if success != 1 || rejected != 1 {
		t.Fatalf("expected one winner, success=%d rejected=%d", success, rejected)
	}
}

func TestImmigrationOfficerCannotCoordinateOwnedCase(t *testing.T) {
	fixture := newServiceFixture(t)
	created := fixture.createCase(t, "immigration-boundary-key")
	handoff, err := fixture.handoffs.Request(context.Background(), fixture.promoter, RequestHandoffInput{
		CaseID: created.ID, ToOrganization: fixture.receiver.Organization.ID,
		ExpectedCaseVersion: created.Version, ExpiresAt: fixture.clock.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	caseValue, err := fixture.cases.Transition(context.Background(), fixture.promoter, created.ID, created.Version, domain.CasePlanning)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = fixture.handoffs.Accept(context.Background(), fixture.receiver, handoff.ID, handoff.Version, caseValue.Version); err != nil {
		t.Fatalf("immigration officer should accept handoff: %v", err)
	}
	owned, err := fixture.store.GetCase(context.Background(), created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if owned.OwnerOrganization != fixture.receiver.Organization.ID {
		t.Fatalf("expected ownership transferred to immigration org, got %s", owned.OwnerOrganization)
	}
	if _, err = fixture.cases.Transition(context.Background(), fixture.receiver, created.ID, owned.Version, domain.CaseArrivalReady); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("immigration officer should not transition owned case, got %v", err)
	}
	start := created.ArrivalAt.Add(2 * time.Hour)
	inputs := []AddSegmentInput{{Kind: domain.SegmentScenicVisit, StartsAt: start, EndsAt: start.Add(time.Hour), Capacity: created.PartySize}}
	if _, _, err = fixture.itineraries.AddBatch(context.Background(), fixture.receiver, created.ID, owned.Version, inputs); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("immigration officer should not edit itinerary of owned case, got %v", err)
	}
	if _, _, err = fixture.requests.Create(context.Background(), fixture.receiver, CreateRequestInput{
		CaseID: created.ID, Kind: domain.RequestPayment, Channel: "email", ExternalReference: "immigration-42",
		DueAt: fixture.clock.Now().Add(time.Hour),
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("immigration officer should not create requests on owned case, got %v", err)
	}
	if _, err = fixture.handoffs.Request(context.Background(), fixture.receiver, RequestHandoffInput{
		CaseID: created.ID, ToOrganization: fixture.promoter.Organization.ID,
		ExpectedCaseVersion: owned.Version, ExpiresAt: fixture.clock.Now().Add(time.Hour),
	}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("immigration officer should not request handoff from owned case, got %v", err)
	}
	if _, err = fixture.cases.Get(context.Background(), fixture.receiver, created.ID); err != nil {
		t.Fatalf("immigration officer should still read owned case for verification, got %v", err)
	}
}

func TestCaseClosureRequiresCompletedDeparture(t *testing.T) {
	fixture := newServiceFixture(t)
	created := fixture.createCase(t, "close-key")
	current := created
	for _, target := range []domain.CaseStatus{domain.CasePlanning, domain.CaseArrivalReady, domain.CaseInService, domain.CaseDeparturePending} {
		var err error
		current, err = fixture.cases.Transition(context.Background(), fixture.promoter, current.ID, current.Version, target)
		if err != nil {
			t.Fatalf("transition to %s: %v", target, err)
		}
	}
	if _, err := fixture.cases.Transition(context.Background(), fixture.promoter, current.ID, current.Version, domain.CaseClosed); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected incomplete departure conflict, got %v", err)
	}
	departure := domain.ItinerarySegment{ID: "segment_departure_done", CaseID: current.ID, Kind: domain.SegmentDeparture,
		Status: domain.SegmentCompleted, StartsAt: current.DepartureAt.Add(-time.Hour), EndsAt: current.DepartureAt,
		Capacity: current.PartySize, Version: 1, CreatedAt: fixture.clock.Now(), UpdatedAt: fixture.clock.Now()}
	if err := fixture.store.RunInTransaction(context.Background(), func(tx repository.Tx) error {
		return tx.CreateSegment(context.Background(), departure)
	}); err != nil {
		t.Fatal(err)
	}
	closed, err := fixture.cases.Transition(context.Background(), fixture.promoter, current.ID, current.Version, domain.CaseClosed)
	if err != nil {
		t.Fatalf("close with completed departure: %v", err)
	}
	if closed.Status != domain.CaseClosed {
		t.Fatalf("expected closed, got %s", closed.Status)
	}
}

func newServiceFixture(t *testing.T) *serviceFixture {
	t.Helper()
	clock := timeutil.NewManualClock(time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC))
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "service.db"), clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	promoterOrg := domain.Organization{ID: "org_promotion", Name: "Promotion", Kind: domain.OrganizationPromotion,
		TimeZone: "Asia/Shanghai", Enabled: true, CreatedAt: clock.Now(), UpdatedAt: clock.Now()}
	receiverOrg := domain.Organization{ID: "org_receiver", Name: "Immigration", Kind: domain.OrganizationImmigration,
		TimeZone: "Asia/Shanghai", Enabled: true, CreatedAt: clock.Now(), UpdatedAt: clock.Now()}
	operatorOrg := domain.Organization{ID: "org_operator", Name: "Operator", Kind: domain.OrganizationOperator,
		TimeZone: "Asia/Shanghai", Enabled: true, CreatedAt: clock.Now(), UpdatedAt: clock.Now()}
	for _, organization := range []domain.Organization{promoterOrg, receiverOrg, operatorOrg} {
		if err = store.CreateOrganization(context.Background(), organization); err != nil {
			t.Fatal(err)
		}
	}
	promoter := domain.User{ID: "user_promoter", Organization: promoterOrg, Email: "promoter@example.test",
		PasswordHash: "unused", DisplayName: "Promoter", Role: domain.RolePromoter, Active: true, CreatedAt: clock.Now(), UpdatedAt: clock.Now()}
	receiver := domain.User{ID: "user_receiver", Organization: receiverOrg, Email: "receiver@example.test",
		PasswordHash: "unused", DisplayName: "Receiver", Role: domain.RoleImmigrationOfficer, Active: true, CreatedAt: clock.Now(), UpdatedAt: clock.Now()}
	operator := domain.User{ID: "user_operator", Organization: operatorOrg, Email: "operator@example.test",
		PasswordHash: "unused", DisplayName: "Operator", Role: domain.RoleScenicOperator, Active: true, CreatedAt: clock.Now(), UpdatedAt: clock.Now()}
	for _, user := range []domain.User{promoter, receiver, operator} {
		if err = store.CreateUser(context.Background(), user); err != nil {
			t.Fatal(err)
		}
	}
	access := NewAccessPolicy(store, clock)
	idem := idempotency.NewService(store, clock, 24*time.Hour)
	return &serviceFixture{
		store: store, clock: clock, promoter: promoter, receiver: receiver, operator: operator,
		cases:    NewCaseService(store, clock, idem, access),
		requests: NewRequestService(store, clock, access), handoffs: NewHandoffService(store, clock, access),
		itineraries: NewItineraryService(store, clock, access), audits: NewAuditService(store),
	}
}

func (f *serviceFixture) validCreateInput() CreateCaseInput {
	arrival := f.clock.Now().Add(48 * time.Hour)
	return CreateCaseInput{
		Reference: "LS-FOUNDATION-001", TravelerName: "International Visitor", PassportNumber: "P-12345678",
		PreferredLanguage: "en", PartySize: 3, ArrivalAt: arrival, DepartureAt: arrival.Add(4 * 24 * time.Hour),
		ContactDeadline: arrival.Add(-24 * time.Hour), InitialConsentOrganization: f.receiver.Organization.ID,
		InitialConsentScope: domain.ConsentPassportVerification, InitialConsentExpiresAt: arrival.Add(24 * time.Hour),
		ArrivalWindowEndsAt: arrival.Add(time.Hour),
	}
}

func (f *serviceFixture) createCase(t *testing.T, key string) domain.TravelerCase {
	t.Helper()
	input := f.validCreateInput()
	input.Reference += "-" + key
	value, _, err := f.cases.Create(context.Background(), f.promoter, key, input)
	if err != nil {
		t.Fatalf("create fixture case: %v", err)
	}
	return value
}
