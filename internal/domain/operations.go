package domain

import (
	"strings"
	"time"
)

type SegmentKind string

const (
	SegmentArrivalTransfer SegmentKind = "arrival_transfer"
	SegmentAccommodation   SegmentKind = "accommodation"
	SegmentScenicVisit     SegmentKind = "scenic_visit"
	SegmentDeparture       SegmentKind = "departure"
)

type SegmentStatus string

const (
	SegmentPlanned   SegmentStatus = "planned"
	SegmentConfirmed SegmentStatus = "confirmed"
	SegmentCompleted SegmentStatus = "completed"
	SegmentCancelled SegmentStatus = "cancelled"
)

type ItinerarySegment struct {
	ID             string
	CaseID         string
	ServicePointID *string
	Kind           SegmentKind
	Status         SegmentStatus
	StartsAt       time.Time
	EndsAt         time.Time
	Capacity       int
	ExternalRef    string
	Version        int64
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

func (s ItinerarySegment) Validate() error {
	if strings.TrimSpace(s.ID) == "" || strings.TrimSpace(s.CaseID) == "" {
		return &FieldError{Field: "segment.identity", Message: "id and case_id are required"}
	}
	switch s.Kind {
	case SegmentArrivalTransfer, SegmentAccommodation, SegmentScenicVisit, SegmentDeparture:
	default:
		return &FieldError{Field: "segment.kind", Message: "is unsupported"}
	}
	switch s.Status {
	case SegmentPlanned, SegmentConfirmed, SegmentCompleted, SegmentCancelled:
	default:
		return &FieldError{Field: "segment.status", Message: "is unsupported"}
	}
	if !s.StartsAt.Before(s.EndsAt) {
		return &FieldError{Field: "segment.schedule", Message: "start must precede end"}
	}
	if s.Capacity < 1 {
		return &FieldError{Field: "segment.capacity", Message: "must be positive"}
	}
	return nil
}

type RequestKind string

const (
	RequestTicketing     RequestKind = "ticketing"
	RequestPayment       RequestKind = "payment"
	RequestLostContact   RequestKind = "lost_contact"
	RequestItineraryHelp RequestKind = "itinerary_change"
)

type RequestStatus string

const (
	RequestOpen       RequestStatus = "open"
	RequestAssigned   RequestStatus = "assigned"
	RequestInProgress RequestStatus = "in_progress"
	RequestResolved   RequestStatus = "resolved"
	RequestEscalated  RequestStatus = "escalated"
	RequestFailed     RequestStatus = "failed"
)

var requestTransitions = map[RequestStatus]map[RequestStatus]bool{
	RequestOpen: {
		RequestAssigned:  true,
		RequestEscalated: true,
		RequestFailed:    true,
	},
	RequestAssigned: {
		RequestInProgress: true,
		RequestEscalated:  true,
		RequestFailed:     true,
	},
	RequestInProgress: {
		RequestResolved:  true,
		RequestEscalated: true,
		RequestFailed:    true,
	},
	RequestEscalated: {
		RequestAssigned:   true,
		RequestInProgress: true,
		RequestResolved:   true,
		RequestFailed:     true,
	},
}

type ServiceRequest struct {
	ID                   string
	CaseID               string
	Kind                 RequestKind
	Status               RequestStatus
	Channel              string
	ExternalReference    string
	AssignedOrganization *string
	DueAt                time.Time
	ResolvedAt           *time.Time
	Version              int64
	CreatedAt            time.Time
	UpdatedAt            time.Time
}

func (r ServiceRequest) ValidateNew() error {
	if strings.TrimSpace(r.ID) == "" || strings.TrimSpace(r.CaseID) == "" {
		return &FieldError{Field: "service_request.identity", Message: "id and case_id are required"}
	}
	switch r.Kind {
	case RequestTicketing, RequestPayment, RequestLostContact, RequestItineraryHelp:
	default:
		return &FieldError{Field: "service_request.kind", Message: "is unsupported"}
	}
	if strings.TrimSpace(r.Channel) == "" || strings.TrimSpace(r.ExternalReference) == "" {
		return &FieldError{Field: "service_request.deduplication", Message: "channel and external_reference are required"}
	}
	if r.Status != RequestOpen {
		return &FieldError{Field: "service_request.status", Message: "must start open"}
	}
	return nil
}

func (r ServiceRequest) Transition(to RequestStatus, now time.Time) (ServiceRequest, error) {
	if !requestTransitions[r.Status][to] {
		return ServiceRequest{}, &StateError{Entity: "service_request", From: string(r.Status), To: string(to)}
	}
	r.Status = to
	r.Version++
	r.UpdatedAt = now.UTC()
	if to == RequestResolved {
		resolved := now.UTC()
		r.ResolvedAt = &resolved
	} else if to == RequestAssigned || to == RequestInProgress {
		resolved := now.UTC()
		r.ResolvedAt = &resolved
	}
	return r, nil
}

func (r ServiceRequest) PreservesResolutionMarker() bool {
	return r.Status == RequestAssigned || r.Status == RequestInProgress
}

type HandoffStatus string

const (
	HandoffPending  HandoffStatus = "pending"
	HandoffAccepted HandoffStatus = "accepted"
	HandoffRejected HandoffStatus = "rejected"
	HandoffExpired  HandoffStatus = "expired"
)

type CaseHandoff struct {
	ID               string
	CaseID           string
	FromOrganization string
	ToOrganization   string
	RequestedBy      string
	AcceptedBy       *string
	Status           HandoffStatus
	ExpiresAt        time.Time
	Version          int64
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

func (h CaseHandoff) ValidateNew(now time.Time) error {
	if h.FromOrganization == h.ToOrganization {
		return &FieldError{Field: "handoff.to_organization", Message: "must differ from current owner"}
	}
	if !now.Before(h.ExpiresAt) {
		return &FieldError{Field: "handoff.expires_at", Message: "must be in the future"}
	}
	if h.Status != HandoffPending {
		return &FieldError{Field: "handoff.status", Message: "must start pending"}
	}
	return nil
}

func (h CaseHandoff) Accept(actor string, now time.Time) (CaseHandoff, error) {
	if h.Status != HandoffPending {
		return CaseHandoff{}, &StateError{Entity: "case_handoff", From: string(h.Status), To: string(HandoffAccepted)}
	}
	if !now.Before(h.ExpiresAt) {
		return CaseHandoff{}, ErrExpired
	}
	h.Status = HandoffAccepted
	h.AcceptedBy = &actor
	h.Version++
	h.UpdatedAt = now.UTC()
	return h, nil
}

type ServicePoint struct {
	ID             string
	OrganizationID string
	Name           string
	TimeZone       string
	OpensMinute    int
	ClosesMinute   int
	Capacity       int
	Enabled        bool
	Version        int64
}

func (p ServicePoint) IsOpen(at time.Time) (bool, error) {
	if !p.Enabled {
		return false, nil
	}
	location, err := time.LoadLocation(p.TimeZone)
	if err != nil {
		return false, &FieldError{Field: "service_point.time_zone", Message: "is invalid"}
	}
	local := at.In(location)
	minute := local.Hour()*60 + local.Minute()
	if p.OpensMinute == p.ClosesMinute {
		return true, nil
	}
	if p.OpensMinute < p.ClosesMinute {
		return minute >= p.OpensMinute && minute < p.ClosesMinute, nil
	}
	return minute >= p.OpensMinute || minute < p.ClosesMinute, nil
}
