package httpapi

import (
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/service"
)

type userView struct {
	ID             string      `json:"id"`
	OrganizationID string      `json:"organization_id"`
	Email          string      `json:"email"`
	DisplayName    string      `json:"display_name"`
	Role           domain.Role `json:"role"`
}

func makeUserView(value domain.User) userView {
	return userView{ID: value.ID, OrganizationID: value.Organization.ID, Email: value.Email, DisplayName: value.DisplayName, Role: value.Role}
}

type caseView struct {
	ID                 string            `json:"id"`
	Reference          string            `json:"reference"`
	OriginOrganization string            `json:"origin_organization_id"`
	OwnerOrganization  string            `json:"owner_organization_id"`
	TravelerName       string            `json:"traveler_name"`
	PreferredLanguage  string            `json:"preferred_language"`
	PartySize          int               `json:"party_size"`
	Status             domain.CaseStatus `json:"status"`
	ArrivalAt          time.Time         `json:"arrival_at"`
	DepartureAt        time.Time         `json:"departure_at"`
	ContactDeadline    time.Time         `json:"contact_deadline"`
	Version            int64             `json:"version"`
	CreatedAt          time.Time         `json:"created_at"`
	UpdatedAt          time.Time         `json:"updated_at"`
}

func makeCaseView(value domain.TravelerCase) caseView {
	return caseView{
		ID: value.ID, Reference: value.Reference, OriginOrganization: value.OriginOrganization,
		OwnerOrganization: value.OwnerOrganization, TravelerName: value.TravelerName,
		PreferredLanguage: value.PreferredLanguage, PartySize: value.PartySize, Status: value.Status,
		ArrivalAt: value.ArrivalAt, DepartureAt: value.DepartureAt, ContactDeadline: value.ContactDeadline,
		Version: value.Version, CreatedAt: value.CreatedAt, UpdatedAt: value.UpdatedAt,
	}
}

type caseDetailsView struct {
	Case     caseView                  `json:"case"`
	Segments []domain.ItinerarySegment `json:"segments"`
	Requests []domain.ServiceRequest   `json:"requests"`
}

func makeCaseDetailsView(value service.CaseDetails) caseDetailsView {
	return caseDetailsView{Case: makeCaseView(value.Case), Segments: value.Segments, Requests: value.Requests}
}
