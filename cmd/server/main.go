package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/11DingKing/lushan-inbound-journey-hub/internal/app"
	"github.com/11DingKing/lushan-inbound-journey-hub/internal/config"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	cfg, err := config.Load()
	if err != nil {
		logger.Error("configuration failed", "error", err)
		os.Exit(1)
	}
	rootCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	application, err := app.Build(rootCtx, cfg)
	if err != nil {
		logger.Error("application startup failed", "error", err)
		os.Exit(1)
	}
	defer application.Close()
	httpServer := application.HTTP.HTTPServer(cfg.ListenAddress)
	workerErrors := make(chan error, 1)
	go func() {
		workerErrors <- application.Worker.Run(rootCtx)
	}()
	serverErrors := make(chan error, 1)
	go func() {
		application.Logger.Info("http server started", "address", cfg.ListenAddress)
		serverErrors <- httpServer.ListenAndServe()
	}()
	select {
	case <-rootCtx.Done():
		application.Logger.Info("shutdown requested")
	case err = <-workerErrors:
		if err != nil && !errors.Is(err, context.Canceled) {
			application.Logger.Error("worker stopped unexpectedly", "error", err)
			stop()
		}
	case err = <-serverErrors:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			application.Logger.Error("http server stopped unexpectedly", "error", err)
			stop()
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err = httpServer.Shutdown(shutdownCtx); err != nil {
		application.Logger.Error("http shutdown failed", "error", err)
		os.Exit(1)
	}
	application.Logger.Info("shutdown complete")
}
