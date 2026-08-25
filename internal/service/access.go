package service

import (
	"context"
	"errors"
	"fmt"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/timeutil"
)

type AccessPolicy struct {
	store repository.Store
	clock timeutil.Clock
}

func NewAccessPolicy(store repository.Store, clock timeutil.Clock) *AccessPolicy {
	return &AccessPolicy{store: store, clock: clock}
}

func (p *AccessPolicy) RequireCaseRead(ctx context.Context, actor domain.User, value domain.TravelerCase) error {
	if value.OriginOrganization == actor.Organization.ID || value.OwnerOrganization == actor.Organization.ID {
		return nil
	}
	scope := domain.ConsentItineraryService
	if actor.Role == domain.RoleImmigrationOfficer {
		scope = domain.ConsentPassportVerification
	}
	if actor.Role == domain.RoleScenicOperator {
		scope = domain.ConsentEmergencyContact
		if value.Status == domain.CaseClosed {
			return &domain.AccessError{ActorID: actor.ID, ObjectID: value.ID, Reason: "closed case is not visible to operator"}
		}
	}
	granted, err := p.store.HasActiveConsent(ctx, value.ID, actor.Organization.ID, scope, p.clock.Now())
	if err != nil {
		return fmt.Errorf("check case visibility: %w", err)
	}
	if !granted {
		return &domain.AccessError{ActorID: actor.ID, ObjectID: value.ID, Reason: "no active consent or ownership"}
	}
	return nil
}

func (p *AccessPolicy) RequireCaseWrite(actor domain.User, value domain.TravelerCase) error {
	if value.OwnerOrganization != actor.Organization.ID {
		return &domain.AccessError{ActorID: actor.ID, ObjectID: value.ID, Reason: "organization does not own the case"}
	}
	if actor.Role != domain.RolePromoter && actor.Role != domain.RoleReceptionCoordinator {
		return &domain.AccessError{ActorID: actor.ID, ObjectID: value.ID, Reason: "role cannot coordinate the case"}
	}
	return nil
}

func (p *AccessPolicy) LoadReadableCase(ctx context.Context, actor domain.User, id string) (domain.TravelerCase, error) {
	value, err := p.store.GetCase(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.TravelerCase{}, domain.ErrNotFound
		}
		return domain.TravelerCase{}, fmt.Errorf("load case: %w", err)
	}
	if err = p.RequireCaseRead(ctx, actor, value); err != nil {
		return domain.TravelerCase{}, err
	}
	return value, nil
}
