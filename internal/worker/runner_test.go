package worker_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/storage/sqlite"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/timeutil"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/worker"
)

func TestRunOnceLeasesInvokesAndCompletesJob(t *testing.T) {
	store, clock := newWorkerStore(t)
	createWorkerJob(t, store, workerJob("job-success", "notify", clock.Now()))
	var calls atomic.Int32
	runner := newRunner(store, clock)
	if err := runner.Register("notify", worker.HandlerFunc(func(ctx context.Context, job domain.WorkerJob) error {
		if ctx.Err() != nil {
			t.Fatalf("handler received cancelled context: %v", ctx.Err())
		}
		if job.ID != "job-success" || job.Attempts != 1 || job.LeaseOwner != "test-worker" {
			t.Fatalf("unexpected leased job: %+v", job)
		}
		calls.Add(1)
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	if err := runner.RunOnce(context.Background()); err != nil {
		t.Fatalf("run once: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected one handler call, got %d", calls.Load())
	}
	if err := runner.RunOnce(context.Background()); err != nil {
		t.Fatalf("second run once: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("completed job was delivered twice: %d", calls.Load())
	}
}

func TestRunOnceSchedulesRetryWithExponentialBackoff(t *testing.T) {
	store, clock := newWorkerStore(t)
	job := workerJob("job-retry", "retry", clock.Now())
	job.MaxAttempts = 3
	createWorkerJob(t, store, job)
	var calls atomic.Int32
	runner := newRunner(store, clock)
	if err := runner.Register("retry", worker.HandlerFunc(func(context.Context, domain.WorkerJob) error {
		attempt := calls.Add(1)
		if attempt == 1 {
			return &domain.RetryableError{Operation: "notify visitor", Cause: errors.New("temporary gateway failure")}
		}
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	if err := runner.RunOnce(context.Background()); err == nil {
		t.Fatal("expected first handler failure surfaced")
	}
	if calls.Load() != 1 {
		t.Fatalf("expected first call, got %d", calls.Load())
	}
	if err := runner.RunOnce(context.Background()); err != nil {
		t.Fatalf("job should be unavailable during backoff: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("job retried before backoff: %d", calls.Load())
	}
	clock.Advance(time.Second)
	if err := runner.RunOnce(context.Background()); err != nil {
		t.Fatalf("retry should succeed: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected second call after backoff, got %d", calls.Load())
	}
}

func TestPermanentFailureIsNotLeasedAgain(t *testing.T) {
	store, clock := newWorkerStore(t)
	job := workerJob("job-permanent", "unsupported", clock.Now())
	job.MaxAttempts = 10
	createWorkerJob(t, store, job)
	var calls atomic.Int32
	runner := newRunner(store, clock)
	if err := runner.Register("unsupported", worker.HandlerFunc(func(context.Context, domain.WorkerJob) error {
		calls.Add(1)
		return domain.ErrPermanent
	})); err != nil {
		t.Fatal(err)
	}
	if err := runner.RunOnce(context.Background()); err == nil {
		t.Fatal("expected permanent failure surfaced")
	}
	clock.Advance(24 * time.Hour)
	if err := runner.RunOnce(context.Background()); err != nil {
		t.Fatalf("dead job should not be processed: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("permanent job was retried: %d", calls.Load())
	}
}

func TestMissingHandlerMovesJobToDeadState(t *testing.T) {
	store, clock := newWorkerStore(t)
	job := workerJob("job-missing", "not-registered", clock.Now())
	createWorkerJob(t, store, job)
	runner := newRunner(store, clock)
	if err := runner.RunOnce(context.Background()); err == nil {
		t.Fatal("expected missing handler failure")
	}
	clock.Advance(time.Hour)
	if err := runner.RunOnce(context.Background()); err != nil {
		t.Fatalf("missing handler job should have been made dead: %v", err)
	}
}

func TestRegisterRejectsInvalidAndDuplicateHandlers(t *testing.T) {
	store, clock := newWorkerStore(t)
	runner := newRunner(store, clock)
	handler := worker.HandlerFunc(func(context.Context, domain.WorkerJob) error { return nil })
	if err := runner.Register("", handler); err == nil {
		t.Fatal("expected empty kind rejected")
	}
	if err := runner.Register("valid", nil); err == nil {
		t.Fatal("expected nil handler rejected")
	}
	if err := runner.Register("valid", handler); err != nil {
		t.Fatalf("register valid handler: %v", err)
	}
	if err := runner.Register("valid", handler); err == nil {
		t.Fatal("expected duplicate handler rejected")
	}
}

func TestRunStopsPromptlyWhenContextIsCancelled(t *testing.T) {
	store, clock := newWorkerStore(t)
	runner := newRunner(store, clock)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- runner.Run(ctx)
	}()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context canceled, got %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("worker did not stop after cancellation")
	}
}

func TestRunOnceRespectsAlreadyCancelledContext(t *testing.T) {
	store, clock := newWorkerStore(t)
	createWorkerJob(t, store, workerJob("job-cancelled", "notify", clock.Now()))
	runner := newRunner(store, clock)
	var called atomic.Bool
	if err := runner.Register("notify", worker.HandlerFunc(func(context.Context, domain.WorkerJob) error {
		called.Store(true)
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := runner.RunOnce(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
	if called.Load() {
		t.Fatal("handler ran after context cancellation")
	}
}

func TestCancelledAfterHandlerReturnsLeavesRecoverableRetry(t *testing.T) {
	store, clock := newWorkerStore(t)
	createWorkerJob(t, store, workerJob("job-cancelled-after", "notify", clock.Now()))
	runner := newRunner(store, clock)
	var calls atomic.Int32
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := runner.Register("notify", worker.HandlerFunc(func(ctx context.Context, job domain.WorkerJob) error {
		// The business action completes, then the runner observes ctx.Err() != nil.
		calls.Add(1)
		if calls.Load() == 1 {
			cancel()
			return nil
		}
		return nil
	})); err != nil {
		t.Fatal(err)
	}
	// First run: handler returns nil but context is cancelled -> recoverable retry.
	if err := runner.RunOnce(ctx); err == nil {
		t.Fatal("expected cancellation surfaced as a failure, not silent completion")
	}
	if calls.Load() != 1 {
		t.Fatalf("expected handler invoked once on first run, got %d", calls.Load())
	}

	// The job must NOT be completed: advance past the backoff and confirm the job
	// is re-delivered so the external system can receive its compensation.
	clock.Advance(time.Minute)
	if err := runner.RunOnce(context.Background()); err != nil {
		t.Fatalf("retry run once: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected cancelled job re-delivered once for compensation, got %d", calls.Load()-1)
	}
	// A now-completed job must not be processed again.
	if err := runner.RunOnce(context.Background()); err != nil {
		t.Fatalf("idle run once: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected job delivered exactly twice, got %d", calls.Load())
	}
}

func newWorkerStore(t *testing.T) (*sqlite.Store, *timeutil.ManualClock) {
	t.Helper()
	clock := timeutil.NewManualClock(time.Date(2026, 8, 25, 8, 0, 0, 0, time.UTC))
	store, err := sqlite.Open(filepath.Join(t.TempDir(), "worker.db"), clock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store, clock
}

func newRunner(store repository.Store, clock timeutil.Clock) *worker.Runner {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	return worker.NewRunner(store, clock, logger, worker.Config{
		Owner: "test-worker", PollInterval: time.Millisecond, Lease: time.Minute,
		Concurrency: 2, BatchSize: 4, BaseBackoff: time.Second, MaxBackoff: 8 * time.Second,
	})
}

func workerJob(id, kind string, now time.Time) domain.WorkerJob {
	return domain.WorkerJob{ID: id, Kind: kind, ObjectID: "object-" + id, Payload: `{}`,
		Status: domain.JobPending, MaxAttempts: 3, AvailableAt: now, CreatedAt: now, UpdatedAt: now}
}

func createWorkerJob(t *testing.T, store repository.Store, job domain.WorkerJob) {
	t.Helper()
	if err := store.RunInTransaction(context.Background(), func(tx repository.Tx) error {
		return tx.CreateJob(context.Background(), job)
	}); err != nil {
		t.Fatalf("create worker job: %v", err)
	}
}
