package sqlite

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
)

func (t *transaction) CreateSegment(ctx context.Context, value domain.ItinerarySegment) error {
	if err := value.Validate(); err != nil {
		return err
	}
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO itinerary_segments(
			id, case_id, service_point_id, kind, status, starts_at, ends_at, capacity,
			external_ref, version, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		value.ID, value.CaseID, value.ServicePointID, value.Kind, value.Status,
		timeText(value.StartsAt), timeText(value.EndsAt), value.Capacity, value.ExternalRef,
		value.Version, timeText(value.CreatedAt), timeText(value.UpdatedAt))
	return translateWriteError("create itinerary segment", err)
}

func (t *transaction) UpdateSegment(ctx context.Context, value domain.ItinerarySegment, expectedVersion int64) error {
	result, err := t.tx.ExecContext(ctx, `
		UPDATE itinerary_segments SET service_point_id = ?, status = ?, starts_at = ?, ends_at = ?,
			capacity = ?, external_ref = ?, version = ?, updated_at = ?
		WHERE id = ? AND version = ?`,
		value.ServicePointID, value.Status, timeText(value.StartsAt), timeText(value.EndsAt),
		value.Capacity, value.ExternalRef, value.Version, timeText(value.UpdatedAt), value.ID, expectedVersion)
	if err != nil {
		return translateWriteError("update itinerary segment", err)
	}
	return rowsAffectedExactlyOne(result, "update itinerary segment")
}

func (s *Store) ListSegments(ctx context.Context, caseID string) ([]domain.ItinerarySegment, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, case_id, service_point_id, kind, status, starts_at, ends_at, capacity,
		       external_ref, version, created_at, updated_at
		FROM itinerary_segments WHERE case_id = ? ORDER BY starts_at, id`, caseID)
	if err != nil {
		return nil, fmt.Errorf("list itinerary segments: %w", err)
	}
	defer rows.Close()
	values := make([]domain.ItinerarySegment, 0)
	for rows.Next() {
		var value domain.ItinerarySegment
		var point sql.NullString
		var startsAt, endsAt, createdAt, updatedAt string
		if err = rows.Scan(&value.ID, &value.CaseID, &point, &value.Kind, &value.Status,
			&startsAt, &endsAt, &value.Capacity, &value.ExternalRef, &value.Version, &createdAt, &updatedAt); err != nil {
			return nil, fmt.Errorf("scan itinerary segment: %w", err)
		}
		if point.Valid {
			value.ServicePointID = &point.String
		}
		if value.StartsAt, err = parseTime(startsAt); err != nil {
			return nil, err
		}
		if value.EndsAt, err = parseTime(endsAt); err != nil {
			return nil, err
		}
		if value.CreatedAt, err = parseTime(createdAt); err != nil {
			return nil, err
		}
		if value.UpdatedAt, err = parseTime(updatedAt); err != nil {
			return nil, err
		}
		values = append(values, value)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate itinerary segments: %w", err)
	}
	return values, nil
}

func (t *transaction) CreateRequest(ctx context.Context, value domain.ServiceRequest) error {
	if err := value.ValidateNew(); err != nil {
		return err
	}
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO service_requests(
			id, case_id, kind, status, channel, external_reference, assigned_organization_id,
			due_at, resolved_at, version, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		value.ID, value.CaseID, value.Kind, value.Status, value.Channel, value.ExternalReference,
		value.AssignedOrganization, timeText(value.DueAt), optionalTimeText(value.ResolvedAt),
		value.Version, timeText(value.CreatedAt), timeText(value.UpdatedAt))
	return translateWriteError("create service request", err)
}

func (t *transaction) UpdateRequest(ctx context.Context, value domain.ServiceRequest, expectedVersion int64) error {
	result, err := t.tx.ExecContext(ctx, `
		UPDATE service_requests SET status = ?, assigned_organization_id = ?, due_at = ?, resolved_at = ?,
			version = ?, updated_at = ? WHERE id = ? AND version = ?`,
		value.Status, value.AssignedOrganization, timeText(value.DueAt), optionalTimeText(value.ResolvedAt),
		value.Version, timeText(value.UpdatedAt), value.ID, expectedVersion)
	if err != nil {
		return translateWriteError("update service request", err)
	}
	return rowsAffectedExactlyOne(result, "update service request")
}

func (s *Store) ListRequests(ctx context.Context, caseID string) ([]domain.ServiceRequest, error) {
	rows, err := s.db.QueryContext(ctx, requestSelect+` WHERE case_id = ? ORDER BY created_at, id`, caseID)
	if err != nil {
		return nil, fmt.Errorf("list service requests: %w", err)
	}
	defer rows.Close()
	values := make([]domain.ServiceRequest, 0)
	for rows.Next() {
		value, scanErr := scanRequest(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		values = append(values, value)
	}
	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate service requests: %w", err)
	}
	return values, nil
}

func (s *Store) FindRequestByExternalRef(ctx context.Context, caseID, channel, externalReference string) (domain.ServiceRequest, error) {
	return scanRequest(s.db.QueryRowContext(ctx, requestSelect+` WHERE case_id = ? AND channel = ? AND external_reference = ?`,
		caseID, channel, externalReference))
}

func (s *Store) GetRequest(ctx context.Context, id string) (domain.ServiceRequest, error) {
	return scanRequest(s.db.QueryRowContext(ctx, requestSelect+` WHERE id = ?`, id))
}

const requestSelect = `
	SELECT id, case_id, kind, status, channel, external_reference, assigned_organization_id,
	       due_at, resolved_at, version, created_at, updated_at
	FROM service_requests`

func scanRequest(row scanner) (domain.ServiceRequest, error) {
	var value domain.ServiceRequest
	var assigned sql.NullString
	var dueAt, createdAt, updatedAt string
	var resolvedAt sql.NullString
	if err := row.Scan(&value.ID, &value.CaseID, &value.Kind, &value.Status, &value.Channel,
		&value.ExternalReference, &assigned, &dueAt, &resolvedAt, &value.Version, &createdAt, &updatedAt); err != nil {
		if err == sql.ErrNoRows {
			return domain.ServiceRequest{}, domain.ErrNotFound
		}
		return domain.ServiceRequest{}, fmt.Errorf("scan service request: %w", err)
	}
	if assigned.Valid {
		value.AssignedOrganization = &assigned.String
	}
	var err error
	if value.DueAt, err = parseTime(dueAt); err != nil {
		return domain.ServiceRequest{}, err
	}
	if value.ResolvedAt, err = parseOptionalTime(resolvedAt); err != nil {
		return domain.ServiceRequest{}, err
	}
	if value.CreatedAt, err = parseTime(createdAt); err != nil {
		return domain.ServiceRequest{}, err
	}
	if value.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return domain.ServiceRequest{}, err
	}
	return value, nil
}

func (t *transaction) CreateHandoff(ctx context.Context, value domain.CaseHandoff) error {
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO case_handoffs(
			id, case_id, from_organization_id, to_organization_id, requested_by,
			accepted_by, status, expires_at, version, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		value.ID, value.CaseID, value.FromOrganization, value.ToOrganization, value.RequestedBy,
		value.AcceptedBy, value.Status, timeText(value.ExpiresAt), value.Version,
		timeText(value.CreatedAt), timeText(value.UpdatedAt))
	return translateWriteError("create case handoff", err)
}

func (t *transaction) UpdateHandoff(ctx context.Context, value domain.CaseHandoff, expectedVersion int64) error {
	result, err := t.tx.ExecContext(ctx, `
		UPDATE case_handoffs SET accepted_by = ?, status = ?, version = ?, updated_at = ?
		WHERE id = ? AND version = ?`,
		value.AcceptedBy, value.Status, value.Version, timeText(value.UpdatedAt), value.ID, expectedVersion)
	if err != nil {
		return translateWriteError("update case handoff", err)
	}
	return rowsAffectedExactlyOne(result, "update case handoff")
}

func (s *Store) GetHandoff(ctx context.Context, id string) (domain.CaseHandoff, error) {
	return scanHandoff(s.db.QueryRowContext(ctx, handoffSelect+` WHERE id = ?`, id))
}

func (t *transaction) GetHandoff(ctx context.Context, id string) (domain.CaseHandoff, error) {
	return scanHandoff(t.tx.QueryRowContext(ctx, handoffSelect+` WHERE id = ?`, id))
}

const handoffSelect = `
	SELECT id, case_id, from_organization_id, to_organization_id, requested_by, accepted_by,
	       status, expires_at, version, created_at, updated_at
	FROM case_handoffs`

func scanHandoff(row scanner) (domain.CaseHandoff, error) {
	var value domain.CaseHandoff
	var acceptedBy sql.NullString
	var expiresAt, createdAt, updatedAt string
	if err := row.Scan(&value.ID, &value.CaseID, &value.FromOrganization, &value.ToOrganization,
		&value.RequestedBy, &acceptedBy, &value.Status, &expiresAt, &value.Version, &createdAt, &updatedAt); err != nil {
		if err == sql.ErrNoRows {
			return domain.CaseHandoff{}, domain.ErrNotFound
		}
		return domain.CaseHandoff{}, fmt.Errorf("scan case handoff: %w", err)
	}
	if acceptedBy.Valid {
		value.AcceptedBy = &acceptedBy.String
	}
	var err error
	if value.ExpiresAt, err = parseTime(expiresAt); err != nil {
		return domain.CaseHandoff{}, err
	}
	if value.CreatedAt, err = parseTime(createdAt); err != nil {
		return domain.CaseHandoff{}, err
	}
	if value.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return domain.CaseHandoff{}, err
	}
	return value, nil
}
