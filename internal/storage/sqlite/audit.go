package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
)

func (t *transaction) CreateAudit(ctx context.Context, value domain.AuditEvent) error {
	metadata, err := json.Marshal(value.Metadata)
	if err != nil {
		return fmt.Errorf("marshal audit metadata: %w", err)
	}
	_, err = t.tx.ExecContext(ctx, `
		INSERT INTO audit_events(
			actor_id, organization_id, object_type, object_id, action, result,
			request_id, metadata_json, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		value.ActorID, value.OrganizationID, value.ObjectType, value.ObjectID, value.Action,
		value.Result, value.RequestID, string(metadata), timeText(value.CreatedAt))
	return translateWriteError("create audit event", err)
}

func (s *Store) ListAudit(ctx context.Context, filter repository.AuditFilter) ([]domain.AuditEvent, int, error) {
	limit := filter.Limit
	if limit < 1 || limit > 100 {
		limit = 25
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	conditions := []string{"organization_id = ?"}
	args := []any{filter.OrganizationID}
	if strings.TrimSpace(filter.ObjectType) != "" {
		conditions = append(conditions, "object_type = ?")
		args = append(args, filter.ObjectType)
	}
	if strings.TrimSpace(filter.ObjectID) != "" {
		conditions = append(conditions, "object_id = ?")
		args = append(args, filter.ObjectID)
	}
	where := strings.Join(conditions, " AND ")
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM audit_events WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count audit events: %w", err)
	}
	queryArgs := append(append([]any{}, args...), limit, filter.Offset)
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, actor_id, organization_id, object_type, object_id, action, result,
		       request_id, metadata_json, created_at
		FROM audit_events WHERE `+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list audit events: %w", err)
	}
	defer rows.Close()
	values := make([]domain.AuditEvent, 0, limit)
	for rows.Next() {
		value, scanErr := scanAudit(rows)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		values = append(values, value)
	}
	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate audit events: %w", err)
	}
	return values, total, nil
}

func scanAudit(row scanner) (domain.AuditEvent, error) {
	var value domain.AuditEvent
	var metadata, createdAt string
	if err := row.Scan(&value.ID, &value.ActorID, &value.OrganizationID, &value.ObjectType,
		&value.ObjectID, &value.Action, &value.Result, &value.RequestID, &metadata, &createdAt); err != nil {
		if err == sql.ErrNoRows {
			return domain.AuditEvent{}, domain.ErrNotFound
		}
		return domain.AuditEvent{}, fmt.Errorf("scan audit event: %w", err)
	}
	if err := json.Unmarshal([]byte(metadata), &value.Metadata); err != nil {
		return domain.AuditEvent{}, fmt.Errorf("decode audit metadata: %w", err)
	}
	var err error
	if value.CreatedAt, err = parseTime(createdAt); err != nil {
		return domain.AuditEvent{}, err
	}
	return value, nil
}
