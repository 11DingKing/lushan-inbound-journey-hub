package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
)

func (t *transaction) CreateIdempotency(ctx context.Context, value domain.IdempotencyRecord) error {
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO idempotency_keys(
			subject_id, method, path, key, request_hash, response_status,
			response_body, created_at, expires_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		value.SubjectID, value.Method, value.Path, value.Key, value.RequestHash,
		value.ResponseStatus, value.ResponseBody, timeText(value.CreatedAt), timeText(value.ExpiresAt))
	return translateWriteError("create idempotency record", err)
}

func (s *Store) FindIdempotency(ctx context.Context, subjectID, method, path, key string) (domain.IdempotencyRecord, error) {
	var value domain.IdempotencyRecord
	var createdAt, expiresAt string
	if err := s.db.QueryRowContext(ctx, `
		SELECT subject_id, method, path, key, request_hash, response_status,
		       response_body, created_at, expires_at
		FROM idempotency_keys
		WHERE subject_id = ? AND method = ? AND path = ? AND key = ?`,
		subjectID, method, path, key).Scan(
		&value.SubjectID, &value.Method, &value.Path, &value.Key, &value.RequestHash,
		&value.ResponseStatus, &value.ResponseBody, &createdAt, &expiresAt,
	); err != nil {
		if err == sql.ErrNoRows {
			return domain.IdempotencyRecord{}, domain.ErrNotFound
		}
		return domain.IdempotencyRecord{}, fmt.Errorf("find idempotency record: %w", err)
	}
	var err error
	if value.CreatedAt, err = parseTime(createdAt); err != nil {
		return domain.IdempotencyRecord{}, err
	}
	if value.ExpiresAt, err = parseTime(expiresAt); err != nil {
		return domain.IdempotencyRecord{}, err
	}
	return value, nil
}
