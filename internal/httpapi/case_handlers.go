package httpapi

import (
	"net/http"
	"strings"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/service"
)

type createCaseRequest struct {
	Reference                  string              `json:"reference"`
	TravelerName               string              `json:"traveler_name"`
	PassportNumber             string              `json:"passport_number"`
	PreferredLanguage          string              `json:"preferred_language"`
	PartySize                  int                 `json:"party_size"`
	ArrivalAt                  time.Time           `json:"arrival_at"`
	DepartureAt                time.Time           `json:"departure_at"`
	ContactDeadline            time.Time           `json:"contact_deadline"`
	InitialConsentOrganization string              `json:"initial_consent_organization_id"`
	InitialConsentScope        domain.ConsentScope `json:"initial_consent_scope"`
	InitialConsentExpiresAt    time.Time           `json:"initial_consent_expires_at"`
	ArrivalWindowEndsAt        time.Time           `json:"arrival_window_ends_at"`
}

func (s *Server) createCase(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFromContext(r.Context())
	var input createCaseRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, r, &domain.FieldError{Field: "body", Message: err.Error()})
		return
	}
	value, replayed, err := s.dependencies.Cases.Create(r.Context(), actor, r.Header.Get("Idempotency-Key"), service.CreateCaseInput{
		Reference: input.Reference, TravelerName: input.TravelerName, PassportNumber: input.PassportNumber,
		PreferredLanguage: input.PreferredLanguage, PartySize: input.PartySize,
		ArrivalAt: input.ArrivalAt, DepartureAt: input.DepartureAt, ContactDeadline: input.ContactDeadline,
		InitialConsentOrganization: input.InitialConsentOrganization, InitialConsentScope: input.InitialConsentScope,
		InitialConsentExpiresAt: input.InitialConsentExpiresAt, ArrivalWindowEndsAt: input.ArrivalWindowEndsAt,
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	status := http.StatusCreated
	if replayed {
		status = http.StatusOK
		w.Header().Set("Idempotency-Replayed", "true")
	}
	writeJSON(w, status, map[string]any{"case": makeCaseView(value)})
}

func (s *Server) getCase(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFromContext(r.Context())
	value, err := s.dependencies.Cases.Get(r.Context(), actor, r.PathValue("case_id"))
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, makeCaseDetailsView(value))
}

func (s *Server) listCases(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFromContext(r.Context())
	limit, err := queryInt(r, "limit", 25, 1, 100)
	if err != nil {
		writeError(w, r, &domain.FieldError{Field: "limit", Message: err.Error()})
		return
	}
	offset, err := queryInt(r, "offset", 0, 0, 1000000)
	if err != nil {
		writeError(w, r, &domain.FieldError{Field: "offset", Message: err.Error()})
		return
	}
	filter := repository.CaseFilter{Language: strings.TrimSpace(r.URL.Query().Get("language")), Limit: limit, Offset: offset}
	if rawStatus := strings.TrimSpace(r.URL.Query().Get("status")); rawStatus != "" {
		status := domain.CaseStatus(rawStatus)
		if !status.Valid() {
			writeError(w, r, &domain.FieldError{Field: "status", Message: "is unsupported"})
			return
		}
		filter.Status = &status
	}
	values, total, err := s.dependencies.Cases.List(r.Context(), actor, filter)
	if err != nil {
		writeError(w, r, err)
		return
	}
	views := make([]caseView, 0, len(values))
	for _, value := range values {
		views = append(views, makeCaseView(value))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": views, "total": total, "limit": limit, "offset": offset})
}

type transitionCaseRequest struct {
	ExpectedVersion int64             `json:"expected_version"`
	Target          domain.CaseStatus `json:"target"`
}

func (s *Server) transitionCase(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFromContext(r.Context())
	var input transitionCaseRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, r, &domain.FieldError{Field: "body", Message: err.Error()})
		return
	}
	if !input.Target.Valid() {
		writeError(w, r, &domain.FieldError{Field: "target", Message: "is unsupported"})
		return
	}
	value, err := s.dependencies.Cases.Transition(r.Context(), actor, r.PathValue("case_id"), input.ExpectedVersion, input.Target)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"case": makeCaseView(value)})
}
