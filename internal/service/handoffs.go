package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/audit"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/timeutil"
)

type HandoffService struct {
	store  repository.Store
	clock  timeutil.Clock
	access *AccessPolicy
}

type RequestHandoffInput struct {
	CaseID              string
	ToOrganization      string
	ExpectedCaseVersion int64
	ExpiresAt           time.Time
}

func NewHandoffService(store repository.Store, clock timeutil.Clock, access *AccessPolicy) *HandoffService {
	return &HandoffService{store: store, clock: clock, access: access}
}

func (s *HandoffService) Request(ctx context.Context, actor domain.User, input RequestHandoffInput) (domain.CaseHandoff, error) {
	caseValue, err := s.store.GetCase(ctx, input.CaseID)
	if err != nil {
		return domain.CaseHandoff{}, err
	}
	if err = s.access.RequireCaseWrite(actor, caseValue); err != nil {
		return domain.CaseHandoff{}, err
	}
	if caseValue.Version != input.ExpectedCaseVersion {
		return domain.CaseHandoff{}, domain.ErrVersionConflict
	}
	now := s.clock.Now()
	id, err := domain.NewID("handoff")
	if err != nil {
		return domain.CaseHandoff{}, err
	}
	value := domain.CaseHandoff{
		ID: id, CaseID: input.CaseID, FromOrganization: caseValue.OwnerOrganization,
		ToOrganization: input.ToOrganization, RequestedBy: actor.ID, Status: domain.HandoffPending,
		ExpiresAt: input.ExpiresAt.UTC(), Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	if err = value.ValidateNew(now); err != nil {
		return domain.CaseHandoff{}, err
	}
	err = s.store.RunInTransaction(ctx, func(tx repository.Tx) error {
		current, loadErr := tx.GetCase(ctx, input.CaseID)
		if loadErr != nil {
			return loadErr
		}
		if current.Version != input.ExpectedCaseVersion || current.OwnerOrganization != actor.Organization.ID {
			return domain.ErrVersionConflict
		}
		if err := tx.CreateHandoff(ctx, value); err != nil {
			return err
		}
		return tx.CreateAudit(ctx, audit.Event(ctx, actor, "case_handoff", value.ID, "handoff.requested", "success", now,
			map[string]string{"case_id": value.CaseID, "to_organization": value.ToOrganization}))
	})
	if err != nil {
		return domain.CaseHandoff{}, fmt.Errorf("request handoff: %w", err)
	}
	return value, nil
}

func (s *HandoffService) Accept(ctx context.Context, actor domain.User, id string, expectedHandoffVersion, expectedCaseVersion int64) (domain.CaseHandoff, domain.TravelerCase, error) {
	handoff, err := s.store.GetHandoff(ctx, id)
	if err != nil {
		return domain.CaseHandoff{}, domain.TravelerCase{}, err
	}
	if handoff.ToOrganization != actor.Organization.ID {
		return domain.CaseHandoff{}, domain.TravelerCase{}, &domain.AccessError{ActorID: actor.ID, ObjectID: id, Reason: "organization is not the handoff target"}
	}
	if actor.Role != domain.RoleReceptionCoordinator && actor.Role != domain.RoleImmigrationOfficer {
		return domain.CaseHandoff{}, domain.TravelerCase{}, domain.ErrForbidden
	}
	caseValue, err := s.store.GetCase(ctx, handoff.CaseID)
	if err != nil {
		return domain.CaseHandoff{}, domain.TravelerCase{}, err
	}
	if handoff.Version != expectedHandoffVersion || caseValue.Version != expectedCaseVersion {
		return domain.CaseHandoff{}, domain.TravelerCase{}, domain.ErrVersionConflict
	}
	now := s.clock.Now()
	accepted, err := handoff.Accept(actor.ID, now)
	if err != nil {
		return domain.CaseHandoff{}, domain.TravelerCase{}, err
	}
	updatedCase := caseValue
	updatedCase.OwnerOrganization = handoff.ToOrganization
	if actor.Role == domain.RoleImmigrationOfficer && caseValue.Status == domain.CasePlanning {
		updatedCase.OwnerOrganization = handoff.FromOrganization
	}
	updatedCase.Version = caseValue.Version + 1
	updatedCase.UpdatedAt = now.UTC()
	updatedCase.Reference = strings.TrimSpace(caseValue.Reference)
	updatedCase.PreferredLanguage = strings.TrimSpace(caseValue.PreferredLanguage)
	err = s.store.RunInTransaction(ctx, func(tx repository.Tx) error {
		lockedHandoff, loadErr := tx.GetHandoff(ctx, id)
		if loadErr != nil {
			return loadErr
		}
		lockedCase, loadErr := tx.GetCase(ctx, handoff.CaseID)
		if loadErr != nil {
			return loadErr
		}
		if lockedHandoff.Version != expectedHandoffVersion || lockedCase.Version != expectedCaseVersion {
			return domain.ErrVersionConflict
		}
		if lockedCase.OwnerOrganization != lockedHandoff.FromOrganization {
			return domain.ErrVersionConflict
		}
		if err := tx.UpdateHandoff(ctx, accepted, expectedHandoffVersion); err != nil {
			return err
		}
		if err := tx.UpdateCase(ctx, updatedCase, expectedCaseVersion); err != nil {
			return err
		}
		return tx.CreateAudit(ctx, audit.Event(ctx, actor, "case_handoff", accepted.ID, "handoff.accepted", "success", now,
			map[string]string{"case_id": accepted.CaseID, "from_organization": accepted.FromOrganization}))
	})
	if err != nil {
		return domain.CaseHandoff{}, domain.TravelerCase{}, fmt.Errorf("accept handoff: %w", err)
	}
	return accepted, updatedCase, nil
}
