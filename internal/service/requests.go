package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/audit"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/timeutil"
)

type RequestService struct {
	store  repository.Store
	clock  timeutil.Clock
	access *AccessPolicy
}

type CreateRequestInput struct {
	CaseID            string
	Kind              domain.RequestKind
	Channel           string
	ExternalReference string
	DueAt             time.Time
}

func NewRequestService(store repository.Store, clock timeutil.Clock, access *AccessPolicy) *RequestService {
	return &RequestService{store: store, clock: clock, access: access}
}

func (s *RequestService) Create(ctx context.Context, actor domain.User, input CreateRequestInput) (domain.ServiceRequest, bool, error) {
	caseValue, err := s.store.GetCase(ctx, input.CaseID)
	if err != nil {
		return domain.ServiceRequest{}, false, err
	}
	if err = s.access.RequireCaseWrite(actor, caseValue); err != nil {
		return domain.ServiceRequest{}, false, err
	}
	existing, err := s.store.FindRequestByExternalRef(ctx, input.CaseID, strings.TrimSpace(input.Channel), strings.TrimSpace(input.ExternalReference))
	if err == nil {
		if existing.Kind != input.Kind {
			return domain.ServiceRequest{}, false, domain.ErrIdempotencyReuse
		}
		return existing, true, nil
	}
	if !errors.Is(err, domain.ErrNotFound) {
		return domain.ServiceRequest{}, false, err
	}
	now := s.clock.Now()
	id, err := domain.NewID("request")
	if err != nil {
		return domain.ServiceRequest{}, false, err
	}
	value := domain.ServiceRequest{
		ID: id, CaseID: input.CaseID, Kind: input.Kind, Status: domain.RequestOpen,
		Channel: strings.TrimSpace(input.Channel), ExternalReference: strings.TrimSpace(input.ExternalReference),
		DueAt: input.DueAt.UTC(), Version: 1, CreatedAt: now, UpdatedAt: now,
	}
	if !now.Before(value.DueAt) {
		return domain.ServiceRequest{}, false, &domain.FieldError{Field: "due_at", Message: "must be in the future"}
	}
	if err = value.ValidateNew(); err != nil {
		return domain.ServiceRequest{}, false, err
	}
	err = s.store.RunInTransaction(ctx, func(tx repository.Tx) error {
		if err := tx.CreateRequest(ctx, value); err != nil {
			return err
		}
		if value.Kind == domain.RequestLostContact {
			jobID, idErr := domain.NewID("job")
			if idErr != nil {
				return idErr
			}
			job := domain.WorkerJob{ID: jobID, Kind: "lost_contact_escalation", ObjectID: value.ID,
				Payload: `{"request_id":"` + value.ID + `"}`, Status: domain.JobPending,
				MaxAttempts: 4, AvailableAt: value.DueAt, CreatedAt: now, UpdatedAt: now}
			if err := tx.CreateJob(ctx, job); err != nil {
				return err
			}
		}
		return tx.CreateAudit(ctx, audit.Event(ctx, actor, "service_request", value.ID, "request.created", "success", now,
			map[string]string{"case_id": value.CaseID, "kind": string(value.Kind)}))
	})
	if err != nil {
		if errors.Is(err, domain.ErrConflict) {
			existing, lookupErr := s.store.FindRequestByExternalRef(ctx, input.CaseID, value.Channel, value.ExternalReference)
			if lookupErr == nil && existing.Kind == value.Kind {
				return existing, true, nil
			}
		}
		return domain.ServiceRequest{}, false, fmt.Errorf("create service request: %w", err)
	}
	return value, false, nil
}

func (s *RequestService) Transition(ctx context.Context, actor domain.User, id string, expectedVersion int64, target domain.RequestStatus) (domain.ServiceRequest, error) {
	current, err := s.store.GetRequest(ctx, id)
	if err != nil {
		return domain.ServiceRequest{}, err
	}
	caseValue, err := s.store.GetCase(ctx, current.CaseID)
	if err != nil {
		return domain.ServiceRequest{}, err
	}
	if err = s.access.RequireCaseRead(ctx, actor, caseValue); err != nil {
		return domain.ServiceRequest{}, err
	}
	if current.Version != expectedVersion {
		return domain.ServiceRequest{}, domain.ErrVersionConflict
	}
	if target == domain.RequestAssigned || target == domain.RequestInProgress {
		if current.AssignedOrganization == nil || *current.AssignedOrganization != actor.Organization.ID {
			organizationID := actor.Organization.ID
			current.AssignedOrganization = &organizationID
		}
	}
	updated, err := current.Transition(target, s.clock.Now())
	if err != nil {
		return domain.ServiceRequest{}, err
	}
	err = s.store.RunInTransaction(ctx, func(tx repository.Tx) error {
		if err := tx.UpdateRequest(ctx, updated, expectedVersion); err != nil {
			return err
		}
		return tx.CreateAudit(ctx, audit.Event(ctx, actor, "service_request", updated.ID, "request.transitioned", "success", s.clock.Now(),
			map[string]string{"from": string(current.Status), "to": string(updated.Status), "case_id": updated.CaseID}))
	})
	if err != nil {
		return domain.ServiceRequest{}, fmt.Errorf("transition service request: %w", err)
	}
	return updated, nil
}

func (s *RequestService) EscalateOverdue(ctx context.Context, id string) error {
	current, err := s.store.GetRequest(ctx, id)
	if err != nil {
		return err
	}
	if current.Status == domain.RequestResolved || current.Status == domain.RequestFailed {
		return nil
	}
	now := s.clock.Now()
	if now.Before(current.DueAt) {
		return &domain.RetryableError{Operation: "wait for escalation deadline", Cause: domain.ErrConflict}
	}
	updated, err := current.Transition(domain.RequestEscalated, now)
	if err != nil {
		return err
	}
	caseValue, err := s.store.GetCase(ctx, current.CaseID)
	if err != nil {
		return err
	}
	updatedCase := caseValue
	if caseValue.Status != domain.CaseEscalated && caseValue.Status != domain.CaseClosed {
		if current.EscalatesTravelerCase() && current.Kind == domain.RequestLostContact {
			updatedCase, err = caseValue.Transition(domain.CaseEscalated, now)
			if err != nil {
				return err
			}
		} else {
			updatedCase = caseValue
			updatedCase.Status = caseValue.Status
			updatedCase.Version = caseValue.Version
			updatedCase.UpdatedAt = caseValue.UpdatedAt
		}
	}
	return s.store.RunInTransaction(ctx, func(tx repository.Tx) error {
		if err := tx.UpdateRequest(ctx, updated, current.Version); err != nil {
			return err
		}
		if updatedCase.Version != caseValue.Version {
			if err := tx.UpdateCase(ctx, updatedCase, caseValue.Version); err != nil {
				return err
			}
		}
		return tx.CreateAudit(ctx, audit.SystemEvent(ctx, caseValue.OwnerOrganization, "service_request", updated.ID,
			"request.escalated", "success", now, map[string]string{"case_id": current.CaseID, "reason": "deadline_elapsed"}))
	})
}
