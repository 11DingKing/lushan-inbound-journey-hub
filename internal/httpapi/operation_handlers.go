package httpapi

import (
	"net/http"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/service"
)

type addSegmentsRequest struct {
	ExpectedCaseVersion int64                     `json:"expected_case_version"`
	Segments            []service.AddSegmentInput `json:"segments"`
}

func (s *Server) addSegments(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFromContext(r.Context())
	var input addSegmentsRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, r, &domain.FieldError{Field: "body", Message: err.Error()})
		return
	}
	for index := range input.Segments {
		input.Segments[index].CaseID = r.PathValue("case_id")
	}
	segments, caseValue, err := s.dependencies.Itineraries.AddBatch(r.Context(), actor, r.PathValue("case_id"), input.ExpectedCaseVersion, input.Segments)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"segments": segments, "case": makeCaseView(caseValue)})
}

type createRequestBody struct {
	Kind              domain.RequestKind `json:"kind"`
	Channel           string             `json:"channel"`
	ExternalReference string             `json:"external_reference"`
	DueAt             time.Time          `json:"due_at"`
}

func (s *Server) createRequest(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFromContext(r.Context())
	var input createRequestBody
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, r, &domain.FieldError{Field: "body", Message: err.Error()})
		return
	}
	value, replayed, err := s.dependencies.Requests.Create(r.Context(), actor, service.CreateRequestInput{
		CaseID: r.PathValue("case_id"), Kind: input.Kind, Channel: input.Channel,
		ExternalReference: input.ExternalReference, DueAt: input.DueAt,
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
	writeJSON(w, status, map[string]any{"request": value})
}

type transitionRequestBody struct {
	ExpectedVersion int64                `json:"expected_version"`
	Target          domain.RequestStatus `json:"target"`
}

func (s *Server) transitionRequest(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFromContext(r.Context())
	var input transitionRequestBody
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, r, &domain.FieldError{Field: "body", Message: err.Error()})
		return
	}
	value, err := s.dependencies.Requests.Transition(r.Context(), actor, r.PathValue("request_id"), input.ExpectedVersion, input.Target)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"request": value})
}

type requestHandoffBody struct {
	ToOrganization      string    `json:"to_organization_id"`
	ExpectedCaseVersion int64     `json:"expected_case_version"`
	ExpiresAt           time.Time `json:"expires_at"`
}

func (s *Server) requestHandoff(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFromContext(r.Context())
	var input requestHandoffBody
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, r, &domain.FieldError{Field: "body", Message: err.Error()})
		return
	}
	value, err := s.dependencies.Handoffs.Request(r.Context(), actor, service.RequestHandoffInput{
		CaseID: r.PathValue("case_id"), ToOrganization: input.ToOrganization,
		ExpectedCaseVersion: input.ExpectedCaseVersion, ExpiresAt: input.ExpiresAt,
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"handoff": value})
}

type acceptHandoffBody struct {
	ExpectedHandoffVersion int64 `json:"expected_handoff_version"`
	ExpectedCaseVersion    int64 `json:"expected_case_version"`
}

func (s *Server) acceptHandoff(w http.ResponseWriter, r *http.Request) {
	actor, _ := actorFromContext(r.Context())
	var input acceptHandoffBody
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, r, &domain.FieldError{Field: "body", Message: err.Error()})
		return
	}
	handoff, caseValue, err := s.dependencies.Handoffs.Accept(r.Context(), actor, r.PathValue("handoff_id"), input.ExpectedHandoffVersion, input.ExpectedCaseVersion)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"handoff": handoff, "case": makeCaseView(caseValue)})
}
