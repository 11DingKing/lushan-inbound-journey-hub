package worker_test

import (
	"context"
	"testing"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/worker"
)

func TestCancellationAfterHandlerReturnsReleasesJobForRetry(t *testing.T) {
	store, clock := newWorkerStore(t)
	createWorkerJob(t, store, workerJob("job_cancel_private", "cancel", clock.Now()))
	ctx, cancel := context.WithCancel(context.Background())
	runner := newRunner(store, clock)
	if err := runner.Register("cancel", worker.HandlerFunc(func(context.Context, domain.WorkerJob) error { cancel(); return nil })); err != nil { t.Fatal(err) }
	if err := runner.RunOnce(ctx); err == nil { t.Fatal("expected cancellation to be reported") }
	clock.Advance(time.Second)
	jobs, err := store.LeaseJobs(context.Background(), "test-worker", clock.Now(), 1, 1)
	if err != nil { t.Fatal(err) }
	if len(jobs) != 1 { t.Fatalf("cancelled handler left no retryable job: %+v", jobs) }
}
