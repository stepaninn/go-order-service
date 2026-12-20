package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"example.com/order-service/internal/config"
	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/postgres"
	"example.com/order-service/internal/service"
)

// @title Orders API
// @version 1.0
// @description REST API for creating and retrieving orders, updating their statuses, and viewing status history
// @BasePath /
func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("failed to load config", slog.String("error", err.Error()))
		os.Exit(1)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()

	repository, err := postgres.NewOrderRepository(ctx, cfg.DB)
	if err != nil {
		logger.Error("create repository error", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer repository.Close()

	orderService := service.NewOrderService(repository)
	router := handler.NewRouter(orderService, logger)

	server := &http.Server{
		Addr:    cfg.HTTPAddr,
		Handler: router,
	}

	logger.Info("starting HTTP server", slog.String("address", server.Addr))

	if err := runServer(ctx, cfg.ShutdownTimeout, server); err != nil {
		logger.Error("HTTP server stopped", slog.String("error", err.Error()))
	}
}

func runServer(ctx context.Context, timeout time.Duration, server *http.Server) error {
	done := make(chan error, 1)

	go func() {
		done <- server.ListenAndServe()
	}()

	select {
	case err := <-done:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		_ = server.Close()
		return fmt.Errorf("shutdown server: %w", err)
	}

	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}
