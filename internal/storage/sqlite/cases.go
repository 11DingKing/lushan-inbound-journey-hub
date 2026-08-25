package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
)

func (t *transaction) CreateCase(ctx context.Context, value domain.TravelerCase) error {
	if err := value.ValidateNew(); err != nil {
		return err
	}
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO traveler_cases(
			id, reference, origin_organization_id, owner_organization_id, traveler_name,
			passport_fingerprint, preferred_language, party_size, status, arrival_at,
			departure_at, contact_deadline, version, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		value.ID, value.Reference, value.OriginOrganization, value.OwnerOrganization, value.TravelerName,
		value.PassportFingerprint, value.PreferredLanguage, value.PartySize, value.Status,
		timeText(value.ArrivalAt), timeText(value.DepartureAt), timeText(value.ContactDeadline),
		value.Version, timeText(value.CreatedAt), timeText(value.UpdatedAt))
	return translateWriteError("create traveler case", err)
}

func (t *transaction) UpdateCase(ctx context.Context, value domain.TravelerCase, expectedVersion int64) error {
	result, err := t.tx.ExecContext(ctx, `
		UPDATE traveler_cases SET owner_organization_id = ?, traveler_name = ?, preferred_language = ?,
			party_size = ?, status = ?, arrival_at = ?, departure_at = ?, contact_deadline = ?,
			version = ?, updated_at = ?
		WHERE id = ? AND version = ?`,
		value.OwnerOrganization, value.TravelerName, value.PreferredLanguage, value.PartySize, value.Status,
		timeText(value.ArrivalAt), timeText(value.DepartureAt), timeText(value.ContactDeadline),
		value.Version, timeText(value.UpdatedAt), value.ID, expectedVersion)
	if err != nil {
		return translateWriteError("update traveler case", err)
	}
	return rowsAffectedExactlyOne(result, "update traveler case")
}

func (s *Store) GetCase(ctx context.Context, id string) (domain.TravelerCase, error) {
	return scanCase(s.db.QueryRowContext(ctx, caseSelect+` WHERE id = ?`, id))
}

func (t *transaction) GetCase(ctx context.Context, id string) (domain.TravelerCase, error) {
	return scanCase(t.tx.QueryRowContext(ctx, caseSelect+` WHERE id = ?`, id))
}

const caseSelect = `
	SELECT id, reference, origin_organization_id, owner_organization_id, traveler_name,
	       passport_fingerprint, preferred_language, party_size, status, arrival_at,
	       departure_at, contact_deadline, version, created_at, updated_at
	FROM traveler_cases`

func scanCase(row scanner) (domain.TravelerCase, error) {
	var value domain.TravelerCase
	var arrivalAt, departureAt, contactDeadline, createdAt, updatedAt string
	if err := row.Scan(
		&value.ID, &value.Reference, &value.OriginOrganization, &value.OwnerOrganization,
		&value.TravelerName, &value.PassportFingerprint, &value.PreferredLanguage, &value.PartySize,
		&value.Status, &arrivalAt, &departureAt, &contactDeadline, &value.Version, &createdAt, &updatedAt,
	); err != nil {
		if err == sql.ErrNoRows {
			return domain.TravelerCase{}, domain.ErrNotFound
		}
		return domain.TravelerCase{}, fmt.Errorf("scan traveler case: %w", err)
	}
	var err error
	if value.ArrivalAt, err = parseTime(arrivalAt); err != nil {
		return domain.TravelerCase{}, err
	}
	if value.DepartureAt, err = parseTime(departureAt); err != nil {
		return domain.TravelerCase{}, err
	}
	if value.ContactDeadline, err = parseTime(contactDeadline); err != nil {
		return domain.TravelerCase{}, err
	}
	if value.CreatedAt, err = parseTime(createdAt); err != nil {
		return domain.TravelerCase{}, err
	}
	if value.UpdatedAt, err = parseTime(updatedAt); err != nil {
		return domain.TravelerCase{}, err
	}
	return value, nil
}

func (s *Store) ListCases(ctx context.Context, filter repository.CaseFilter) ([]domain.TravelerCase, int, error) {
	limit := filter.Limit
	if limit < 1 || limit > 100 {
		limit = 25
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	conditions := []string{"(origin_organization_id = ? OR owner_organization_id = ? OR EXISTS (SELECT 1 FROM consent_grants c WHERE c.case_id = traveler_cases.id AND c.organization_id = ? AND c.revoked_at IS NULL AND c.scope = 'emergency_contact' AND c.expires_at > ?))"}
	args := []any{filter.OrganizationID, filter.OrganizationID, filter.OrganizationID, timeText(s.clock.Now())}
	if filter.Status != nil {
		conditions = append(conditions, "status = ?")
		args = append(args, *filter.Status)
	}
	if strings.TrimSpace(filter.Language) != "" {
		conditions = append(conditions, "preferred_language = ?")
		args = append(args, filter.Language)
	}
	where := strings.Join(conditions, " AND ")
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM traveler_cases WHERE `+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count traveler cases: %w", err)
	}
	queryArgs := append(append([]any{}, args...), limit, filter.Offset)
	rows, err := s.db.QueryContext(ctx, caseSelect+` WHERE `+where+` ORDER BY updated_at DESC, id ASC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, 0, fmt.Errorf("list traveler cases: %w", err)
	}
	defer rows.Close()
	values := make([]domain.TravelerCase, 0, limit)
	for rows.Next() {
		value, scanErr := scanCase(rows)
		if scanErr != nil {
			return nil, 0, scanErr
		}
		values = append(values, value)
	}
	if err = rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("iterate traveler cases: %w", err)
	}
	return values, total, nil
}

func (t *transaction) CreateConsent(ctx context.Context, value domain.ConsentGrant) error {
	_, err := t.tx.ExecContext(ctx, `
		INSERT INTO consent_grants(id, case_id, organization_id, scope, granted_by, granted_at, expires_at, revoked_at, version)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		value.ID, value.CaseID, value.OrganizationID, value.Scope, value.GrantedBy,
		timeText(value.GrantedAt), timeText(value.ExpiresAt), optionalTimeText(value.RevokedAt), value.Version)
	return translateWriteError("create consent", err)
}

func (t *transaction) RevokeConsent(ctx context.Context, id string, expectedVersion int64, now time.Time) error {
	result, err := t.tx.ExecContext(ctx, `
		UPDATE consent_grants SET revoked_at = ?, version = version + 1
		WHERE id = ? AND version = ? AND revoked_at IS NULL`, timeText(now), id, expectedVersion)
	if err != nil {
		return fmt.Errorf("revoke consent: %w", err)
	}
	return rowsAffectedExactlyOne(result, "revoke consent")
}

func (s *Store) HasActiveConsent(ctx context.Context, caseID, organizationID string, scope domain.ConsentScope, now time.Time) (bool, error) {
	var count int
	if err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*) FROM consent_grants
		WHERE case_id = ? AND organization_id = ? AND scope = ? AND revoked_at IS NULL AND expires_at > ?`,
		caseID, organizationID, scope, timeText(now)).Scan(&count); err != nil {
		return false, fmt.Errorf("check active consent: %w", err)
	}
	return count > 0, nil
}
