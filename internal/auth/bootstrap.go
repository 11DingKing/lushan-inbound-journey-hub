package auth

import (
	"context"
	"errors"
	"fmt"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
)

type BootstrapInput struct {
	OrganizationName string
	Email            string
	Password         string
}

func (s *Service) Bootstrap(ctx context.Context, input BootstrapInput) error {
	now := s.clock.Now()
	organization := domain.Organization{
		ID:        "org_lushan_reception",
		Name:      input.OrganizationName,
		Kind:      domain.OrganizationReception,
		TimeZone:  "Asia/Shanghai",
		Enabled:   true,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.store.CreateOrganization(ctx, organization); err != nil && !errors.Is(err, domain.ErrConflict) {
		return fmt.Errorf("bootstrap organization: %w", err)
	}
	passwordHash, err := s.HashPassword(input.Password)
	if err != nil {
		return err
	}
	user := domain.User{
		ID:           "usr_bootstrap_coordinator",
		Organization: organization,
		Email:        input.Email,
		PasswordHash: passwordHash,
		DisplayName:  "Inbound Duty Coordinator",
		Role:         domain.RoleReceptionCoordinator,
		Active:       true,
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	if err = s.store.CreateUser(ctx, user); err != nil && !errors.Is(err, domain.ErrConflict) {
		return fmt.Errorf("bootstrap user: %w", err)
	}
	return nil
}
