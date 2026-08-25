package service

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/audit"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/timeutil"
)

type ItineraryService struct {
	store  repository.Store
	clock  timeutil.Clock
	access *AccessPolicy
}

type AddSegmentInput struct {
	CaseID         string
	ServicePointID *string
	Kind           domain.SegmentKind
	StartsAt       time.Time
	EndsAt         time.Time
	Capacity       int
	ExternalRef    string
}

func NewItineraryService(store repository.Store, clock timeutil.Clock, access *AccessPolicy) *ItineraryService {
	return &ItineraryService{store: store, clock: clock, access: access}
}

func (s *ItineraryService) AddBatch(ctx context.Context, actor domain.User, caseID string, expectedCaseVersion int64, inputs []AddSegmentInput) ([]domain.ItinerarySegment, domain.TravelerCase, error) {
	caseValue, err := s.store.GetCase(ctx, caseID)
	if err != nil {
		return nil, domain.TravelerCase{}, err
	}
	if err = s.access.RequireCaseWrite(actor, caseValue); err != nil {
		return nil, domain.TravelerCase{}, err
	}
	if caseValue.Version != expectedCaseVersion {
		return nil, domain.TravelerCase{}, domain.ErrVersionConflict
	}
	if caseValue.Status != domain.CasePlanning && caseValue.Status != domain.CaseArrivalReady && caseValue.Status != domain.CaseInService {
		return nil, domain.TravelerCase{}, &domain.StateError{Entity: "traveler_case", From: string(caseValue.Status), To: "itinerary_change"}
	}
	if len(inputs) < 1 || len(inputs) > 20 {
		return nil, domain.TravelerCase{}, &domain.FieldError{Field: "segments", Message: "must contain between 1 and 20 items"}
	}
	existing, err := s.store.ListSegments(ctx, caseID)
	if err != nil {
		return nil, domain.TravelerCase{}, err
	}
	now := s.clock.Now()
	created := make([]domain.ItinerarySegment, 0, len(inputs))
	for _, input := range inputs {
		id, idErr := domain.NewID("segment")
		if idErr != nil {
			return nil, domain.TravelerCase{}, idErr
		}
		segment := domain.ItinerarySegment{
			ID: id, CaseID: caseID, ServicePointID: input.ServicePointID, Kind: input.Kind,
			Status: domain.SegmentPlanned, StartsAt: input.StartsAt.UTC(), EndsAt: input.EndsAt.UTC(),
			Capacity: input.Capacity, ExternalRef: input.ExternalRef, Version: 1, CreatedAt: now, UpdatedAt: now,
		}
		if err = segment.Validate(); err != nil {
			return nil, domain.TravelerCase{}, err
		}
		if segment.StartsAt.Before(caseValue.ArrivalAt) || segment.EndsAt.After(caseValue.DepartureAt) {
			return nil, domain.TravelerCase{}, &domain.FieldError{Field: "segment.schedule", Message: "must stay within the traveler case window"}
		}
		created = append(created, segment)
	}
	combined := append(append([]domain.ItinerarySegment{}, existing...), created...)
	if err = validateNoOverlap(combined); err != nil {
		return nil, domain.TravelerCase{}, err
	}
	updatedCase := caseValue
	updatedCase.Version++
	updatedCase.UpdatedAt = now
	err = s.store.RunInTransaction(ctx, func(tx repository.Tx) error {
		locked, loadErr := tx.GetCase(ctx, caseID)
		if loadErr != nil {
			return loadErr
		}
		if locked.Version != expectedCaseVersion {
			return domain.ErrVersionConflict
		}
		for _, segment := range created {
			if err := tx.CreateSegment(ctx, segment); err != nil {
				return err
			}
		}
		if err := tx.UpdateCase(ctx, updatedCase, expectedCaseVersion); err != nil {
			return err
		}
		return tx.CreateAudit(ctx, audit.Event(ctx, actor, "traveler_case", caseID, "itinerary.batch_added", "success", now,
			map[string]string{"segment_count": fmt.Sprintf("%d", len(created))}))
	})
	if err != nil {
		return nil, domain.TravelerCase{}, fmt.Errorf("add itinerary batch: %w", err)
	}
	return created, updatedCase, nil
}

func validateNoOverlap(values []domain.ItinerarySegment) error {
	active := make([]domain.ItinerarySegment, 0, len(values))
	for _, value := range values {
		if value.Status != domain.SegmentCancelled {
			active = append(active, value)
		}
	}
	sort.Slice(active, func(i, j int) bool {
		if active[i].StartsAt.Equal(active[j].StartsAt) {
			return active[i].ID < active[j].ID
		}
		return active[i].StartsAt.Before(active[j].StartsAt)
	})
	for index := 1; index < len(active); index++ {
		previous := active[index-1]
		current := active[index]
		if current.StartsAt.Before(previous.EndsAt) {
			return fmt.Errorf("segments %s and %s overlap: %w", previous.ID, current.ID, domain.ErrConflict)
		}
	}
	return nil
}
