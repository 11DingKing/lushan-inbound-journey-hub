package httpapi

import (
	"net/http"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
)

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var input loginRequest
	if err := decodeJSON(w, r, &input); err != nil {
		writeError(w, r, &domain.FieldError{Field: "body", Message: err.Error()})
		return
	}
	result, err := s.dependencies.Auth.Login(r.Context(), input.Email, input.Password)
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": result.Token,
		"token_type":   "Bearer",
		"expires_at":   result.ExpiresAt,
		"user":         makeUserView(result.User),
	})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if err := s.dependencies.Auth.Logout(r.Context(), tokenFromContext(r.Context())); err != nil {
		writeError(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
