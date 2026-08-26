package repository

import (
	"context"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
)

type CaseFilter struct {
	OrganizationID string
	Status         *domain.CaseStatus
	Language       string
	Limit          int
	Offset         int
}

type AuditFilter struct {
	OrganizationID string
	ObjectType     string
	ObjectID       string
	Limit          int
	Offset         int
}

type Store interface {
	Health(ctx context.Context) error
	Close() error
	RunInTransaction(ctx context.Context, fn func(Tx) error) error
	CreateOrganization(ctx context.Context, organization domain.Organization) error
	CreateUser(ctx context.Context, user domain.User) error
	FindUserByEmail(ctx context.Context, email string) (domain.User, error)
	FindUserByID(ctx context.Context, id string) (domain.User, error)
	CreateSession(ctx context.Context, session domain.Session) error
	FindSession(ctx context.Context, tokenHash string) (domain.Session, error)
	RevokeSession(ctx context.Context, tokenHash string, now time.Time) error
	DeleteExpiredSessions(ctx context.Context, now time.Time) (int64, error)
	GetCase(ctx context.Context, id string) (domain.TravelerCase, error)
	ListCases(ctx context.Context, filter CaseFilter) ([]domain.TravelerCase, int, error)
	HasActiveConsent(ctx context.Context, caseID, organizationID string, scope domain.ConsentScope, now time.Time) (bool, error)
	GetHandoff(ctx context.Context, id string) (domain.CaseHandoff, error)
	ListSegments(ctx context.Context, caseID string) ([]domain.ItinerarySegment, error)
	ListRequests(ctx context.Context, caseID string) ([]domain.ServiceRequest, error)
	GetRequest(ctx context.Context, id string) (domain.ServiceRequest, error)
	FindRequestByExternalRef(ctx context.Context, caseID, channel, externalReference string) (domain.ServiceRequest, error)
	ListAudit(ctx context.Context, filter AuditFilter) ([]domain.AuditEvent, int, error)
	FindIdempotency(ctx context.Context, subjectID, method, path, key string) (domain.IdempotencyRecord, error)
	LeaseJobs(ctx context.Context, owner string, now time.Time, lease time.Duration, limit int) ([]domain.WorkerJob, error)
	CompleteJob(ctx context.Context, id, owner string, now time.Time) error
	FailJob(ctx context.Context, id, owner, message string, now, availableAt time.Time, permanent bool) (domain.JobStatus, error)
	RecoverExpiredJobs(ctx context.Context, now time.Time) (int64, error)
}

type Tx interface {
	CreateCase(ctx context.Context, value domain.TravelerCase) error
	UpdateCase(ctx context.Context, value domain.TravelerCase, expectedVersion int64) error
	GetCase(ctx context.Context, id string) (domain.TravelerCase, error)
	CreateConsent(ctx context.Context, value domain.ConsentGrant) error
	RevokeConsent(ctx context.Context, id string, expectedVersion int64, now time.Time) error
	CreateSegment(ctx context.Context, value domain.ItinerarySegment) error
	UpdateSegment(ctx context.Context, value domain.ItinerarySegment, expectedVersion int64) error
	CreateRequest(ctx context.Context, value domain.ServiceRequest) error
	UpdateRequest(ctx context.Context, value domain.ServiceRequest, expectedVersion int64) error
	CreateHandoff(ctx context.Context, value domain.CaseHandoff) error
	UpdateHandoff(ctx context.Context, value domain.CaseHandoff, expectedVersion int64) error
	GetHandoff(ctx context.Context, id string) (domain.CaseHandoff, error)
	CreateJob(ctx context.Context, value domain.WorkerJob) error
	CreateAudit(ctx context.Context, value domain.AuditEvent) error
	CreateIdempotency(ctx context.Context, value domain.IdempotencyRecord) error
}
