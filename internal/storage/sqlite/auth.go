package sqlite

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
)

func (s *Store) CreateOrganization(ctx context.Context, value domain.Organization) error {
	if err := value.Validate(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO organizations(id, name, kind, time_zone, enabled, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)`,
		value.ID, value.Name, value.Kind, value.TimeZone, value.Enabled,
		timeText(value.CreatedAt), timeText(value.UpdatedAt))
	return translateWriteError("create organization", err)
}

func (s *Store) CreateUser(ctx context.Context, value domain.User) error {
	if err := value.Validate(); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO users(id, organization_id, email, password_hash, display_name, role, active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		value.ID, value.Organization.ID, strings.ToLower(value.Email), value.PasswordHash,
		value.DisplayName, value.Role, value.Active, timeText(value.CreatedAt), timeText(value.UpdatedAt))
	return translateWriteError("create user", err)
}

func (s *Store) FindUserByEmail(ctx context.Context, email string) (domain.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, userSelect+` WHERE u.email = ? COLLATE NOCASE`, strings.TrimSpace(email)))
}

func (s *Store) FindUserByID(ctx context.Context, id string) (domain.User, error) {
	return scanUser(s.db.QueryRowContext(ctx, userSelect+` WHERE u.id = ?`, id))
}

const userSelect = `
	SELECT u.id, u.email, u.password_hash, u.display_name, u.role, u.active, u.created_at, u.updated_at,
	       o.id, o.name, o.kind, o.time_zone, o.enabled, o.created_at, o.updated_at
	FROM users u JOIN organizations o ON o.id = u.organization_id`

type scanner interface {
	Scan(dest ...any) error
}

func scanUser(row scanner) (domain.User, error) {
	var user domain.User
	var userCreated, userUpdated, orgCreated, orgUpdated string
	err := row.Scan(
		&user.ID, &user.Email, &user.PasswordHash, &user.DisplayName, &user.Role, &user.Active, &userCreated, &userUpdated,
		&user.Organization.ID, &user.Organization.Name, &user.Organization.Kind, &user.Organization.TimeZone,
		&user.Organization.Enabled, &orgCreated, &orgUpdated,
	)
	if err != nil {
		if err == sql.ErrNoRows {
			return domain.User{}, domain.ErrNotFound
		}
		return domain.User{}, fmt.Errorf("scan user: %w", err)
	}
	var parseErr error
	if user.CreatedAt, parseErr = parseTime(userCreated); parseErr != nil {
		return domain.User{}, parseErr
	}
	if user.UpdatedAt, parseErr = parseTime(userUpdated); parseErr != nil {
		return domain.User{}, parseErr
	}
	if user.Organization.CreatedAt, parseErr = parseTime(orgCreated); parseErr != nil {
		return domain.User{}, parseErr
	}
	if user.Organization.UpdatedAt, parseErr = parseTime(orgUpdated); parseErr != nil {
		return domain.User{}, parseErr
	}
	return user, nil
}

func (s *Store) CreateSession(ctx context.Context, value domain.Session) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO sessions(token_hash, user_id, expires_at, revoked_at, created_at)
		VALUES (?, ?, ?, ?, ?)`,
		value.TokenHash, value.User.ID, timeText(value.ExpiresAt), optionalTimeText(value.RevokedAt), timeText(value.CreatedAt))
	return translateWriteError("create session", err)
}

func (s *Store) FindSession(ctx context.Context, tokenHash string) (domain.Session, error) {
	var session domain.Session
	var expiresAt, createdAt string
	var revokedAt sql.NullString
	row := s.db.QueryRowContext(ctx, `
		SELECT s.token_hash, s.expires_at, s.revoked_at, s.created_at,
		       u.id, u.email, u.password_hash, u.display_name, u.role, u.active, u.created_at, u.updated_at,
		       o.id, o.name, o.kind, o.time_zone, o.enabled, o.created_at, o.updated_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		JOIN organizations o ON o.id = u.organization_id
		WHERE s.token_hash = ?`, tokenHash)
	var userCreated, userUpdated, orgCreated, orgUpdated string
	if err := row.Scan(
		&session.TokenHash, &expiresAt, &revokedAt, &createdAt,
		&session.User.ID, &session.User.Email, &session.User.PasswordHash, &session.User.DisplayName,
		&session.User.Role, &session.User.Active, &userCreated, &userUpdated,
		&session.User.Organization.ID, &session.User.Organization.Name, &session.User.Organization.Kind,
		&session.User.Organization.TimeZone, &session.User.Organization.Enabled, &orgCreated, &orgUpdated,
	); err != nil {
		if err == sql.ErrNoRows {
			return domain.Session{}, domain.ErrNotFound
		}
		return domain.Session{}, fmt.Errorf("find session: %w", err)
	}
	var err error
	if session.ExpiresAt, err = parseTime(expiresAt); err != nil {
		return domain.Session{}, err
	}
	if session.CreatedAt, err = parseTime(createdAt); err != nil {
		return domain.Session{}, err
	}
	if session.RevokedAt, err = parseOptionalTime(revokedAt); err != nil {
		return domain.Session{}, err
	}
	if session.User.CreatedAt, err = parseTime(userCreated); err != nil {
		return domain.Session{}, err
	}
	if session.User.UpdatedAt, err = parseTime(userUpdated); err != nil {
		return domain.Session{}, err
	}
	if session.User.Organization.CreatedAt, err = parseTime(orgCreated); err != nil {
		return domain.Session{}, err
	}
	if session.User.Organization.UpdatedAt, err = parseTime(orgUpdated); err != nil {
		return domain.Session{}, err
	}
	return session, nil
}

func (s *Store) RevokeSession(ctx context.Context, tokenHash string, now time.Time) error {
	result, err := s.db.ExecContext(ctx, `
		UPDATE sessions SET revoked_at = ? WHERE token_hash = ? AND revoked_at IS NULL`,
		timeText(now), tokenHash)
	if err != nil {
		return fmt.Errorf("revoke session: %w", err)
	}
	return rowsAffectedExactlyOne(result, "revoke session")
}

func (s *Store) DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error) {
	cutoff := timeText(now)
	result, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE expires_at < ? OR revoked_at IS NOT NULL`, cutoff)
	if err != nil {
		return 0, fmt.Errorf("delete sessions before %s: %w", cutoff, err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return 0, fmt.Errorf("expired session count: %w", err)
	}
	return count, nil
}
