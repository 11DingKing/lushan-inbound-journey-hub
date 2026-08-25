package service

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/audit"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/idempotency"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/timeutil"
)

type CaseService struct {
	store  repository.Store
	clock  timeutil.Clock
	access *AccessPolicy
	idem   *idempotency.Service
}

type CreateCaseInput struct {
	Reference                  string
	TravelerName               string
	PassportNumber             string
	PreferredLanguage          string
	PartySize                  int
	ArrivalAt                  time.Time
	DepartureAt                time.Time
	ContactDeadline            time.Time
	InitialConsentOrganization string
	InitialConsentScope        domain.ConsentScope
	InitialConsentExpiresAt    time.Time
	ArrivalWindowEndsAt        time.Time
}

type CaseDetails struct {
	Case     domain.TravelerCase       `json:"case"`
	Segments []domain.ItinerarySegment `json:"segments"`
	Requests []domain.ServiceRequest   `json:"requests"`
}

func NewCaseService(store repository.Store, clock timeutil.Clock, idem *idempotency.Service, access *AccessPolicy) *CaseService {
	return &CaseService{store: store, clock: clock, idem: idem, access: access}
}

func (s *CaseService) Create(ctx context.Context, actor domain.User, key string, input CreateCaseInput) (domain.TravelerCase, bool, error) {
	if actor.Role != domain.RolePromoter && actor.Role != domain.RoleReceptionCoordinator {
		return domain.TravelerCase{}, false, domain.ErrForbidden
	}
	if strings.TrimSpace(key) == "" {
		return domain.TravelerCase{}, false, &domain.FieldError{Field: "Idempotency-Key", Message: "is required"}
	}
	requestHash, err := idempotency.HashRequest(input)
	if err != nil {
		return domain.TravelerCase{}, false, err
	}
	existing, err := s.idem.Lookup(ctx, actor.ID, "POST", "/v1/cases", key, requestHash)
	if err != nil {
		return domain.TravelerCase{}, false, err
	}
	if existing != nil {
		var value domain.TravelerCase
		if err = json.Unmarshal(existing.ResponseBody, &value); err != nil {
			return domain.TravelerCase{}, false, fmt.Errorf("decode idempotent case response: %w", err)
		}
		return value, true, nil
	}
	now := s.clock.Now()
	caseID, err := domain.NewID("case")
	if err != nil {
		return domain.TravelerCase{}, false, fmt.Errorf("allocate case id: %w", err)
	}
	passport := sha256.Sum256([]byte(strings.TrimSpace(input.PassportNumber)))
	value := domain.TravelerCase{
		ID:                  caseID,
		Reference:           strings.TrimSpace(input.Reference),
		OriginOrganization:  actor.Organization.ID,
		OwnerOrganization:   actor.Organization.ID,
		TravelerName:        strings.TrimSpace(input.TravelerName),
		PassportFingerprint: hex.EncodeToString(passport[:]),
		PreferredLanguage:   strings.TrimSpace(input.PreferredLanguage),
		PartySize:           input.PartySize,
		Status:              domain.CaseConsentPending,
		ArrivalAt:           input.ArrivalAt.UTC(),
		DepartureAt:         input.DepartureAt.UTC(),
		ContactDeadline:     input.ContactDeadline.UTC(),
		Version:             1,
		CreatedAt:           now,
		UpdatedAt:           now,
	}
	if strings.TrimSpace(input.PassportNumber) == "" {
		return domain.TravelerCase{}, false, &domain.FieldError{Field: "passport_number", Message: "is required for fingerprinting"}
	}
	if err = value.ValidateNew(); err != nil {
		return domain.TravelerCase{}, false, err
	}
	consentID, err := domain.NewID("consent")
	if err != nil {
		return domain.TravelerCase{}, false, err
	}
	consent := domain.ConsentGrant{
		ID:             consentID,
		CaseID:         value.ID,
		OrganizationID: input.InitialConsentOrganization,
		Scope:          input.InitialConsentScope,
		GrantedBy:      actor.ID,
		GrantedAt:      now,
		ExpiresAt:      input.InitialConsentExpiresAt.UTC(),
		Version:        1,
	}
	if consent.OrganizationID == "" || !consent.Scope.Valid() || !now.Before(consent.ExpiresAt) {
		return domain.TravelerCase{}, false, &domain.FieldError{Field: "initial_consent", Message: "organization and future expiry are required"}
	}
	segmentID, err := domain.NewID("segment")
	if err != nil {
		return domain.TravelerCase{}, false, err
	}
	segment := domain.ItinerarySegment{
		ID:        segmentID,
		CaseID:    value.ID,
		Kind:      domain.SegmentArrivalTransfer,
		Status:    domain.SegmentPlanned,
		StartsAt:  value.ArrivalAt,
		EndsAt:    input.ArrivalWindowEndsAt.UTC(),
		Capacity:  value.PartySize,
		Version:   1,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err = segment.Validate(); err != nil {
		return domain.TravelerCase{}, false, err
	}
	responseBody, err := json.Marshal(value)
	if err != nil {
		return domain.TravelerCase{}, false, fmt.Errorf("encode idempotent case response: %w", err)
	}
	record := s.idem.NewRecord(actor.ID, "POST", "/v1/cases", key, requestHash, 201, responseBody)
	err = s.store.RunInTransaction(ctx, func(tx repository.Tx) error {
		if err := tx.CreateCase(ctx, value); err != nil {
			return err
		}
		if err := tx.CreateConsent(ctx, consent); err != nil {
			return err
		}
		if err := tx.CreateSegment(ctx, segment); err != nil {
			return err
		}
		if err := tx.CreateAudit(ctx, audit.Event(ctx, actor, "traveler_case", value.ID, "case.created", "success", now,
			map[string]string{"reference": value.Reference, "language": value.PreferredLanguage})); err != nil {
			return err
		}
		return tx.CreateIdempotency(ctx, record)
	})
	if err != nil {
		if errors.Is(err, domain.ErrConflict) {
			replayed, lookupErr := s.idem.Lookup(ctx, actor.ID, "POST", "/v1/cases", key, requestHash)
			if lookupErr == nil && replayed != nil {
				var prior domain.TravelerCase
				if decodeErr := json.Unmarshal(replayed.ResponseBody, &prior); decodeErr == nil {
					return prior, true, nil
				}
			}
		}
		return domain.TravelerCase{}, false, fmt.Errorf("create case transaction: %w", err)
	}
	return value, false, nil
}

func (s *CaseService) Get(ctx context.Context, actor domain.User, id string) (CaseDetails, error) {
	value, err := s.access.LoadReadableCase(ctx, actor, id)
	if err != nil {
		return CaseDetails{}, err
	}
	segments, err := s.store.ListSegments(ctx, id)
	if err != nil {
		return CaseDetails{}, fmt.Errorf("list case segments: %w", err)
	}
	requests, err := s.store.ListRequests(ctx, id)
	if err != nil {
		return CaseDetails{}, fmt.Errorf("list case requests: %w", err)
	}
	return CaseDetails{Case: value, Segments: segments, Requests: requests}, nil
}

func (s *CaseService) List(ctx context.Context, actor domain.User, filter repository.CaseFilter) ([]domain.TravelerCase, int, error) {
	filter.OrganizationID = actor.Organization.ID
	return s.store.ListCases(ctx, filter)
}

func (s *CaseService) Transition(ctx context.Context, actor domain.User, id string, expectedVersion int64, target domain.CaseStatus) (domain.TravelerCase, error) {
	current, err := s.store.GetCase(ctx, id)
	if err != nil {
		return domain.TravelerCase{}, err
	}
	if err = s.access.RequireCaseWrite(actor, current); err != nil {
		return domain.TravelerCase{}, err
	}
	if current.Version != expectedVersion {
		return domain.TravelerCase{}, domain.ErrVersionConflict
	}
	if target == domain.CaseClosed {
		if err = s.requireClosable(ctx, current); err != nil {
			return domain.TravelerCase{}, err
		}
	}
	now := s.clock.Now()
	updated, err := current.Transition(target, now)
	if err != nil {
		return domain.TravelerCase{}, err
	}
	err = s.store.RunInTransaction(ctx, func(tx repository.Tx) error {
		if err := tx.UpdateCase(ctx, updated, expectedVersion); err != nil {
			return err
		}
		if target == domain.CaseDeparturePending {
			jobID, idErr := domain.NewID("job")
			if idErr != nil {
				return idErr
			}
			job := domain.WorkerJob{
				ID: jobID, Kind: "departure_followup", ObjectID: updated.ID,
				Payload: `{"case_id":"` + updated.ID + `"}`, Status: domain.JobPending,
				MaxAttempts: 5, AvailableAt: now, CreatedAt: now, UpdatedAt: now,
			}
			if err := tx.CreateJob(ctx, job); err != nil {
				return err
			}
		}
		return tx.CreateAudit(ctx, audit.Event(ctx, actor, "traveler_case", updated.ID, "case.transitioned", "success", now,
			map[string]string{"from": string(current.Status), "to": string(updated.Status)}))
	})
	if err != nil {
		return domain.TravelerCase{}, fmt.Errorf("transition case: %w", err)
	}
	return updated, nil
}

func (s *CaseService) requireClosable(ctx context.Context, value domain.TravelerCase) error {
	if value.Status != domain.CaseDeparturePending {
		return &domain.StateError{Entity: "traveler_case", From: string(value.Status), To: string(domain.CaseClosed)}
	}
	segments, err := s.store.ListSegments(ctx, value.ID)
	if err != nil {
		return err
	}
	departureCompleted := false
	for _, segment := range segments {
		if segment.Kind == domain.SegmentDeparture && segment.Status == domain.SegmentCompleted {
			departureCompleted = true
		}
	}
	if !departureCompleted {
		return fmt.Errorf("departure segment incomplete: %w", domain.ErrConflict)
	}
	requests, err := s.store.ListRequests(ctx, value.ID)
	if err != nil {
		return err
	}
	for _, request := range requests {
		if request.Status != domain.RequestResolved && request.Status != domain.RequestFailed {
			return fmt.Errorf("service request %s remains active: %w", request.ID, domain.ErrConflict)
		}
	}
	return nil
}

func (s *CaseService) RecordDepartureFollowup(ctx context.Context, id string) error {
	value, err := s.store.GetCase(ctx, id)
	if err != nil {
		return err
	}
	if !value.AllowsDepartureFollowup() {
		return domain.ErrPermanent
	}
	if value.Status == domain.CaseInService {
		value.Status = domain.CaseDeparturePending
	}
	now := s.clock.Now()
	return s.store.RunInTransaction(ctx, func(tx repository.Tx) error {
		return tx.CreateAudit(ctx, audit.SystemEvent(ctx, value.OwnerOrganization, "traveler_case", value.ID,
			"departure.followup_due", "success", now, map[string]string{"status": string(value.Status)}))
	})
}
