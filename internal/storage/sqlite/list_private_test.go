package sqlite

import (
	"context"
	"testing"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
)

func TestListCasesIncludesItineraryConsentForReceivingOperator(t *testing.T) {
	store, clock := newTestStore(t)
	org := domain.Organization{ID: "org_list_private", Name: "Operator", Kind: domain.OrganizationOperator, TimeZone: "Asia/Shanghai", Enabled: true, CreatedAt: clock.Now(), UpdatedAt: clock.Now()}
	if err := store.CreateOrganization(context.Background(), org); err != nil { t.Fatal(err) }
	origin := domain.Organization{ID: "org_origin_private", Name: "Origin", Kind: domain.OrganizationPromotion, TimeZone: "Asia/Shanghai", Enabled: true, CreatedAt: clock.Now(), UpdatedAt: clock.Now()}
	if err := store.CreateOrganization(context.Background(), origin); err != nil { t.Fatal(err) }
	grantor := domain.User{ID: "user_grantor_private", Organization: origin, Email: "grantor-private@example.test", DisplayName: "Grantor", Role: domain.RolePromoter, Active: true, CreatedAt: clock.Now(), UpdatedAt: clock.Now()}
	if err := store.CreateUser(context.Background(), grantor); err != nil { t.Fatal(err) }
	now := clock.Now()
	caseValue := domain.TravelerCase{ID: "case_list_private", Reference: "private", OriginOrganization: origin.ID, OwnerOrganization: origin.ID, TravelerName: "Visitor", PassportFingerprint: "0123456789abcdef0123456789abcdef", PreferredLanguage: "en", PartySize: 1, Status: domain.CaseConsentPending, ArrivalAt: now.Add(time.Hour), DepartureAt: now.Add(2*time.Hour), ContactDeadline: now, Version: 1, CreatedAt: now, UpdatedAt: now}
	consent := domain.ConsentGrant{ID: "consent_list_private", CaseID: caseValue.ID, OrganizationID: org.ID, Scope: domain.ConsentItineraryService, GrantedBy: grantor.ID, GrantedAt: now, ExpiresAt: now.Add(time.Hour), Version: 1}
	if err := store.RunInTransaction(context.Background(), func(tx repository.Tx) error { if err := tx.CreateCase(context.Background(), caseValue); err != nil { return err }; return tx.CreateConsent(context.Background(), consent) }); err != nil { t.Fatal(err) }
	if _, total, err := store.ListCases(context.Background(), repository.CaseFilter{OrganizationID: org.ID, Limit: 10}); err != nil { t.Fatal(err) } else if total != 1 { t.Fatalf("expected one readable case, total=%d", total) }
}
