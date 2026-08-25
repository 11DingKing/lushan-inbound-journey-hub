package service

import (
	"errors"
	"testing"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
)

func TestImmigrationOfficerCannotMutateOwnedTravelerCase(t *testing.T) {
	fixture := newServiceFixture(t)
	created := fixture.createCase(t, "private-role-boundary")
	actor := fixture.promoter
	actor.Role = domain.RoleImmigrationOfficer
	if err := fixture.cases.access.RequireCaseWrite(actor, created); !errors.Is(err, domain.ErrForbidden) { t.Fatalf("expected immigration officer write denial, got %v", err) }
}
