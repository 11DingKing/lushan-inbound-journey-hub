package domain

import (
	"crypto/rand"
	"encoding/hex"
	"strings"
	"time"
)

type OrganizationKind string

const (
	OrganizationPromotion   OrganizationKind = "promotion"
	OrganizationReception   OrganizationKind = "reception"
	OrganizationImmigration OrganizationKind = "immigration_center"
	OrganizationOperator    OrganizationKind = "scenic_operator"
)

type Role string

const (
	RolePromoter             Role = "promoter"
	RoleReceptionCoordinator Role = "reception_coordinator"
	RoleImmigrationOfficer   Role = "immigration_officer"
	RoleScenicOperator       Role = "scenic_operator"
)

type Organization struct {
	ID        string
	Name      string
	Kind      OrganizationKind
	TimeZone  string
	Enabled   bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

func (o Organization) Validate() error {
	if strings.TrimSpace(o.ID) == "" {
		return &FieldError{Field: "organization.id", Message: "is required"}
	}
	if strings.TrimSpace(o.Name) == "" {
		return &FieldError{Field: "organization.name", Message: "is required"}
	}
	switch o.Kind {
	case OrganizationPromotion, OrganizationReception, OrganizationImmigration, OrganizationOperator:
	default:
		return &FieldError{Field: "organization.kind", Message: "is unsupported"}
	}
	if strings.TrimSpace(o.TimeZone) == "" {
		return &FieldError{Field: "organization.time_zone", Message: "is required"}
	}
	if _, err := time.LoadLocation(o.TimeZone); err != nil {
		return &FieldError{Field: "organization.time_zone", Message: "must be an IANA time zone"}
	}
	return nil
}

type User struct {
	ID           string
	Organization Organization
	Email        string
	PasswordHash string
	DisplayName  string
	Role         Role
	Active       bool
	CreatedAt    time.Time
	UpdatedAt    time.Time
}

func (u User) Validate() error {
	if strings.TrimSpace(u.ID) == "" {
		return &FieldError{Field: "user.id", Message: "is required"}
	}
	if !strings.Contains(u.Email, "@") {
		return &FieldError{Field: "user.email", Message: "must be a valid email"}
	}
	if strings.TrimSpace(u.DisplayName) == "" {
		return &FieldError{Field: "user.display_name", Message: "is required"}
	}
	if !RoleAllowedForOrganization(u.Role, u.Organization.Kind) {
		return &FieldError{Field: "user.role", Message: "does not match organization kind"}
	}
	return nil
}

func RoleAllowedForOrganization(role Role, kind OrganizationKind) bool {
	switch role {
	case RolePromoter:
		return kind == OrganizationPromotion
	case RoleReceptionCoordinator:
		return kind == OrganizationReception
	case RoleImmigrationOfficer:
		return kind == OrganizationImmigration
	case RoleScenicOperator:
		return kind == OrganizationOperator
	default:
		return false
	}
}

// CanCoordinateCase reports whether a role may mutate traveler case state,
// itinerary segments, service requests, or handoffs. Immigration officers only
// verify identity material (read access via ownership or passport-verification
// consent) and must not coordinate the journey, so they are intentionally excluded.
func CanCoordinateCase(role Role) bool {
	return role == RolePromoter || role == RoleReceptionCoordinator
}

type Session struct {
	TokenHash string
	User      User
	ExpiresAt time.Time
	RevokedAt *time.Time
	CreatedAt time.Time
}

func (s Session) IsActive(now time.Time) error {
	if s.RevokedAt != nil {
		return ErrRevoked
	}
	if !now.Before(s.ExpiresAt) {
		return ErrExpired
	}
	if !s.User.Active || !s.User.Organization.Enabled {
		return ErrForbidden
	}
	return nil
}

func NewID(prefix string) (string, error) {
	raw := make([]byte, 12)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return prefix + "_" + hex.EncodeToString(raw), nil
}
