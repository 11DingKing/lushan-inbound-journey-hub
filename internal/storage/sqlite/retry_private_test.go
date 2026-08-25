package sqlite

import (
	"context"
	"testing"
	"time"
)

func TestRetryAfterSecondAttemptHonorsFutureBackoff(t *testing.T) {
	store, clock := newTestStore(t)
	job := testJob("job_private_backoff", clock.Now())
	job.MaxAttempts = 4
	createJob(t, store, job)
	leased, err := store.LeaseJobs(context.Background(), "worker", clock.Now(), time.Minute, 1)
	if err != nil || len(leased) != 1 { t.Fatalf("lease: %+v %v", leased, err) }
	next := clock.Now().Add(10 * time.Second)
	if _, err = store.FailJob(context.Background(), job.ID, "worker", "first", clock.Now(), next, false); err != nil { t.Fatal(err) }
	clock.Set(next)
	leased, err = store.LeaseJobs(context.Background(), "worker", clock.Now(), time.Minute, 1)
	if err != nil || len(leased) != 1 { t.Fatalf("second lease: %+v %v", leased, err) }
	later := clock.Now().Add(time.Minute)
	if _, err = store.FailJob(context.Background(), job.ID, "worker", "second", clock.Now(), later, false); err != nil { t.Fatal(err) }
	if leased, err = store.LeaseJobs(context.Background(), "worker", clock.Now(), time.Minute, 1); err != nil || len(leased) != 0 { t.Fatalf("second retry became available early: %+v %v", leased, err) }
}
