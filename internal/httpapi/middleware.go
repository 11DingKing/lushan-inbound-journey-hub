package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"runtime/debug"
	"strings"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/audit"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/auth"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
)

type actorKey struct{}
type tokenKey struct{}

func requestMiddleware(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestID := strings.TrimSpace(r.Header.Get("X-Request-ID"))
		if requestID == "" || len(requestID) > 128 {
			requestID = newRequestID()
		}
		ctx := audit.WithRequestID(r.Context(), requestID)
		w.Header().Set("X-Request-ID", requestID)
		started := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			if recovered := recover(); recovered != nil {
				logger.ErrorContext(ctx, "panic recovered", "panic", recovered, "stack", string(debug.Stack()), "request_id", requestID)
				if !recorder.wroteHeader {
					writeJSON(recorder, http.StatusInternalServerError, errorBody{Error: apiError{
						Code: "internal_error", Message: "The request could not be completed.", RequestID: requestID,
					}})
				}
			}
			logger.InfoContext(ctx, "http request", "method", r.Method, "path", r.URL.Path,
				"status", recorder.status, "duration_ms", time.Since(started).Milliseconds(), "request_id", requestID)
		}()
		next.ServeHTTP(recorder, r.WithContext(ctx))
	})
}

func authMiddleware(service *auth.Service, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		header := strings.TrimSpace(r.Header.Get("Authorization"))
		parts := strings.SplitN(header, " ", 2)
		if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) == "" {
			writeError(w, r, domain.ErrUnauthorized)
			return
		}
		token := strings.TrimSpace(parts[1])
		actor, err := service.Authenticate(r.Context(), token)
		if err != nil {
			writeError(w, r, err)
			return
		}
		ctx := context.WithValue(r.Context(), actorKey{}, actor)
		ctx = context.WithValue(ctx, tokenKey{}, token)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func actorFromContext(ctx context.Context) (domain.User, bool) {
	value, ok := ctx.Value(actorKey{}).(domain.User)
	return value, ok
}

func tokenFromContext(ctx context.Context) string {
	value, _ := ctx.Value(tokenKey{}).(string)
	return value
}

func newRequestID() string {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "request-unavailable"
	}
	return hex.EncodeToString(raw)
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.wroteHeader {
		return
	}
	r.wroteHeader = true
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(content []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(content)
}
