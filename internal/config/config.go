package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

type Config struct {
	ListenAddress       string
	DatabasePath        string
	SessionTTL          time.Duration
	WorkerPollInterval  time.Duration
	WorkerLeaseDuration time.Duration
	WorkerConcurrency   int
	BootstrapEmail      string
	BootstrapPassword   string
	BootstrapOrgName    string
}

func Load() (Config, error) {
	cfg := Config{
		ListenAddress:     env("LISTEN_ADDR", ":8080"),
		DatabasePath:      env("DATABASE_PATH", "journey.db"),
		BootstrapEmail:    env("BOOTSTRAP_EMAIL", "coordinator@example.test"),
		BootstrapPassword: env("BOOTSTRAP_PASSWORD", "change-me-now"),
		BootstrapOrgName:  env("BOOTSTRAP_ORG_NAME", "Lushan Inbound Coordination"),
		WorkerConcurrency: 2,
	}
	var err error
	if cfg.SessionTTL, err = duration("SESSION_TTL", 12*time.Hour); err != nil {
		return Config{}, err
	}
	if cfg.WorkerPollInterval, err = duration("WORKER_POLL_INTERVAL", time.Second); err != nil {
		return Config{}, err
	}
	if cfg.WorkerLeaseDuration, err = duration("WORKER_LEASE_DURATION", 30*time.Second); err != nil {
		return Config{}, err
	}
	if raw := os.Getenv("WORKER_CONCURRENCY"); raw != "" {
		value, parseErr := strconv.Atoi(raw)
		if parseErr != nil || value < 1 || value > 32 {
			return Config{}, fmt.Errorf("WORKER_CONCURRENCY must be between 1 and 32")
		}
		cfg.WorkerConcurrency = value
	}
	if cfg.BootstrapPassword == "" {
		return Config{}, fmt.Errorf("BOOTSTRAP_PASSWORD cannot be empty")
	}
	return cfg, nil
}

func env(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func duration(name string, fallback time.Duration) (time.Duration, error) {
	raw := os.Getenv(name)
	if raw == "" {
		return fallback, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		return 0, fmt.Errorf("%s must be a positive duration", name)
	}
	return value, nil
}
