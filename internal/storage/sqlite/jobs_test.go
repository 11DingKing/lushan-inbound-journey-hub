package sqlite

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
)

func TestJobLeaseCompletionAndOwnership(t *testing.T) {
	store, clock := newTestStore(t)
	job := testJob("job_complete", clock.Now())
	createJob(t, store, job)
	leased, err := store.LeaseJobs(context.Background(), "worker-a", clock.Now(), time.Minute, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(leased) != 1 {
		t.Fatalf("expected one leased job, got %d", len(leased))
	}
	if leased[0].Status != domain.JobLeased || leased[0].Attempts != 1 || leased[0].LeaseOwner != "worker-a" {
		t.Fatalf("unexpected lease: %+v", leased[0])
	}
	if err = store.CompleteJob(context.Background(), job.ID, "worker-b", clock.Now()); !errors.Is(err, domain.ErrVersionConflict) {
		t.Fatalf("expected wrong owner conflict, got %v", err)
	}
	if err = store.CompleteJob(context.Background(), job.ID, "worker-a", clock.Now()); err != nil {
		t.Fatalf("complete job: %v", err)
	}
	var status domain.JobStatus
	if err = store.db.QueryRow(`SELECT status FROM worker_jobs WHERE id = ?`, job.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != domain.JobCompleted {
		t.Fatalf("expected completed, got %s", status)
	}
}

func TestLeaseJobsHonorsAvailabilityAndBatchLimit(t *testing.T) {
	store, clock := newTestStore(t)
	for index := 0; index < 4; index++ {
		job := testJob(string(rune('a'+index)), clock.Now())
		job.ID = "job_limit_" + job.ID
		job.ObjectID = "object_" + job.ID
		if index == 3 {
			job.AvailableAt = clock.Now().Add(time.Hour)
		}
		createJob(t, store, job)
	}
	leased, err := store.LeaseJobs(context.Background(), "worker", clock.Now(), time.Minute, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(leased) != 2 {
		t.Fatalf("expected batch of two, got %d", len(leased))
	}
	second, err := store.LeaseJobs(context.Background(), "worker", clock.Now(), time.Minute, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 1 {
		t.Fatalf("expected one remaining available job, got %d", len(second))
	}
}

func TestFailJobSchedulesRetryThenMarksDead(t *testing.T) {
	store, clock := newTestStore(t)
	job := testJob("job_retry", clock.Now())
	job.MaxAttempts = 2
	createJob(t, store, job)
	leased, err := store.LeaseJobs(context.Background(), "worker", clock.Now(), time.Minute, 1)
	if err != nil || len(leased) != 1 {
		t.Fatalf("first lease: jobs=%d err=%v", len(leased), err)
	}
	next := clock.Now().Add(10 * time.Second)
	status, err := store.FailJob(context.Background(), job.ID, "worker", "temporary", clock.Now(), next, false)
	if err != nil || status != domain.JobPending {
		t.Fatalf("expected pending retry, status=%s err=%v", status, err)
	}
	leased, err = store.LeaseJobs(context.Background(), "worker", clock.Now(), time.Minute, 1)
	if err != nil || len(leased) != 0 {
		t.Fatalf("job leased before retry: jobs=%d err=%v", len(leased), err)
	}
	clock.Set(next)
	leased, err = store.LeaseJobs(context.Background(), "worker", clock.Now(), time.Minute, 1)
	if err != nil || len(leased) != 1 || leased[0].Attempts != 2 {
		t.Fatalf("second lease: %+v err=%v", leased, err)
	}
	status, err = store.FailJob(context.Background(), job.ID, "worker", "again", clock.Now(), clock.Now(), false)
	if err != nil || status != domain.JobDead {
		t.Fatalf("expected dead, status=%s err=%v", status, err)
	}
}

func TestPermanentFailureMarksJobDeadImmediately(t *testing.T) {
	store, clock := newTestStore(t)
	job := testJob("job_permanent", clock.Now())
	job.MaxAttempts = 8
	createJob(t, store, job)
	_, err := store.LeaseJobs(context.Background(), "worker", clock.Now(), time.Minute, 1)
	if err != nil {
		t.Fatal(err)
	}
	status, err := store.FailJob(context.Background(), job.ID, "worker", "unsupported payload", clock.Now(), clock.Now(), true)
	if err != nil || status != domain.JobDead {
		t.Fatalf("expected immediate dead status, status=%s err=%v", status, err)
	}
}

func TestRecoverExpiredJobsRestoresPendingAndExhaustedJobs(t *testing.T) {
	store, clock := newTestStore(t)
	first := testJob("job_recover", clock.Now())
	first.MaxAttempts = 3
	second := testJob("job_exhausted", clock.Now())
	second.MaxAttempts = 1
	createJob(t, store, first)
	createJob(t, store, second)
	leased, err := store.LeaseJobs(context.Background(), "worker-old", clock.Now(), time.Minute, 10)
	if err != nil || len(leased) != 2 {
		t.Fatalf("lease jobs: jobs=%d err=%v", len(leased), err)
	}
	clock.Advance(2 * time.Minute)
	count, err := store.RecoverExpiredJobs(context.Background(), clock.Now())
	if err != nil || count != 2 {
		t.Fatalf("recover jobs: count=%d err=%v", count, err)
	}
	statuses := map[string]domain.JobStatus{}
	rows, err := store.db.Query(`SELECT id, status FROM worker_jobs`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var status domain.JobStatus
		if err = rows.Scan(&id, &status); err != nil {
			t.Fatal(err)
		}
		statuses[id] = status
	}
	if statuses[first.ID] != domain.JobPending {
		t.Fatalf("expected recoverable job pending, got %s", statuses[first.ID])
	}
	if statuses[second.ID] != domain.JobDead {
		t.Fatalf("expected exhausted job dead, got %s", statuses[second.ID])
	}
}

func TestAuditPaginationPreservesMetadataAndOrganizationIsolation(t *testing.T) {
	store, clock := newTestStore(t)
	organization, user := seedIdentity(t, store, clock.Now())
	other := testOrganization("org_audit_other", domain.OrganizationPromotion, clock.Now())
	if err := store.CreateOrganization(context.Background(), other); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 4; index++ {
		organizationID := organization.ID
		if index == 3 {
			organizationID = other.ID
		}
		event := domain.AuditEvent{ActorID: user.ID, OrganizationID: organizationID, ObjectType: "traveler_case",
			ObjectID: "case-audit", Action: "event", Result: "success", RequestID: "request",
			Metadata: map[string]string{"index": string(rune('0' + index))}, CreatedAt: clock.Now().Add(time.Duration(index) * time.Second)}
		if err := store.RunInTransaction(context.Background(), func(tx repository.Tx) error {
			return tx.CreateAudit(context.Background(), event)
		}); err != nil {
			t.Fatal(err)
		}
	}
	values, total, err := store.ListAudit(context.Background(), repository.AuditFilter{
		OrganizationID: organization.ID, ObjectType: "traveler_case", ObjectID: "case-audit", Limit: 2,
	})
	if err != nil {
		t.Fatal(err)
	}
	if total != 3 || len(values) != 2 {
		t.Fatalf("expected total 3 and page 2, got total=%d page=%d", total, len(values))
	}
	if values[0].Metadata["index"] != "2" || values[1].Metadata["index"] != "1" {
		t.Fatalf("unexpected descending metadata: %+v", values)
	}
}

func TestIdempotencyRecordRoundTripCopiesBinaryResponse(t *testing.T) {
	store, clock := newTestStore(t)
	record := domain.IdempotencyRecord{SubjectID: "subject", Method: "POST", Path: "/v1/cases", Key: "key",
		RequestHash: "hash", ResponseStatus: 201, ResponseBody: []byte(`{"id":"case"}`),
		CreatedAt: clock.Now(), ExpiresAt: clock.Now().Add(time.Hour)}
	if err := store.RunInTransaction(context.Background(), func(tx repository.Tx) error {
		return tx.CreateIdempotency(context.Background(), record)
	}); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.FindIdempotency(context.Background(), record.SubjectID, record.Method, record.Path, record.Key)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.RequestHash != record.RequestHash || string(loaded.ResponseBody) != string(record.ResponseBody) {
		t.Fatalf("unexpected record: %+v", loaded)
	}
	loaded.ResponseBody[0] = 'x'
	again, err := store.FindIdempotency(context.Background(), record.SubjectID, record.Method, record.Path, record.Key)
	if err != nil {
		t.Fatal(err)
	}
	if string(again.ResponseBody) != string(record.ResponseBody) {
		t.Fatalf("stored response was mutated: %s", again.ResponseBody)
	}
}

func testJob(id string, now time.Time) domain.WorkerJob {
	return domain.WorkerJob{ID: id, Kind: "test", ObjectID: "object_" + id, Payload: `{}`,
		Status: domain.JobPending, MaxAttempts: 3, AvailableAt: now, CreatedAt: now, UpdatedAt: now}
}

func createJob(t *testing.T, store *Store, job domain.WorkerJob) {
	t.Helper()
	if err := store.RunInTransaction(context.Background(), func(tx repository.Tx) error {
		return tx.CreateJob(context.Background(), job)
	}); err != nil {
		t.Fatalf("create job %s: %v", job.ID, err)
	}
}
