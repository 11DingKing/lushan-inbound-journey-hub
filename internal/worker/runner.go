package worker

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/repository"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/timeutil"
)

type Handler interface {
	Handle(ctx context.Context, job domain.WorkerJob) error
}

type HandlerFunc func(ctx context.Context, job domain.WorkerJob) error

func (f HandlerFunc) Handle(ctx context.Context, job domain.WorkerJob) error {
	return f(ctx, job)
}

type Config struct {
	Owner        string
	PollInterval time.Duration
	Lease        time.Duration
	Concurrency  int
	BatchSize    int
	BaseBackoff  time.Duration
	MaxBackoff   time.Duration
}

type Runner struct {
	store    repository.Store
	clock    timeutil.Clock
	logger   *slog.Logger
	config   Config
	handlers map[string]Handler
}

func NewRunner(store repository.Store, clock timeutil.Clock, logger *slog.Logger, config Config) *Runner {
	if config.Concurrency < 1 {
		config.Concurrency = 1
	}
	if config.BatchSize < 1 {
		config.BatchSize = config.Concurrency
	}
	if config.PollInterval <= 0 {
		config.PollInterval = time.Second
	}
	if config.Lease <= 0 {
		config.Lease = 30 * time.Second
	}
	if config.BaseBackoff <= 0 {
		config.BaseBackoff = time.Second
	}
	if config.MaxBackoff <= 0 {
		config.MaxBackoff = time.Minute
	}
	return &Runner{
		store: store, clock: clock, logger: logger, config: config,
		handlers: make(map[string]Handler),
	}
}

func (r *Runner) Register(kind string, handler Handler) error {
	if kind == "" || handler == nil {
		return fmt.Errorf("worker kind and handler are required")
	}
	if _, exists := r.handlers[kind]; exists {
		return fmt.Errorf("worker handler %s already registered", kind)
	}
	r.handlers[kind] = handler
	return nil
}

func (r *Runner) Run(ctx context.Context) error {
	recovered, err := r.store.RecoverExpiredJobs(ctx, r.clock.Now())
	if err != nil {
		return fmt.Errorf("recover worker jobs: %w", err)
	}
	r.logger.InfoContext(ctx, "worker started", "owner", r.config.Owner, "recovered_jobs", recovered)
	ticker := time.NewTicker(r.config.PollInterval)
	defer ticker.Stop()
	for {
		if err = r.runBatch(ctx); err != nil && !errors.Is(err, context.Canceled) {
			r.logger.ErrorContext(ctx, "worker batch failed", "error", err)
		}
		select {
		case <-ctx.Done():
			r.logger.InfoContext(ctx, "worker stopped", "owner", r.config.Owner)
			return ctx.Err()
		case <-ticker.C:
		}
	}
}

func (r *Runner) RunOnce(ctx context.Context) error {
	return r.runBatch(ctx)
}

func (r *Runner) runBatch(ctx context.Context) error {
	jobs, err := r.store.LeaseJobs(ctx, r.config.Owner, r.clock.Now(), r.config.Lease, r.config.BatchSize)
	if err != nil {
		return fmt.Errorf("lease worker jobs: %w", err)
	}
	if len(jobs) == 0 {
		return nil
	}
	semaphore := make(chan struct{}, r.config.Concurrency)
	var wait sync.WaitGroup
	var failureMu sync.Mutex
	var failures []error
	for _, job := range jobs {
		job := job
		select {
		case <-ctx.Done():
			return ctx.Err()
		case semaphore <- struct{}{}:
		}
		wait.Add(1)
		go func() {
			defer wait.Done()
			defer func() { <-semaphore }()
			if processErr := r.process(ctx, job); processErr != nil {
				failureMu.Lock()
				failures = append(failures, processErr)
				failureMu.Unlock()
			}
		}()
	}
	wait.Wait()
	return errors.Join(failures...)
}

func (r *Runner) process(ctx context.Context, job domain.WorkerJob) error {
	handler, ok := r.handlers[job.Kind]
	if !ok {
		return r.recordFailure(ctx, job, fmt.Errorf("%w: no handler for %s", domain.ErrPermanent, job.Kind))
	}
	if err := handler.Handle(ctx, job); err != nil {
		return r.recordFailure(ctx, job, err)
	}
	if err := ctx.Err(); err != nil {
		// The business action returned nil, but the request context was
		// cancelled (shutdown, lease expiry, or parent deadline). We cannot
		// trust that downstream side effects reached the external system, so
		// leave a recoverable retry instead of marking the job complete and
		// silently dropping the compensation. The failure is recorded with an
		// independent context so the write survives the cancellation.
		return r.recordFailure(context.Background(), job, fmt.Errorf("%w: context cancelled after handler returned", context.Canceled))
	}
	if err := r.store.CompleteJob(ctx, job.ID, r.config.Owner, r.clock.Now()); err != nil {
		return fmt.Errorf("complete job %s: %w", job.ID, err)
	}
	r.logger.InfoContext(ctx, "worker job completed", "job_id", job.ID, "kind", job.Kind, "attempt", job.Attempts)
	return nil
}

func (r *Runner) recordFailure(ctx context.Context, job domain.WorkerJob, cause error) error {
	now := r.clock.Now()
	delay := r.backoff(job.Attempts)
	permanent := errors.Is(cause, domain.ErrPermanent)
	if permanent {
		delay = 0
	}
	status, err := r.store.FailJob(ctx, job.ID, r.config.Owner, cause.Error(), now, now.Add(delay), permanent)
	if err != nil {
		return fmt.Errorf("record job %s failure after %v: %w", job.ID, cause, err)
	}
	r.logger.WarnContext(ctx, "worker job failed", "job_id", job.ID, "kind", job.Kind,
		"attempt", job.Attempts, "status", status, "error", cause)
	return fmt.Errorf("job %s: %w", job.ID, cause)
}

func (r *Runner) backoff(attempt int) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	delay := r.config.BaseBackoff
	for index := 1; index < attempt; index++ {
		if delay >= r.config.MaxBackoff/2 {
			return r.config.MaxBackoff
		}
		delay *= 2
	}
	if delay > r.config.MaxBackoff {
		return r.config.MaxBackoff
	}
	return delay
}
