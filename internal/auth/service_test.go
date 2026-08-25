package auth

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/storage/sqlite"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/timeutil"
)

func TestLoginAuthenticateLogoutLifecycle(t *testing.T) {
	service, store, clock, user := newAuthFixture(t)
	result, err := service.Login(context.Background(), user.Email, "correct-password")
	if err != nil {
		t.Fatalf("login failed: %v", err)
	}
	if len(result.Token) < 40 {
		t.Fatalf("token is unexpectedly short: %q", result.Token)
	}
	if result.User.PasswordHash != "" {
		t.Fatal("login response exposed password hash")
	}
	if !result.ExpiresAt.Equal(clock.Now().Add(2 * time.Hour)) {
		t.Fatalf("unexpected expiry: %s", result.ExpiresAt)
	}
	authenticated, err := service.Authenticate(context.Background(), result.Token)
	if err != nil {
		t.Fatalf("authenticate failed: %v", err)
	}
	if authenticated.ID != user.ID || authenticated.Organization.ID != user.Organization.ID {
		t.Fatalf("unexpected principal: %+v", authenticated)
	}
	if err = service.Logout(context.Background(), result.Token); err != nil {
		t.Fatalf("logout failed: %v", err)
	}
	if _, err = service.Authenticate(context.Background(), result.Token); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected revoked token unauthorized, got %v", err)
	}
	if err = store.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func TestLoginRejectsUnknownUserWrongPasswordAndBlankInput(t *testing.T) {
	service, _, _, user := newAuthFixture(t)
	tests := []struct {
		name     string
		email    string
		password string
	}{
		{name: "unknown user", email: "missing@example.test", password: "correct-password"},
		{name: "wrong password", email: user.Email, password: "incorrect-password"},
		{name: "blank email", email: "", password: "correct-password"},
		{name: "blank password", email: user.Email, password: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := service.Login(context.Background(), test.email, test.password); !errors.Is(err, domain.ErrUnauthorized) {
				t.Fatalf("expected unauthorized, got %v", err)
			}
		})
	}
}

func TestLoginNormalizesEmailCaseAndWhitespace(t *testing.T) {
	service, _, _, user := newAuthFixture(t)
	result, err := service.Login(context.Background(), "  "+strings.ToUpper(user.Email)+"  ", "correct-password")
	if err != nil {
		t.Fatalf("normalized login failed: %v", err)
	}
	if result.User.ID != user.ID {
		t.Fatalf("expected user %s, got %s", user.ID, result.User.ID)
	}
}

func TestAuthenticateRejectsExpiredSessionAtBoundary(t *testing.T) {
	service, _, clock, user := newAuthFixture(t)
	result, err := service.Login(context.Background(), user.Email, "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	clock.Set(result.ExpiresAt)
	if _, err = service.Authenticate(context.Background(), result.Token); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected expiration at exact boundary, got %v", err)
	}
}

func TestAuthenticateRejectsMalformedAndUnknownTokens(t *testing.T) {
	service, _, _, _ := newAuthFixture(t)
	for _, token := range []string{"", " ", "unknown-token"} {
		if _, err := service.Authenticate(context.Background(), token); !errors.Is(err, domain.ErrUnauthorized) {
			t.Errorf("token %q: expected unauthorized, got %v", token, err)
		}
	}
}

func TestLogoutRejectsTokenReuse(t *testing.T) {
	service, _, _, user := newAuthFixture(t)
	result, err := service.Login(context.Background(), user.Email, "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Logout(context.Background(), result.Token); err != nil {
		t.Fatal(err)
	}
	if err = service.Logout(context.Background(), result.Token); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected second logout unauthorized, got %v", err)
	}
}

func TestCleanupDeletesExpiredAndRevokedSessions(t *testing.T) {
	service, store, clock, user := newAuthFixture(t)
	first, err := service.Login(context.Background(), user.Email, "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Login(context.Background(), user.Email, "correct-password")
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Logout(context.Background(), first.Token); err != nil {
		t.Fatal(err)
	}
	clock.Advance(3 * time.Hour)
	count, err := service.Cleanup(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Fatalf("expected two sessions deleted, got %d", count)
	}
	if _, err = service.Authenticate(context.Background(), second.Token); !errors.Is(err, domain.ErrUnauthorized) {
		t.Fatalf("expected cleaned session unauthorized, got %v", err)
	}
	if err = store.Health(context.Background()); err != nil {
		t.Fatalf("cleanup damaged database: %v", err)
	}
}

func TestHashPasswordValidatesLengthAndProducesVerifiableSaltedHashes(t *testing.T) {
	service, _, _, _ := newAuthFixture(t)
	for _, invalid := range []string{"short", strings.Repeat("x", 129)} {
		if _, err := service.HashPassword(invalid); !errors.Is(err, domain.ErrValidation) {
			t.Errorf("expected password length validation, got %v", err)
		}
	}
	first, err := service.HashPassword("another-correct-password")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.HashPassword("another-correct-password")
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("expected bcrypt salts to produce different hashes")
	}
}

func TestBootstrapIsRepeatableAndCreatesLoginPrincipal(t *testing.T) {
	clock := timeutil.NewManualClock(time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC))
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "bootstrap.db"), clock)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service := NewService(store, clock, time.Hour)
	input := BootstrapInput{OrganizationName: "Reception", Email: "bootstrap@example.test", Password: "bootstrap-password"}
	if err = service.Bootstrap(context.Background(), input); err != nil {
		t.Fatalf("first bootstrap failed: %v", err)
	}
	if err = service.Bootstrap(context.Background(), input); err != nil {
		t.Fatalf("second bootstrap failed: %v", err)
	}
	result, err := service.Login(context.Background(), input.Email, input.Password)
	if err != nil {
		t.Fatalf("bootstrap login failed: %v", err)
	}
	if result.User.Role != domain.RoleReceptionCoordinator {
		t.Fatalf("unexpected bootstrap role: %s", result.User.Role)
	}
}

func newAuthFixture(t *testing.T) (*Service, *sqlite.Store, *timeutil.ManualClock, domain.User) {
	t.Helper()
	clock := timeutil.NewManualClock(time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC))
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "auth.db"), clock)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service := NewService(store, clock, 2*time.Hour)
	organization := domain.Organization{ID: "org_auth", Name: "Auth Org", Kind: domain.OrganizationReception,
		TimeZone: "Asia/Shanghai", Enabled: true, CreatedAt: clock.Now(), UpdatedAt: clock.Now()}
	if err = store.CreateOrganization(context.Background(), organization); err != nil {
		t.Fatal(err)
	}
	hash, err := service.HashPassword("correct-password")
	if err != nil {
		t.Fatal(err)
	}
	user := domain.User{ID: "user_auth", Organization: organization, Email: "auth@example.test",
		PasswordHash: hash, DisplayName: "Auth User", Role: domain.RoleReceptionCoordinator,
		Active: true, CreatedAt: clock.Now(), UpdatedAt: clock.Now()}
	if err = store.CreateUser(context.Background(), user); err != nil {
		t.Fatal(err)
	}
	return service, store, clock, user
}
