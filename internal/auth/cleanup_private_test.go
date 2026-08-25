package auth

import (
	"context"
	"testing"
)

func TestCleanupRemovesSessionAtExactExpiryBoundary(t *testing.T) {
	service, _, clock, user := newAuthFixture(t)
	login, err := service.Login(context.Background(), user.Email, "correct-password")
	if err != nil { t.Fatal(err) }
	clock.Set(login.ExpiresAt)
	removed, err := service.Cleanup(context.Background())
	if err != nil { t.Fatal(err) }
	if removed != 1 { t.Fatalf("expected boundary-expired session removed, count=%d", removed) }
}
