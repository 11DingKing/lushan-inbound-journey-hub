package domain

import (
	"errors"
	"testing"
	"time"
)

func TestItinerarySegmentValidateCoversKindsAndSchedule(t *testing.T) {
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	for _, kind := range []SegmentKind{SegmentArrivalTransfer, SegmentAccommodation, SegmentScenicVisit, SegmentDeparture} {
		t.Run(string(kind), func(t *testing.T) {
			value := ItinerarySegment{ID: "segment", CaseID: "case", Kind: kind, Status: SegmentPlanned,
				StartsAt: now, EndsAt: now.Add(time.Hour), Capacity: 2}
			if err := value.Validate(); err != nil {
				t.Fatalf("valid segment rejected: %v", err)
			}
		})
	}
	tests := []struct {
		name   string
		mutate func(*ItinerarySegment)
	}{
		{name: "missing identity", mutate: func(value *ItinerarySegment) { value.ID = "" }},
		{name: "unknown kind", mutate: func(value *ItinerarySegment) { value.Kind = "unknown" }},
		{name: "empty schedule", mutate: func(value *ItinerarySegment) { value.EndsAt = value.StartsAt }},
		{name: "negative capacity", mutate: func(value *ItinerarySegment) { value.Capacity = -1 }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			value := ItinerarySegment{ID: "segment", CaseID: "case", Kind: SegmentScenicVisit, Status: SegmentPlanned,
				StartsAt: now, EndsAt: now.Add(time.Hour), Capacity: 2}
			test.mutate(&value)
			if err := value.Validate(); !errors.Is(err, ErrValidation) {
				t.Fatalf("expected validation error, got %v", err)
			}
		})
	}
}

func TestServiceRequestLifecycleSetsResolutionTime(t *testing.T) {
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	value := ServiceRequest{ID: "request", CaseID: "case", Kind: RequestPayment, Status: RequestOpen,
		Channel: "wechat", ExternalReference: "pay-1", DueAt: now.Add(time.Hour), Version: 1}
	assigned, err := value.Transition(RequestAssigned, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("assign failed: %v", err)
	}
	inProgress, err := assigned.Transition(RequestInProgress, now.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("start failed: %v", err)
	}
	resolvedAt := now.Add(3 * time.Minute)
	resolved, err := inProgress.Transition(RequestResolved, resolvedAt)
	if err != nil {
		t.Fatalf("resolve failed: %v", err)
	}
	if resolved.ResolvedAt == nil || !resolved.ResolvedAt.Equal(resolvedAt) {
		t.Fatalf("expected resolution time %s, got %v", resolvedAt, resolved.ResolvedAt)
	}
	if resolved.Version != 4 {
		t.Fatalf("expected version 4, got %d", resolved.Version)
	}
}

func TestServiceRequestRejectsInvalidTransitions(t *testing.T) {
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	tests := []struct {
		from RequestStatus
		to   RequestStatus
	}{
		{RequestOpen, RequestResolved},
		{RequestAssigned, RequestResolved},
		{RequestResolved, RequestOpen},
		{RequestFailed, RequestAssigned},
	}
	for _, test := range tests {
		value := ServiceRequest{Status: test.from, Version: 1}
		if _, err := value.Transition(test.to, now); !errors.Is(err, ErrInvalidTransition) {
			t.Errorf("expected %s -> %s rejected, got %v", test.from, test.to, err)
		}
	}
}

func TestServiceRequestValidateNewEnforcesDeduplicationIdentity(t *testing.T) {
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	value := ServiceRequest{ID: "request", CaseID: "case", Kind: RequestTicketing, Status: RequestOpen,
		Channel: "email", ExternalReference: "mail-1", DueAt: now.Add(time.Hour)}
	if err := value.ValidateNew(); err != nil {
		t.Fatalf("valid request rejected: %v", err)
	}
	value.Channel = ""
	if err := value.ValidateNew(); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected missing channel rejected, got %v", err)
	}
	value.Channel = "email"
	value.Status = RequestAssigned
	if err := value.ValidateNew(); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected non-open initial status rejected, got %v", err)
	}
}

func TestCaseHandoffAcceptHonorsDeadlineAndVersion(t *testing.T) {
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	value := CaseHandoff{ID: "handoff", CaseID: "case", FromOrganization: "from", ToOrganization: "to",
		RequestedBy: "requester", Status: HandoffPending, ExpiresAt: now.Add(time.Hour), Version: 2}
	accepted, err := value.Accept("acceptor", now.Add(time.Minute))
	if err != nil {
		t.Fatalf("accept failed: %v", err)
	}
	if accepted.Status != HandoffAccepted || accepted.AcceptedBy == nil || *accepted.AcceptedBy != "acceptor" {
		t.Fatalf("unexpected accepted handoff: %+v", accepted)
	}
	if accepted.Version != 3 {
		t.Fatalf("expected version 3, got %d", accepted.Version)
	}
	expired := value
	expired.ExpiresAt = now
	if _, err = expired.Accept("acceptor", now); !errors.Is(err, ErrExpired) {
		t.Fatalf("expected expired handoff rejected, got %v", err)
	}
}

func TestCaseHandoffValidateRejectsSelfAndPastDeadline(t *testing.T) {
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	value := CaseHandoff{FromOrganization: "same", ToOrganization: "same", Status: HandoffPending, ExpiresAt: now.Add(time.Hour)}
	if err := value.ValidateNew(now); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected self handoff rejected, got %v", err)
	}
	value.ToOrganization = "other"
	value.ExpiresAt = now
	if err := value.ValidateNew(now); !errors.Is(err, ErrValidation) {
		t.Fatalf("expected expired deadline rejected, got %v", err)
	}
}

func TestServicePointOpeningHoursHandleDayAndOvernightWindows(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	day := ServicePoint{TimeZone: "Asia/Shanghai", OpensMinute: 9 * 60, ClosesMinute: 17 * 60, Enabled: true}
	tests := []struct {
		name string
		at   time.Time
		want bool
	}{
		{name: "before opening", at: time.Date(2026, 8, 25, 8, 59, 0, 0, location), want: false},
		{name: "at opening", at: time.Date(2026, 8, 25, 9, 0, 0, 0, location), want: true},
		{name: "before closing", at: time.Date(2026, 8, 25, 16, 59, 0, 0, location), want: true},
		{name: "at closing", at: time.Date(2026, 8, 25, 17, 0, 0, 0, location), want: false},
	}
	for _, test := range tests {
		open, openErr := day.IsOpen(test.at)
		if openErr != nil || open != test.want {
			t.Errorf("%s: expected %v, got %v, err=%v", test.name, test.want, open, openErr)
		}
	}
	overnight := ServicePoint{TimeZone: "Asia/Shanghai", OpensMinute: 22 * 60, ClosesMinute: 6 * 60, Enabled: true}
	late, _ := overnight.IsOpen(time.Date(2026, 8, 25, 23, 0, 0, 0, location))
	early, _ := overnight.IsOpen(time.Date(2026, 8, 26, 5, 30, 0, 0, location))
	noon, _ := overnight.IsOpen(time.Date(2026, 8, 26, 12, 0, 0, 0, location))
	if !late || !early || noon {
		t.Fatalf("unexpected overnight results: late=%v early=%v noon=%v", late, early, noon)
	}
}

func TestSessionIsActiveChecksRevocationExpiryAndPrincipalState(t *testing.T) {
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	activeUser := userFor("org_owner", RoleReceptionCoordinator, OrganizationReception)
	session := Session{User: activeUser, ExpiresAt: now.Add(time.Hour)}
	if err := session.IsActive(now); err != nil {
		t.Fatalf("active session rejected: %v", err)
	}
	revokedAt := now.Add(-time.Minute)
	session.RevokedAt = &revokedAt
	if err := session.IsActive(now); !errors.Is(err, ErrRevoked) {
		t.Fatalf("expected revoked, got %v", err)
	}
	session.RevokedAt = nil
	session.ExpiresAt = now
	if err := session.IsActive(now); !errors.Is(err, ErrExpired) {
		t.Fatalf("expected expired, got %v", err)
	}
	session.ExpiresAt = now.Add(time.Hour)
	session.User.Active = false
	if err := session.IsActive(now); !errors.Is(err, ErrForbidden) {
		t.Fatalf("expected disabled user forbidden, got %v", err)
	}
}
