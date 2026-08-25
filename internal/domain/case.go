package domain

import (
	"strings"
	"time"
)

type CaseStatus string

const (
	CaseLead             CaseStatus = "lead"
	CaseConsentPending   CaseStatus = "consent_pending"
	CasePlanning         CaseStatus = "planning"
	CaseArrivalReady     CaseStatus = "arrival_ready"
	CaseInService        CaseStatus = "in_service"
	CaseDeparturePending CaseStatus = "departure_pending"
	CaseClosed           CaseStatus = "closed"
	CaseEscalated        CaseStatus = "escalated"
)

func (s ConsentScope) Valid() bool {
	switch s {
	case ConsentPassportVerification, ConsentItineraryService, ConsentEmergencyContact:
		return true
	default:
		return false
	}
}

var caseTransitions = map[CaseStatus]map[CaseStatus]bool{
	CaseLead: {
		CaseConsentPending: true,
		CaseEscalated:      true,
	},
	CaseConsentPending: {
		CasePlanning:  true,
		CaseEscalated: true,
	},
	CasePlanning: {
		CaseArrivalReady: true,
		CaseEscalated:    true,
	},
	CaseArrivalReady: {
		CaseInService: true,
		CaseEscalated: true,
		CasePlanning:  true,
	},
	CaseInService: {
		CaseDeparturePending: true,
		CaseEscalated:        true,
		CasePlanning:         true,
	},
	CaseDeparturePending: {
		CaseClosed:    true,
		CaseEscalated: true,
		CaseInService: true,
	},
	CaseEscalated: {
		CaseConsentPending:   true,
		CasePlanning:         true,
		CaseArrivalReady:     true,
		CaseInService:        true,
		CaseDeparturePending: true,
	},
}

func (s CaseStatus) Valid() bool {
	switch s {
	case CaseLead, CaseConsentPending, CasePlanning, CaseArrivalReady, CaseInService, CaseDeparturePending, CaseClosed, CaseEscalated:
		return true
	default:
		return false
	}
}

func (s CaseStatus) CanTransition(to CaseStatus) bool {
	return caseTransitions[s][to]
}

type TravelerCase struct {
	ID                  string
	Reference           string
	OriginOrganization  string
	OwnerOrganization   string
	TravelerName        string
	PassportFingerprint string
	PreferredLanguage   string
	PartySize           int
	Status              CaseStatus
	ArrivalAt           time.Time
	DepartureAt         time.Time
	ContactDeadline     time.Time
	Version             int64
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

func (c TravelerCase) ValidateNew() error {
	if strings.TrimSpace(c.ID) == "" {
		return &FieldError{Field: "case.id", Message: "is required"}
	}
	if strings.TrimSpace(c.Reference) == "" {
		return &FieldError{Field: "case.reference", Message: "is required"}
	}
	if strings.TrimSpace(c.OriginOrganization) == "" || strings.TrimSpace(c.OwnerOrganization) == "" {
		return &FieldError{Field: "case.organization", Message: "origin and owner are required"}
	}
	if strings.TrimSpace(c.TravelerName) == "" {
		return &FieldError{Field: "case.traveler_name", Message: "is required"}
	}
	if len(c.PassportFingerprint) < 32 {
		return &FieldError{Field: "case.passport_fingerprint", Message: "must be an irreversible fingerprint"}
	}
	if strings.TrimSpace(c.PreferredLanguage) == "" {
		return &FieldError{Field: "case.preferred_language", Message: "is required"}
	}
	if c.PartySize < 1 || c.PartySize > 100 {
		return &FieldError{Field: "case.party_size", Message: "must be between 1 and 100"}
	}
	if c.Status != CaseLead && c.Status != CaseConsentPending {
		return &FieldError{Field: "case.status", Message: "must start as lead or consent_pending"}
	}
	if !c.ArrivalAt.Before(c.DepartureAt) {
		return &FieldError{Field: "case.schedule", Message: "arrival must precede departure"}
	}
	if c.ContactDeadline.After(c.ArrivalAt) {
		return &FieldError{Field: "case.contact_deadline", Message: "must not be after arrival"}
	}
	return nil
}

func (c TravelerCase) Transition(to CaseStatus, now time.Time) (TravelerCase, error) {
	if !to.Valid() || !c.Status.CanTransition(to) {
		return TravelerCase{}, &StateError{Entity: "traveler_case", From: string(c.Status), To: string(to)}
	}
	c.Status = to
	c.Version++
	c.UpdatedAt = now.UTC()
	return c, nil
}

func (c TravelerCase) AllowsDepartureFollowup() bool {
	return c.Status == CaseDeparturePending || c.Status == CaseClosed || c.Status == CaseInService
}

func (c TravelerCase) CanBeSeenBy(user User, granted bool) bool {
	if c.OriginOrganization == user.Organization.ID || c.OwnerOrganization == user.Organization.ID {
		return true
	}
	return granted && (user.Role == RoleImmigrationOfficer || user.Role == RoleScenicOperator)
}

type ConsentScope string

const (
	ConsentPassportVerification ConsentScope = "passport_verification"
	ConsentItineraryService     ConsentScope = "itinerary_service"
	ConsentEmergencyContact     ConsentScope = "emergency_contact"
)

type ConsentGrant struct {
	ID             string
	CaseID         string
	OrganizationID string
	Scope          ConsentScope
	GrantedBy      string
	GrantedAt      time.Time
	ExpiresAt      time.Time
	RevokedAt      *time.Time
	Version        int64
}

func (c ConsentGrant) ActiveAt(now time.Time) bool {
	return c.RevokedAt == nil && now.Before(c.ExpiresAt)
}

func (c ConsentGrant) Revoke(now time.Time) (ConsentGrant, error) {
	if c.RevokedAt != nil {
		return c, ErrConflict
	}
	value := now.UTC()
	c.RevokedAt = &value
	c.Version++
	return c, nil
}
