package domain

import (
	"errors"
	"testing"
	"time"
)

func TestTravelerCaseValidateNewAcceptsCoherentLead(t *testing.T) {
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	value := validTravelerCase(now)
	if err := value.ValidateNew(); err != nil {
		t.Fatalf("expected valid case, got %v", err)
	}
}

func TestTravelerCaseValidateNewRejectsIdentityAndScheduleProblems(t *testing.T) {
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		mutate func(*TravelerCase)
		field  string
	}{
		{name: "missing id", mutate: func(value *TravelerCase) { value.ID = "" }, field: "case.id"},
		{name: "missing reference", mutate: func(value *TravelerCase) { value.Reference = "" }, field: "case.reference"},
		{name: "missing origin", mutate: func(value *TravelerCase) { value.OriginOrganization = "" }, field: "case.organization"},
		{name: "missing owner", mutate: func(value *TravelerCase) { value.OwnerOrganization = "" }, field: "case.organization"},
		{name: "missing traveler", mutate: func(value *TravelerCase) { value.TravelerName = "" }, field: "case.traveler_name"},
		{name: "short fingerprint", mutate: func(value *TravelerCase) { value.PassportFingerprint = "short" }, field: "case.passport_fingerprint"},
		{name: "missing language", mutate: func(value *TravelerCase) { value.PreferredLanguage = "" }, field: "case.preferred_language"},
		{name: "zero party", mutate: func(value *TravelerCase) { value.PartySize = 0 }, field: "case.party_size"},
		{name: "huge party", mutate: func(value *TravelerCase) { value.PartySize = 101 }, field: "case.party_size"},
		{name: "wrong initial status", mutate: func(value *TravelerCase) { value.Status = CasePlanning }, field: "case.status"},
		{name: "arrival after departure", mutate: func(value *TravelerCase) { value.ArrivalAt = value.DepartureAt }, field: "case.schedule"},
		{name: "deadline after arrival", mutate: func(value *TravelerCase) { value.ContactDeadline = value.ArrivalAt.Add(time.Minute) }, field: "case.contact_deadline"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			value := validTravelerCase(now)
			test.mutate(&value)
			err := value.ValidateNew()
			if !errors.Is(err, ErrValidation) {
				t.Fatalf("expected validation error, got %v", err)
			}
			var fieldErr *FieldError
			if !errors.As(err, &fieldErr) {
				t.Fatalf("expected FieldError, got %T", err)
			}
			if fieldErr.Field != test.field {
				t.Fatalf("expected field %s, got %s", test.field, fieldErr.Field)
			}
		})
	}
}

func TestCaseStatusTransitionsCoverOperationalLifecycle(t *testing.T) {
	tests := []struct {
		from CaseStatus
		to   CaseStatus
	}{
		{CaseLead, CaseConsentPending},
		{CaseConsentPending, CasePlanning},
		{CasePlanning, CaseArrivalReady},
		{CaseArrivalReady, CaseInService},
		{CaseInService, CaseDeparturePending},
		{CaseDeparturePending, CaseClosed},
		{CaseLead, CaseEscalated},
		{CasePlanning, CaseEscalated},
		{CaseInService, CasePlanning},
		{CaseEscalated, CaseInService},
	}
	for _, test := range tests {
		if !test.from.CanTransition(test.to) {
			t.Errorf("expected %s -> %s to be allowed", test.from, test.to)
		}
	}
}

func TestTravelerCaseTransitionUpdatesVersionAndTimestamp(t *testing.T) {
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	value := validTravelerCase(now)
	value.Status = CaseConsentPending
	updatedAt := now.Add(30 * time.Minute)
	updated, err := value.Transition(CasePlanning, updatedAt)
	if err != nil {
		t.Fatalf("transition failed: %v", err)
	}
	if updated.Status != CasePlanning {
		t.Fatalf("expected planning, got %s", updated.Status)
	}
	if updated.Version != value.Version+1 {
		t.Fatalf("expected version %d, got %d", value.Version+1, updated.Version)
	}
	if !updated.UpdatedAt.Equal(updatedAt) {
		t.Fatalf("expected updated time %s, got %s", updatedAt, updated.UpdatedAt)
	}
	if value.Status != CaseConsentPending {
		t.Fatalf("transition mutated source value: %s", value.Status)
	}
}

func TestTravelerCaseTransitionRejectsSkippedStage(t *testing.T) {
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	value := validTravelerCase(now)
	value.Status = CaseConsentPending
	_, err := value.Transition(CaseArrivalReady, now.Add(time.Hour))
	if !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("expected invalid transition, got %v", err)
	}
	var stateErr *StateError
	if !errors.As(err, &stateErr) {
		t.Fatalf("expected StateError, got %T", err)
	}
	if stateErr.From != string(CaseConsentPending) || stateErr.To != string(CaseArrivalReady) {
		t.Fatalf("unexpected state error: %+v", stateErr)
	}
}

func TestTravelerCaseVisibilityUsesOwnershipAndScopedGrant(t *testing.T) {
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	value := validTravelerCase(now)
	tests := []struct {
		name    string
		user    User
		granted bool
		want    bool
	}{
		{name: "origin sees case", user: userFor("org_origin", RolePromoter, OrganizationPromotion), want: true},
		{name: "owner sees case", user: userFor("org_owner", RoleReceptionCoordinator, OrganizationReception), want: true},
		{name: "immigration with grant", user: userFor("org_immigration", RoleImmigrationOfficer, OrganizationImmigration), granted: true, want: true},
		{name: "operator with grant", user: userFor("org_operator", RoleScenicOperator, OrganizationOperator), granted: true, want: true},
		{name: "promoter grant is insufficient", user: userFor("org_other", RolePromoter, OrganizationPromotion), granted: true, want: false},
		{name: "immigration without grant", user: userFor("org_immigration", RoleImmigrationOfficer, OrganizationImmigration), want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := value.CanBeSeenBy(test.user, test.granted); got != test.want {
				t.Fatalf("expected %v, got %v", test.want, got)
			}
		})
	}
}

func TestConsentGrantActiveAtHonorsExpiryAndRevocation(t *testing.T) {
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	grant := ConsentGrant{ExpiresAt: now.Add(time.Hour)}
	if !grant.ActiveAt(now) {
		t.Fatal("expected grant active before expiry")
	}
	if grant.ActiveAt(now.Add(time.Hour)) {
		t.Fatal("expected grant inactive at expiry")
	}
	revoked := now.Add(10 * time.Minute)
	grant.RevokedAt = &revoked
	if grant.ActiveAt(now) {
		t.Fatal("expected revoked grant inactive")
	}
}

func TestConsentGrantRevokeIsVersionedAndIdempotencyIsRejected(t *testing.T) {
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	grant := ConsentGrant{Version: 4, ExpiresAt: now.Add(time.Hour)}
	revoked, err := grant.Revoke(now)
	if err != nil {
		t.Fatalf("revoke failed: %v", err)
	}
	if revoked.Version != 5 || revoked.RevokedAt == nil || !revoked.RevokedAt.Equal(now) {
		t.Fatalf("unexpected revoked grant: %+v", revoked)
	}
	if _, err = revoked.Revoke(now.Add(time.Minute)); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected conflict on second revoke, got %v", err)
	}
}

func validTravelerCase(now time.Time) TravelerCase {
	return TravelerCase{
		ID: "case_1", Reference: "LS-2026-001", OriginOrganization: "org_origin",
		OwnerOrganization: "org_owner", TravelerName: "Test Visitor",
		PassportFingerprint: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		PreferredLanguage:   "en", PartySize: 3, Status: CaseLead,
		ArrivalAt: now.Add(48 * time.Hour), DepartureAt: now.Add(120 * time.Hour),
		ContactDeadline: now.Add(24 * time.Hour), Version: 1, CreatedAt: now, UpdatedAt: now,
	}
}

func userFor(organizationID string, role Role, kind OrganizationKind) User {
	return User{
		ID: "user_" + organizationID, Email: organizationID + "@example.test", DisplayName: "Test User",
		Role: role, Active: true,
		Organization: Organization{ID: organizationID, Name: organizationID, Kind: kind, TimeZone: "Asia/Shanghai", Enabled: true},
	}
}
