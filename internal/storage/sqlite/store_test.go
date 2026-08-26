package sqlite

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/timeutil"
)

func TestMigrateBuildsCompleteRelationalSchemaAndIsRepeatable(t *testing.T) {
	store, clock := newTestStore(t)
	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatalf("repeat migration failed: %v", err)
	}
	expected := []string{
		"schema_migrations", "organizations", "users", "sessions", "traveler_cases",
		"consent_grants", "service_points", "itinerary_segments", "service_requests",
		"case_handoffs", "worker_jobs", "audit_events", "idempotency_keys",
	}
	for _, table := range expected {
		var count int
		if err := store.db.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&count); err != nil {
			t.Fatalf("query table %s: %v", table, err)
		}
		if count != 1 {
			t.Errorf("expected table %s", table)
		}
	}
	var applied int
	if err := store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM schema_migrations`).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if applied != 1 {
		t.Fatalf("expected one applied migration, got %d", applied)
	}
	if !clock.Now().Equal(time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)) {
		t.Fatal("test clock unexpectedly changed")
	}
}

func TestForeignKeysAndUniqueConstraintsRejectInvalidWrites(t *testing.T) {
	store, clock := newTestStore(t)
	ctx := context.Background()
	seedIdentity(t, store, clock.Now())
	_, err := store.db.ExecContext(ctx, `
		INSERT INTO users(id, organization_id, email, password_hash, display_name, role, active, created_at, updated_at)
		VALUES ('orphan', 'missing', 'orphan@example.test', 'hash', 'Orphan', 'promoter', 1, ?, ?)`,
		timeText(clock.Now()), timeText(clock.Now()))
	if err == nil {
		t.Fatal("expected foreign key violation")
	}
	organization := testOrganization("org_duplicate", domain.OrganizationPromotion, clock.Now())
	if err = store.CreateOrganization(ctx, organization); err != nil {
		t.Fatal(err)
	}
	duplicate := testUser("user_duplicate", organization, domain.RolePromoter, "owner@example.test", clock.Now())
	if err = store.CreateUser(ctx, duplicate); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expected duplicate email conflict, got %v", err)
	}
}

func TestTransactionRollbackRemovesAllCrossEntityWrites(t *testing.T) {
	store, clock := newTestStore(t)
	ctx := context.Background()
	organization, user := seedIdentity(t, store, clock.Now())
	caseValue := testCase("case_rollback", organization.ID, clock.Now())
	segment := testSegment("segment_rollback", caseValue.ID, clock.Now())
	forced := errors.New("forced audit failure")
	err := store.RunInTransaction(ctx, func(tx repository.Tx) error {
		if err := tx.CreateCase(ctx, caseValue); err != nil {
			return err
		}
		if err := tx.CreateSegment(ctx, segment); err != nil {
			return err
		}
		if err := tx.CreateAudit(ctx, domain.AuditEvent{
			ActorID: user.ID, OrganizationID: organization.ID, ObjectType: "traveler_case",
			ObjectID: caseValue.ID, Action: "test", Result: "success", RequestID: "request", CreatedAt: clock.Now(),
		}); err != nil {
			return err
		}
		return forced
	})
	if !errors.Is(err, forced) {
		t.Fatalf("expected forced failure, got %v", err)
	}
	if _, err = store.GetCase(ctx, caseValue.ID); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("case survived rollback: %v", err)
	}
	segments, err := store.ListSegments(ctx, caseValue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(segments) != 0 {
		t.Fatalf("segments survived rollback: %+v", segments)
	}
	var auditCount int
	if err = store.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE object_id = ?`, caseValue.ID).Scan(&auditCount); err != nil {
		t.Fatal(err)
	}
	if auditCount != 0 {
		t.Fatalf("audit survived rollback: %d", auditCount)
	}
}

func TestCommittedCaseAndSessionSurviveDatabaseReopen(t *testing.T) {
	path := filepath.Join(t.TempDir(), "restart.db")
	now := time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC)
	clock := timeutil.NewManualClock(now)
	store, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	organization, user := seedIdentity(t, store, now)
	caseValue := testCase("case_restart", organization.ID, now)
	if err = store.RunInTransaction(context.Background(), func(tx repository.Tx) error {
		return tx.CreateCase(context.Background(), caseValue)
	}); err != nil {
		t.Fatal(err)
	}
	session := domain.Session{TokenHash: "token-restart", User: user, ExpiresAt: now.Add(time.Hour), CreatedAt: now}
	if err = store.CreateSession(context.Background(), session); err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path, clock)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	gotCase, err := reopened.GetCase(context.Background(), caseValue.ID)
	if err != nil {
		t.Fatalf("load case after restart: %v", err)
	}
	if gotCase.Reference != caseValue.Reference || gotCase.OwnerOrganization != organization.ID {
		t.Fatalf("unexpected case after restart: %+v", gotCase)
	}
	gotSession, err := reopened.FindSession(context.Background(), session.TokenHash)
	if err != nil {
		t.Fatalf("load session after restart: %v", err)
	}
	if gotSession.User.ID != user.ID || !gotSession.ExpiresAt.Equal(session.ExpiresAt) {
		t.Fatalf("unexpected session after restart: %+v", gotSession)
	}
}

func TestOptimisticCaseUpdateAllowsOnlyOneConcurrentWriter(t *testing.T) {
	store, clock := newTestStore(t)
	organization, _ := seedIdentity(t, store, clock.Now())
	caseValue := testCase("case_concurrent", organization.ID, clock.Now())
	if err := store.RunInTransaction(context.Background(), func(tx repository.Tx) error {
		return tx.CreateCase(context.Background(), caseValue)
	}); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var wait sync.WaitGroup
	for index := 0; index < 2; index++ {
		index := index
		wait.Add(1)
		go func() {
			defer wait.Done()
			<-start
			updated := caseValue
			updated.PreferredLanguage = fmt.Sprintf("language-%d", index)
			updated.Version = 2
			updated.UpdatedAt = clock.Now().Add(time.Duration(index+1) * time.Minute)
			results <- store.RunInTransaction(context.Background(), func(tx repository.Tx) error {
				return tx.UpdateCase(context.Background(), updated, 1)
			})
		}()
	}
	close(start)
	wait.Wait()
	close(results)
	var success, conflict int
	for result := range results {
		if result == nil {
			success++
		} else if errors.Is(result, domain.ErrVersionConflict) || domain.IsRetryable(result) {
			conflict++
		} else {
			t.Fatalf("unexpected concurrent result: %v", result)
		}
	}
	if success != 1 || conflict != 1 {
		t.Fatalf("expected one success and one conflict, got success=%d conflict=%d", success, conflict)
	}
	stored, err := store.GetCase(context.Background(), caseValue.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.Version != 2 {
		t.Fatalf("expected version 2, got %d", stored.Version)
	}
}

func TestListCasesAppliesVisibilityStatusLanguageAndPagination(t *testing.T) {
	store, clock := newTestStore(t)
	organization, user := seedIdentity(t, store, clock.Now())
	other := testOrganization("org_other", domain.OrganizationImmigration, clock.Now())
	if err := store.CreateOrganization(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 5; index++ {
		value := testCase(fmt.Sprintf("case_list_%d", index), organization.ID, clock.Now().Add(time.Duration(index)*time.Minute))
		if index%2 == 0 {
			value.PreferredLanguage = "fr"
		}
		if index == 4 {
			value.OwnerOrganization = other.ID
			value.OriginOrganization = other.ID
		}
		if err := store.RunInTransaction(context.Background(), func(tx repository.Tx) error {
			return tx.CreateCase(context.Background(), value)
		}); err != nil {
			t.Fatal(err)
		}
	}
	status := domain.CaseConsentPending
	values, total, err := store.ListCases(context.Background(), repository.CaseFilter{
		OrganizationID: organization.ID, Status: &status, Language: "fr", Limit: 1, Offset: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != 2 {
		t.Fatalf("expected two visible French cases, got %d", total)
	}
	if len(values) != 1 {
		t.Fatalf("expected one paged item, got %d", len(values))
	}
	if values[0].OwnerOrganization != user.Organization.ID {
		t.Fatalf("unexpected visibility leak: %+v", values[0])
	}
}

func TestConsentVisibilityAppearsThenDisappearsAfterRevocation(t *testing.T) {
	store, clock := newTestStore(t)
	owner, user := seedIdentity(t, store, clock.Now())
	consumer := testOrganization("org_consumer", domain.OrganizationImmigration, clock.Now())
	if err := store.CreateOrganization(context.Background(), consumer); err != nil {
		t.Fatal(err)
	}
	caseValue := testCase("case_consent", owner.ID, clock.Now())
	grant := domain.ConsentGrant{ID: "consent_test", CaseID: caseValue.ID, OrganizationID: consumer.ID,
		Scope: domain.ConsentPassportVerification, GrantedBy: user.ID, GrantedAt: clock.Now(),
		ExpiresAt: clock.Now().Add(time.Hour), Version: 1}
	if err := store.RunInTransaction(context.Background(), func(tx repository.Tx) error {
		if err := tx.CreateCase(context.Background(), caseValue); err != nil {
			return err
		}
		return tx.CreateConsent(context.Background(), grant)
	}); err != nil {
		t.Fatal(err)
	}
	active, err := store.HasActiveConsent(context.Background(), caseValue.ID, consumer.ID, grant.Scope, clock.Now())
	if err != nil || !active {
		t.Fatalf("expected active consent, active=%v err=%v", active, err)
	}
	if err = store.RunInTransaction(context.Background(), func(tx repository.Tx) error {
		return tx.RevokeConsent(context.Background(), grant.ID, grant.Version, clock.Now())
	}); err != nil {
		t.Fatal(err)
	}
	active, err = store.HasActiveConsent(context.Background(), caseValue.ID, consumer.ID, grant.Scope, clock.Now())
	if err != nil || active {
		t.Fatalf("expected revoked consent inactive, active=%v err=%v", active, err)
	}
}

func newTestStore(t *testing.T) (*Store, *timeutil.ManualClock) {
	t.Helper()
	clock := timeutil.NewManualClock(time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC))
	store, err := Open(filepath.Join(t.TempDir(), "test.db"), clock)
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() {
		if err := store.Close(); err != nil {
			t.Errorf("close test store: %v", err)
		}
	})
	return store, clock
}

func seedIdentity(t *testing.T, store *Store, now time.Time) (domain.Organization, domain.User) {
	t.Helper()
	organization := testOrganization("org_owner", domain.OrganizationReception, now)
	if err := store.CreateOrganization(context.Background(), organization); err != nil {
		t.Fatalf("create organization: %v", err)
	}
	user := testUser("user_owner", organization, domain.RoleReceptionCoordinator, "owner@example.test", now)
	if err := store.CreateUser(context.Background(), user); err != nil {
		t.Fatalf("create user: %v", err)
	}
	return organization, user
}

func testOrganization(id string, kind domain.OrganizationKind, now time.Time) domain.Organization {
	return domain.Organization{ID: id, Name: id, Kind: kind, TimeZone: "Asia/Shanghai", Enabled: true, CreatedAt: now, UpdatedAt: now}
}

func testUser(id string, organization domain.Organization, role domain.Role, email string, now time.Time) domain.User {
	return domain.User{ID: id, Organization: organization, Email: email, PasswordHash: "hash", DisplayName: id,
		Role: role, Active: true, CreatedAt: now, UpdatedAt: now}
}

func testCase(id, organizationID string, now time.Time) domain.TravelerCase {
	return domain.TravelerCase{
		ID: id, Reference: "REF-" + id, OriginOrganization: organizationID, OwnerOrganization: organizationID,
		TravelerName: "Visitor " + id, PassportFingerprint: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		PreferredLanguage: "en", PartySize: 2, Status: domain.CaseConsentPending,
		ArrivalAt: now.Add(48 * time.Hour), DepartureAt: now.Add(120 * time.Hour),
		ContactDeadline: now.Add(24 * time.Hour), Version: 1, CreatedAt: now, UpdatedAt: now,
	}
}

func testSegment(id, caseID string, now time.Time) domain.ItinerarySegment {
	return domain.ItinerarySegment{ID: id, CaseID: caseID, Kind: domain.SegmentArrivalTransfer,
		Status: domain.SegmentPlanned, StartsAt: now.Add(48 * time.Hour), EndsAt: now.Add(49 * time.Hour),
		Capacity: 2, Version: 1, CreatedAt: now, UpdatedAt: now}
}
