package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/timeutil"
)

type Service struct {
	store repository.Store
	clock timeutil.Clock
	ttl   time.Duration
}

type LoginResult struct {
	Token     string
	ExpiresAt time.Time
	User      domain.User
}

func NewService(store repository.Store, clock timeutil.Clock, ttl time.Duration) *Service {
	return &Service{store: store, clock: clock, ttl: ttl}
}

func (s *Service) HashPassword(password string) (string, error) {
	if len(password) < 10 || len(password) > 128 {
		return "", &domain.FieldError{Field: "password", Message: "must contain between 10 and 128 characters"}
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return "", fmt.Errorf("hash password: %w", err)
	}
	return string(hash), nil
}

func (s *Service) Login(ctx context.Context, email, password string) (LoginResult, error) {
	if strings.TrimSpace(email) == "" || password == "" {
		return LoginResult{}, domain.ErrUnauthorized
	}
	user, err := s.store.FindUserByEmail(ctx, strings.ToLower(strings.TrimSpace(email)))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return LoginResult{}, domain.ErrUnauthorized
		}
		return LoginResult{}, fmt.Errorf("login lookup: %w", err)
	}
	if !user.Active || !user.Organization.Enabled {
		return LoginResult{}, domain.ErrForbidden
	}
	if err = bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)); err != nil {
		return LoginResult{}, domain.ErrUnauthorized
	}
	token, err := newToken()
	if err != nil {
		return LoginResult{}, fmt.Errorf("create session token: %w", err)
	}
	now := s.clock.Now()
	session := domain.Session{
		TokenHash: hashToken(token),
		User:      user,
		ExpiresAt: now.Add(s.ttl),
		CreatedAt: now,
	}
	if err = s.store.CreateSession(ctx, session); err != nil {
		return LoginResult{}, fmt.Errorf("persist session: %w", err)
	}
	user.PasswordHash = ""
	return LoginResult{Token: token, ExpiresAt: session.ExpiresAt, User: user}, nil
}

func (s *Service) Authenticate(ctx context.Context, token string) (domain.User, error) {
	if strings.TrimSpace(token) == "" {
		return domain.User{}, domain.ErrUnauthorized
	}
	session, err := s.store.FindSession(ctx, hashToken(token))
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.User{}, domain.ErrUnauthorized
		}
		return domain.User{}, fmt.Errorf("authenticate session: %w", err)
	}
	if err = session.IsActive(s.clock.Now()); err != nil {
		if errors.Is(err, domain.ErrExpired) || errors.Is(err, domain.ErrRevoked) {
			return domain.User{}, domain.ErrUnauthorized
		}
		return domain.User{}, err
	}
	session.User.PasswordHash = ""
	return session.User, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	if strings.TrimSpace(token) == "" {
		return domain.ErrUnauthorized
	}
	if err := s.store.RevokeSession(ctx, hashToken(token), s.clock.Now()); err != nil {
		if errors.Is(err, domain.ErrVersionConflict) {
			return domain.ErrUnauthorized
		}
		return fmt.Errorf("logout: %w", err)
	}
	return nil
}

func (s *Service) Cleanup(ctx context.Context) (int64, error) {
	now := s.clock.Now()
	removed, err := s.store.DeleteExpiredSessions(ctx, now)
	if err != nil {
		return 0, fmt.Errorf("cleanup sessions at %s: %w", now.Format(time.RFC3339Nano), err)
	}
	return removed, nil
}

func newToken() (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(raw), nil
}

func hashToken(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}
