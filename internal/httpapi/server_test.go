package httpapi_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/app"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/config"
)

func TestHealthAndReadyExposeDistinctDependencyChecks(t *testing.T) {
	application := newHTTPApp(t)
	for _, path := range []string{"/healthz", "/readyz"} {
		response := perform(application.HTTP.Handler(), http.MethodGet, path, nil, nil)
		if response.Code != http.StatusOK {
			t.Fatalf("GET %s returned %d: %s", path, response.Code, response.Body.Bytes())
		}
		if response.Header().Get("X-Request-ID") == "" {
			t.Fatalf("GET %s omitted request id", path)
		}
	}
}

func TestLoginProtectedRouteAndLogoutRevocation(t *testing.T) {
	application := newHTTPApp(t)
	handler := application.HTTP.Handler()
	token := login(t, handler, "coordinator@example.test", "foundation-password")
	response := perform(handler, http.MethodGet, "/v1/cases", nil, map[string]string{"Authorization": "Bearer " + token})
	if response.Code != http.StatusOK || !bytes.Contains(response.Body.Bytes(), []byte(`"total":0`)) {
		t.Fatalf("protected list returned %d: %s", response.Code, response.Body.Bytes())
	}
	response = perform(handler, http.MethodPost, "/v1/logout", nil, map[string]string{"Authorization": "Bearer " + token})
	if response.Code != http.StatusNoContent {
		t.Fatalf("logout returned %d", response.Code)
	}
	response = perform(handler, http.MethodGet, "/v1/cases", nil, map[string]string{"Authorization": "Bearer " + token})
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("revoked token returned %d", response.Code)
	}
}

func TestCreateCaseIsIdempotentAndRedactsPassportMaterial(t *testing.T) {
	application := newHTTPApp(t)
	handler := application.HTTP.Handler()
	token := login(t, handler, "coordinator@example.test", "foundation-password")
	now := time.Now().UTC().Truncate(time.Second)
	payload := map[string]any{
		"reference": "HTTP-CASE-001", "traveler_name": "HTTP Visitor", "passport_number": "SECRET-PASSPORT-42",
		"preferred_language": "fr", "party_size": 2, "arrival_at": now.Add(48 * time.Hour),
		"departure_at": now.Add(96 * time.Hour), "contact_deadline": now.Add(24 * time.Hour),
		"initial_consent_organization_id": "org_immigration_center_1",
		"initial_consent_scope":           "passport_verification", "initial_consent_expires_at": now.Add(72 * time.Hour),
		"arrival_window_ends_at": now.Add(49 * time.Hour),
	}
	firstStatus, firstHeaders, firstBody := createCase(t, handler, token, "http-idem-key", payload)
	if firstStatus != http.StatusCreated {
		t.Fatalf("first create returned %d: %s", firstStatus, firstBody)
	}
	if firstHeaders.Get("Idempotency-Replayed") != "" {
		t.Fatal("first create marked as replay")
	}
	if bytes.Contains(firstBody, []byte("SECRET-PASSPORT-42")) || bytes.Contains(firstBody, []byte("passport_fingerprint")) {
		t.Fatalf("response exposed passport material: %s", firstBody)
	}
	secondStatus, secondHeaders, secondBody := createCase(t, handler, token, "http-idem-key", payload)
	if secondStatus != http.StatusOK || secondHeaders.Get("Idempotency-Replayed") != "true" {
		t.Fatalf("replay returned %d headers=%v body=%s", secondStatus, secondHeaders, secondBody)
	}
	var first, second struct {
		Case struct {
			ID string `json:"id"`
		} `json:"case"`
	}
	if err := json.Unmarshal(firstBody, &first); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(secondBody, &second); err != nil {
		t.Fatal(err)
	}
	if first.Case.ID == "" || first.Case.ID != second.Case.ID {
		t.Fatalf("idempotent ids differ: first=%q second=%q", first.Case.ID, second.Case.ID)
	}
}

func TestHTTPErrorContractMapsValidationAndCarriesRequestID(t *testing.T) {
	application := newHTTPApp(t)
	handler := application.HTTP.Handler()
	token := login(t, handler, "coordinator@example.test", "foundation-password")
	response := perform(handler, http.MethodPost, "/v1/cases", strings.NewReader(`{"unknown":true}`), map[string]string{
		"Authorization": "Bearer " + token, "Content-Type": "application/json",
		"Idempotency-Key": "invalid-body", "X-Request-ID": "client-request-42",
	})
	var body struct {
		Error struct {
			Code      string `json:"code"`
			Message   string `json:"message"`
			RequestID string `json:"request_id"`
		} `json:"error"`
	}
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if response.Code != http.StatusBadRequest || body.Error.Code != "validation_failed" {
		t.Fatalf("unexpected error mapping: status=%d body=%+v", response.Code, body)
	}
	if body.Error.RequestID != "client-request-42" || response.Header().Get("X-Request-ID") != "client-request-42" {
		t.Fatalf("request id not preserved: header=%q body=%q", response.Header().Get("X-Request-ID"), body.Error.RequestID)
	}
	if !strings.Contains(body.Error.Message, "unknown field") {
		t.Fatalf("validation message lost decoder detail: %q", body.Error.Message)
	}
}

func TestUnauthenticatedRequestReturnsStableJSONInsteadOfRedirect(t *testing.T) {
	application := newHTTPApp(t)
	response := perform(application.HTTP.Handler(), http.MethodGet, "/v1/cases", nil, nil)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", response.Code)
	}
	if response.Header().Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("unexpected content type: %s", response.Header().Get("Content-Type"))
	}
	var body map[string]any
	if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if body["error"] == nil {
		t.Fatalf("missing error envelope: %+v", body)
	}
}

func newHTTPApp(t *testing.T) *app.App {
	t.Helper()
	cfg := config.Config{
		ListenAddress: ":0", DatabasePath: filepath.Join(t.TempDir(), "http.db"), SessionTTL: time.Hour,
		WorkerPollInterval: time.Hour, WorkerLeaseDuration: time.Minute, WorkerConcurrency: 1,
		BootstrapEmail: "coordinator@example.test", BootstrapPassword: "foundation-password",
		BootstrapOrgName: "Test Reception",
	}
	application, err := app.Build(context.Background(), cfg)
	if err != nil {
		t.Fatalf("build app: %v", err)
	}
	t.Cleanup(func() { _ = application.Close() })
	return application
}

func login(t *testing.T, handler http.Handler, email, password string) string {
	t.Helper()
	body, _ := json.Marshal(map[string]string{"email": email, "password": password})
	response := perform(handler, http.MethodPost, "/v1/login", bytes.NewReader(body), map[string]string{"Content-Type": "application/json"})
	var result struct {
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(response.Body).Decode(&result); err != nil {
		t.Fatalf("decode login: %v", err)
	}
	if response.Code != http.StatusOK || result.AccessToken == "" {
		t.Fatalf("login returned %d token=%q", response.Code, result.AccessToken)
	}
	return result.AccessToken
}

func createCase(t *testing.T, handler http.Handler, token, key string, payload any) (int, http.Header, []byte) {
	t.Helper()
	body, _ := json.Marshal(payload)
	response := perform(handler, http.MethodPost, "/v1/cases", bytes.NewReader(body), map[string]string{
		"Authorization": "Bearer " + token, "Content-Type": "application/json", "Idempotency-Key": key,
	})
	return response.Code, response.Header().Clone(), response.Body.Bytes()
}

func perform(handler http.Handler, method, path string, body io.Reader, headers map[string]string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, body)
	for key, value := range headers {
		request.Header.Set(key, value)
	}
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}
