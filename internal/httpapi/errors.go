package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/audit"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
)

type errorBody struct {
	Error apiError `json:"error"`
}

type apiError struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	RequestID string `json:"request_id"`
}

func writeError(w http.ResponseWriter, r *http.Request, err error) {
	status := http.StatusInternalServerError
	code := "internal_error"
	message := "The request could not be completed."
	var fieldErr *domain.FieldError
	switch {
	case errors.Is(err, domain.ErrUnauthorized), errors.Is(err, domain.ErrExpired), errors.Is(err, domain.ErrRevoked):
		status, code, message = http.StatusUnauthorized, "unauthorized", "Authentication is required or has expired."
	case errors.Is(err, domain.ErrForbidden):
		status, code, message = http.StatusForbidden, "forbidden", "The authenticated user cannot access this resource."
	case errors.Is(err, domain.ErrNotFound):
		status, code, message = http.StatusNotFound, "not_found", "The requested resource was not found."
	case errors.Is(err, domain.ErrIdempotencyReuse):
		status, code, message = http.StatusConflict, "idempotency_key_reused", "The idempotency key was used for a different request."
	case errors.Is(err, domain.ErrVersionConflict):
		status, code, message = http.StatusConflict, "version_conflict", "The resource changed; reload it before retrying."
	case errors.Is(err, domain.ErrInvalidTransition):
		status, code, message = http.StatusConflict, "invalid_transition", "The requested state transition is not allowed."
	case errors.Is(err, domain.ErrCapacityConflict):
		status, code, message = http.StatusConflict, "capacity_conflict", "The requested capacity is no longer available."
	case errors.Is(err, domain.ErrServiceClosed):
		status, code, message = http.StatusConflict, "service_point_closed", "The service point is closed at the requested time."
	case errors.Is(err, domain.ErrConflict):
		status, code, message = http.StatusConflict, "conflict", "The request conflicts with current state."
	case errors.As(err, &fieldErr), errors.Is(err, domain.ErrValidation):
		status, code, message = http.StatusBadRequest, "validation_failed", err.Error()
	case errors.Is(err, context.Canceled):
		status, code, message = 499, "request_cancelled", "The request was cancelled."
	}
	writeJSON(w, status, errorBody{Error: apiError{Code: code, Message: message, RequestID: audit.RequestID(r.Context())}})
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
