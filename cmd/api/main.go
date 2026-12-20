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
	"example.com/order-service/internal/order"
	"example.com/order-service/internal/pool"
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

	handle := func(ctx context.Context, o order.Order) (string, error) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(cfg.Worker.WorkerTaskDelay):
			return fmt.Sprintf("receipt-%d", o.ID), nil
		}
	}
	p, err := pool.NewPool(cfg.Worker, handle, logger)
	if err != nil {
		logger.Error("failed to create pool", slog.String("error", err.Error()))
		os.Exit(1)
	}

	poolCtx, poolCancel := context.WithCancel(context.Background())
	defer poolCancel()

	repository, err := postgres.NewOrderRepository(ctx, cfg.DB)
	if err != nil {
		logger.Error("create repository error", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer repository.Close()

	orderService := service.NewOrderService(repository, logger, p)
	router := handler.NewRouter(orderService, logger)

	p.Start(poolCtx)

	server := &http.Server{
		Addr:    cfg.HTTPAddr,
		Handler: router,
	}

	logger.Info("starting HTTP server", slog.String("address", server.Addr))

	if err := runServer(ctx, poolCancel, cfg.ShutdownTimeout, server, p); err != nil {
		poolCancel()
		logger.Error("HTTP server stopped", slog.String("error", err.Error()))
	}
}

func runServer(ctx context.Context, poolCancel context.CancelFunc, timeout time.Duration, server *http.Server, p *pool.Pool) error {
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
		poolCancel()
		return fmt.Errorf("shutdown server: %w", err)
	}

	poolCancel()
	if err := p.Wait(shutdownCtx); err != nil {
		return fmt.Errorf("stopping pool: %w", err)
	}

	if err := <-done; !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}
