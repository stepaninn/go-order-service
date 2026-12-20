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

	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/postgres"
	"example.com/order-service/internal/service"
)

// @title Orders API
// @version 1.0
// @description REST API for creating and retrieving orders, updating their statuses, and viewing status history
// @BasePath /
func main() {
	dsn := envDSN()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	repository, err := postgres.NewOrderRepository(ctx, dsn)
	if err != nil {
		logger.Error("create repository error", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer repository.Close()

	orderService := service.NewOrderService(repository)
	router := handler.NewRouter(orderService, logger)

	address := envOrDefault("HTTP_ADDR", "localhost:8080")
	logger.Info("starting HTTP server", slog.String("address", address))

	server := &http.Server{
		Addr:    address,
		Handler: router,
	}

	stop, cancelStop := signal.NotifyContext(
		context.Background(), syscall.SIGINT, syscall.SIGTERM,
	)
	defer cancelStop()

	logger.Info("starting HTTP server", slog.String("address", address))

	if err := runServer(stop, server); err != nil {
		logger.Error("HTTP server stopped", slog.String("error", err.Error()))
	}
}

func runServer(ctx context.Context, server *http.Server) error {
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

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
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

func envOrDefault(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func envDSN() string {
	if v := os.Getenv("DATABASE_URL"); v != "" {
		return v
	}
	return "postgres://orders_user:orders_password@localhost:5432/orders?sslmode=disable"
}
