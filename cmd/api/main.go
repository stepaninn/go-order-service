package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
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

	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		logger.Error("HTTP server stopped", slog.String("error", err.Error()))
		os.Exit(1)
	}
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
