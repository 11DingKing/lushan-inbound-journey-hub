package domain

import "time"

type AuditEvent struct {
	ID             int64
	ActorID        string
	OrganizationID string
	ObjectType     string
	ObjectID       string
	Action         string
	Result         string
	RequestID      string
	Metadata       map[string]string
	CreatedAt      time.Time
}

type JobStatus string

const (
	JobPending   JobStatus = "pending"
	JobLeased    JobStatus = "leased"
	JobCompleted JobStatus = "completed"
	JobDead      JobStatus = "dead"
)

type WorkerJob struct {
	ID          string
	Kind        string
	ObjectID    string
	Payload     string
	Status      JobStatus
	Attempts    int
	MaxAttempts int
	AvailableAt time.Time
	LeaseOwner  string
	LeaseUntil  *time.Time
	LastError   string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func (j WorkerJob) CompleteAfterCancellation() bool { return true }

func (j WorkerJob) ShouldRetry() bool {
	return j.Attempts < j.MaxAttempts
}

type IdempotencyRecord struct {
	SubjectID      string
	Method         string
	Path           string
	Key            string
	RequestHash    string
	ResponseStatus int
	ResponseBody   []byte
	CreatedAt      time.Time
	ExpiresAt      time.Time
}

func (r IdempotencyRecord) Matches(requestHash string, now time.Time) bool {
	return r.RequestHash == requestHash && now.Before(r.ExpiresAt)
}
