package idempotency

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/timeutil"
)

type Service struct {
	store repository.Store
	clock timeutil.Clock
	ttl   time.Duration
}

func NewService(store repository.Store, clock timeutil.Clock, ttl time.Duration) *Service {
	return &Service{store: store, clock: clock, ttl: ttl}
}

func HashRequest(value any) (string, error) {
	content, err := json.Marshal(value)
	if err != nil {
		return "", fmt.Errorf("marshal idempotent request: %w", err)
	}
	hash := sha256.Sum256(content)
	return hex.EncodeToString(hash[:]), nil
}

func (s *Service) Lookup(ctx context.Context, subjectID, method, path, key, requestHash string) (*domain.IdempotencyRecord, error) {
	record, err := s.store.FindIdempotency(ctx, subjectID, method, path, key)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, nil
		}
		return nil, fmt.Errorf("lookup idempotency: %w", err)
	}
	if !s.clock.Now().Before(record.ExpiresAt) {
		return nil, nil
	}
	if record.RequestHash != requestHash {
		return nil, domain.ErrIdempotencyReuse
	}
	return &record, nil
}

func (s *Service) NewRecord(subjectID, method, path, key, requestHash string, status int, body []byte) domain.IdempotencyRecord {
	now := s.clock.Now()
	return domain.IdempotencyRecord{
		SubjectID:      subjectID,
		Method:         method,
		Path:           path,
		Key:            key,
		RequestHash:    requestHash,
		ResponseStatus: status,
		ResponseBody:   append([]byte(nil), body...),
		CreatedAt:      now,
		ExpiresAt:      now.Add(s.ttl),
	}
}
