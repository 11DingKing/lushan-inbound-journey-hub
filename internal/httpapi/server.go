package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/auth"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/service"
)

type Dependencies struct {
	Auth        *auth.Service
	Cases       *service.CaseService
	Requests    *service.RequestService
	Handoffs    *service.HandoffService
	Itineraries *service.ItineraryService
	Audits      *service.AuditService
	Store       repository.Store
	Logger      *slog.Logger
}

type Server struct {
	dependencies Dependencies
	handler      http.Handler
}

func New(dependencies Dependencies) *Server {
	server := &Server{dependencies: dependencies}
	public := http.NewServeMux()
	public.HandleFunc("GET /healthz", server.health)
	public.HandleFunc("GET /readyz", server.ready)
	public.HandleFunc("POST /v1/login", server.login)

	protected := http.NewServeMux()
	protected.HandleFunc("POST /v1/logout", server.logout)
	protected.HandleFunc("GET /v1/cases", server.listCases)
	protected.HandleFunc("POST /v1/cases", server.createCase)
	protected.HandleFunc("GET /v1/cases/{case_id}", server.getCase)
	protected.HandleFunc("POST /v1/cases/{case_id}/transitions", server.transitionCase)
	protected.HandleFunc("POST /v1/cases/{case_id}/segments", server.addSegments)
	protected.HandleFunc("POST /v1/cases/{case_id}/requests", server.createRequest)
	protected.HandleFunc("POST /v1/requests/{request_id}/transitions", server.transitionRequest)
	protected.HandleFunc("POST /v1/cases/{case_id}/handoffs", server.requestHandoff)
	protected.HandleFunc("POST /v1/handoffs/{handoff_id}/accept", server.acceptHandoff)
	protected.HandleFunc("GET /v1/audit-events", server.listAudit)
	public.Handle("/v1/", authMiddleware(dependencies.Auth, protected))
	server.handler = requestMiddleware(dependencies.Logger, public)
	return server
}

func (s *Server) Handler() http.Handler {
	return s.handler
}

func (s *Server) HTTPServer(address string) *http.Server {
	return &http.Server{
		Addr: address, Handler: s.handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "alive"})
}

func (s *Server) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.dependencies.Store.Health(ctx); err != nil {
		writeError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ready"})
}
