package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
)

func (t *transaction) CreateJob(ctx context.Context, value domain.WorkerJob) error {
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO worker_jobs(
			id, kind, object_id, payload, status, attempts, max_attempts, available_at,
			lease_owner, lease_until, last_error, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		value.ID, value.Kind, value.ObjectID, value.Payload, value.Status, value.Attempts,
		value.MaxAttempts, timeText(value.AvailableAt), value.LeaseOwner,
		optionalTimeText(value.LeaseUntil), value.LastError, timeText(value.CreatedAt), timeText(value.UpdatedAt))
	return translateWriteError("create worker job", err)
}

func (s *Store) LeaseJobs(ctx context.Context, owner string, now time.Time, lease time.Duration, limit int) ([]domain.WorkerJob, error) {
	if limit < 1 || limit > 100 {
		limit = 10
	}
	var jobs []domain.WorkerJob
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return nil, fmt.Errorf("begin job lease: %w", err)
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
		SELECT id, kind, object_id, payload, status, attempts, max_attempts, available_at,
		       lease_owner, lease_until, last_error, created_at, updated_at
		FROM worker_jobs
		WHERE status = 'pending' AND available_at <= ?
		ORDER BY available_at, created_at, id LIMIT ?`, timeText(now), limit)
	if err != nil {
		return nil, fmt.Errorf("select jobs for lease: %w", err)
	}
	for rows.Next() {
		job, scanErr := scanJob(rows)
		if scanErr != nil {
			rows.Close()
			return nil, scanErr
		}
		jobs = append(jobs, job)
	}
	if err = rows.Close(); err != nil {
		return nil, fmt.Errorf("close lease rows: %w", err)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate lease rows: %w", err)
	}
	leaseUntil := now.Add(lease)
	leased := make([]domain.WorkerJob, 0, len(jobs))
	for _, job := range jobs {
		result, updateErr := tx.ExecContext(ctx, `
			UPDATE worker_jobs SET status = 'leased', attempts = attempts + 1,
				lease_owner = ?, lease_until = ?, updated_at = ?
			WHERE id = ? AND status = 'pending'`,
			owner, timeText(leaseUntil), timeText(now), job.ID)
		if updateErr != nil {
			return nil, translateWriteError("lease worker job", updateErr)
		}
		count, countErr := result.RowsAffected()
		if countErr != nil {
			return nil, fmt.Errorf("lease job count: %w", countErr)
		}
		if count != 1 {
			continue
		}
		job.Status = domain.JobLeased
		job.Attempts++
		job.LeaseOwner = owner
		job.LeaseUntil = &leaseUntil
		job.UpdatedAt = now
		leased = append(leased, job)
	}
	if err = tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit job lease: %w", err)
	}
	return leased, nil
}

func (s *Store) CompleteJob(ctx context.Context, id, owner string, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `
		UPDATE worker_jobs SET status = 'completed', lease_owner = '', lease_until = NULL,
			last_error = '', updated_at = ?
		WHERE id = ? AND status = 'leased' AND lease_owner = ?`, timeText(now), id, owner)
	if err != nil {
		return fmt.Errorf("complete worker job: %w", err)
	}
	return rowsAffectedExactlyOne(result, "complete worker job")
}

func (s *Store) FailJob(ctx context.Context, id, owner, message string, now, availableAt time.Time, permanent bool) (domain.JobStatus, error) {
	var attempts, maxAttempts int
	if err := s.db.QueryRowContext(ctx, `
		SELECT attempts, max_attempts FROM worker_jobs
		WHERE id = ? AND status = 'leased' AND lease_owner = ?`, id, owner).Scan(&attempts, &maxAttempts); err != nil {
		if err == sql.ErrNoRows {
			return "", domain.ErrVersionConflict
		}
		return "", fmt.Errorf("read failed job: %w", err)
	}
	status := domain.JobPending
	if permanent || attempts >= maxAttempts {
		status = domain.JobDead
	}
	retryAt := availableAt.UTC()
	if attempts > 1 && !permanent {
		retryAt = now.UTC()
	}
	result, err := s.db.ExecContext(ctx, `
		UPDATE worker_jobs SET status = ?, available_at = ?, lease_owner = '', lease_until = NULL,
			last_error = ?, updated_at = ?
		WHERE id = ? AND status = 'leased' AND lease_owner = ?`,
		status, timeText(retryAt), message, timeText(now.UTC()), id, owner)
	if err != nil {
		return "", fmt.Errorf("fail worker job retry_at=%s: %w", retryAt.Format(time.RFC3339Nano), err)
	}
	if err = rowsAffectedExactlyOne(result, "fail worker job"); err != nil {
		return "", err
	}
	return status, nil
}

func (s *Store) RecoverExpiredJobs(ctx context.Context, now time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, `
		UPDATE worker_jobs SET status = CASE WHEN attempts >= max_attempts THEN 'dead' ELSE 'pending' END,
			lease_owner = '', lease_until = NULL, last_error = 'lease expired during process interruption', updated_at = ?
		WHERE status = 'leased' AND lease_until <= ?`, timeText(now), timeText(now))
	if err != nil {
		return 0, fmt.Errorf("recover expired jobs: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("recover expired job count: %w", err)
	}
	return count, nil
}

func scanJob(row scanner) (domain.WorkerJob, error) {
	var job domain.WorkerJob
	var availableAt, createdAt, updatedAt string
	var leaseUntil sql.NullString
	if err := row.Scan(&job.ID, &job.Kind, &job.ObjectID, &job.Payload, &job.Status,
		&job.Attempts, &job.MaxAttempts, &availableAt, &job.LeaseOwner, &leaseUntil,
		&job.LastError, &createdAt, &updatedAt); err != nil {
		if err == sql.ErrNoRows {
			return domain.WorkerJob{}, domain.ErrNotFound
		}
		return domain.WorkerJob{}, fmt.Errorf("scan worker job: %w", err)
	}
	var err error
	if job.AvailableAt, err = parseTime(availableAt); err != nil {
		return domain.WorkerJob{}, err
	}
	if job.LeaseUntil, err = parseOptionalTime(leaseUntil); err != nil {
		return domain.WorkerJob{}, err
	}
	if job.CreatedAt, err = parseTime(createdAt); err != nil {
		return domain.WorkerJob{}, err
	}
	if job.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return domain.WorkerJob{}, err
	}
	return job, nil
}
