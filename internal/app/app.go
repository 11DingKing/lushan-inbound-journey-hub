package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/auth"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/config"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/domain"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/httpapi"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/idempotency"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/service"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/storage/sqlite"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/timeutil"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/worker"
)

type App struct {
	Config    config.Config
	Store     *sqlite.Store
	Auth      *auth.Service
	Cases     *service.CaseService
	Requests  *service.RequestService
	Handoffs  *service.HandoffService
	Itinerary *service.ItineraryService
	Audits    *service.AuditService
	Worker    *worker.Runner
	HTTP      *httpapi.Server
	Logger    *slog.Logger
}

func Build(ctx context.Context, cfg config.Config) (*App, error) {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	clock := timeutil.RealClock{}
	store, err := sqlite.Open(cfg.DatabasePath, clock)
	if err != nil {
		return nil, err
	}
	authService := auth.NewService(store, clock, cfg.SessionTTL)
	if err = seedOrganizationsAndUsers(ctx, store, authService, cfg, clock.Now()); err != nil {
		store.Close()
		return nil, err
	}
	access := service.NewAccessPolicy(store, clock)
	idem := idempotency.NewService(store, clock, 24*time.Hour)
	caseService := service.NewCaseService(store, clock, idem, access)
	requestService := service.NewRequestService(store, clock, access)
	handoffService := service.NewHandoffService(store, clock, access)
	itineraryService := service.NewItineraryService(store, clock, access)
	auditService := service.NewAuditService(store)
	runner := worker.NewRunner(store, clock, logger, worker.Config{
		Owner: "journey-server", PollInterval: cfg.WorkerPollInterval, Lease: cfg.WorkerLeaseDuration,
		Concurrency: cfg.WorkerConcurrency, BatchSize: cfg.WorkerConcurrency * 2,
		BaseBackoff: time.Second, MaxBackoff: time.Minute,
	})
	if err = runner.Register("lost_contact_escalation", worker.HandlerFunc(func(jobCtx context.Context, job domain.WorkerJob) error {
		return requestService.EscalateOverdue(jobCtx, job.ObjectID)
	})); err != nil {
		store.Close()
		return nil, err
	}
	if err = runner.Register("departure_followup", worker.HandlerFunc(func(jobCtx context.Context, job domain.WorkerJob) error {
		return caseService.RecordDepartureFollowup(jobCtx, job.ObjectID)
	})); err != nil {
		store.Close()
		return nil, err
	}
	httpServer := httpapi.New(httpapi.Dependencies{
		Auth: authService, Cases: caseService, Requests: requestService, Handoffs: handoffService,
		Itineraries: itineraryService, Audits: auditService, Store: store, Logger: logger,
	})
	return &App{
		Config: cfg, Store: store, Auth: authService, Cases: caseService, Requests: requestService,
		Handoffs: handoffService, Itinerary: itineraryService, Audits: auditService,
		Worker: runner, HTTP: httpServer, Logger: logger,
	}, nil
}

func (a *App) Close() error {
	return a.Store.Close()
}

type seedUser struct {
	organizationID string
	organization   string
	kind           domain.OrganizationKind
	email          string
	displayName    string
	role           domain.Role
}

func seedOrganizationsAndUsers(ctx context.Context, store *sqlite.Store, authService *auth.Service, cfg config.Config, now time.Time) error {
	seeds := []seedUser{
		{organizationID: "org_lushan_reception", organization: cfg.BootstrapOrgName, kind: domain.OrganizationReception,
			email: cfg.BootstrapEmail, displayName: "Inbound Duty Coordinator", role: domain.RoleReceptionCoordinator},
		{organizationID: "org_overseas_promotion", organization: "Overseas Promotion Desk", kind: domain.OrganizationPromotion,
			email: "promoter@example.test", displayName: "Overseas Promotion Lead", role: domain.RolePromoter},
		{organizationID: "org_immigration_center_1", organization: "Lushan Immigration Service Center One", kind: domain.OrganizationImmigration,
			email: "immigration.one@example.test", displayName: "Immigration Service Officer One", role: domain.RoleImmigrationOfficer},
		{organizationID: "org_immigration_center_2", organization: "Lushan Immigration Service Center Two", kind: domain.OrganizationImmigration,
			email: "immigration.two@example.test", displayName: "Immigration Service Officer Two", role: domain.RoleImmigrationOfficer},
		{organizationID: "org_immigration_center_3", organization: "Lushan Immigration Service Center Three", kind: domain.OrganizationImmigration,
			email: "immigration.three@example.test", displayName: "Immigration Service Officer Three", role: domain.RoleImmigrationOfficer},
		{organizationID: "org_scenic_operator", organization: "Lushan Scenic Service Operator", kind: domain.OrganizationOperator,
			email: "operator@example.test", displayName: "Scenic Service Operator", role: domain.RoleScenicOperator},
	}
	passwordHash, err := authService.HashPassword(cfg.BootstrapPassword)
	if err != nil {
		return err
	}
	for index, seed := range seeds {
		organization := domain.Organization{
			ID: seed.organizationID, Name: seed.organization, Kind: seed.kind, TimeZone: "Asia/Shanghai",
			Enabled: true, CreatedAt: now, UpdatedAt: now,
		}
		if err = store.CreateOrganization(ctx, organization); err != nil && !errors.Is(err, domain.ErrConflict) {
			return fmt.Errorf("seed organization %s: %w", seed.organizationID, err)
		}
		user := domain.User{
			ID: fmt.Sprintf("usr_seed_%02d", index+1), Organization: organization, Email: seed.email,
			PasswordHash: passwordHash, DisplayName: seed.displayName, Role: seed.role,
			Active: true, CreatedAt: now, UpdatedAt: now,
		}
		if err = store.CreateUser(ctx, user); err != nil && !errors.Is(err, domain.ErrConflict) {
			return fmt.Errorf("seed user %s: %w", seed.email, err)
		}
	}
	return nil
}
