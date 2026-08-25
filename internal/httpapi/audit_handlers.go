package httpapi

import (
	"net/http"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
)

func (s *Server) listAudit(w http.ResponseWriter, r *http.Request) {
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
	values, total, err := s.dependencies.Audits.List(r.Context(), actor, repository.AuditFilter{
		ObjectType: r.URL.Query().Get("object_type"), ObjectID: r.URL.Query().Get("object_id"),
		Limit: limit, Offset: offset,
	})
	if err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": values, "total": total, "limit": limit, "offset": offset})
}
