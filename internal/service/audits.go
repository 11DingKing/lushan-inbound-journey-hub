package service

import (
	"context"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
)

type AuditService struct {
	store repository.Store
}

func NewAuditService(store repository.Store) *AuditService {
	return &AuditService{store: store}
}

func (s *AuditService) List(ctx context.Context, actor domain.User, filter repository.AuditFilter) ([]domain.AuditEvent, int, error) {
	filter.OrganizationID = actor.Organization.ID
	return s.store.ListAudit(ctx, filter)
}
