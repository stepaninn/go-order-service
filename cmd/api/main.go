package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"example.com/order-service/internal/auth"
	"example.com/order-service/internal/config"
	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/order"
	"example.com/order-service/internal/pool"
	"example.com/order-service/internal/postgres"
	"example.com/order-service/internal/service"

	ordersv1 "example.com/order-service/gen/orders/v1"
	"example.com/order-service/internal/grpcapi"
	"google.golang.org/grpc"
)

// @title Orders API
// @version 1.0
// @description REST API for creating and retrieving orders, updating their statuses, and viewing status history
// @BasePath /
//
// @securityDefinitions.apikey BearerAuth
// @in header
// @name Authorization
// @description Enter Bearer followed by a space and the access_token returned by POST /api/v1/auth/login
func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))

	cfg, err := config.Load()
	if err != nil {
		logger.Error("failed to load config", slog.String("error", err.Error()))
		os.Exit(1)
	}

	tokens, err := auth.NewManager(cfg.Auth.JWTSecret, cfg.Auth.JWTTTL, "order-service")
	if err != nil {
		logger.Error("failed to create JWT manager", slog.String("error", err.Error()))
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

	repository, err := postgres.NewOrderRepository(ctx, cfg.DB)
	if err != nil {
		logger.Error("create repository error", slog.String("error", err.Error()))
		os.Exit(1)
	}
	defer repository.Close()

	poolCtx, poolCancel := context.WithCancel(context.Background())
	defer poolCancel()

	p, err := pool.NewPool(poolCtx, cfg.Worker, handle, logger)
	if err != nil {
		logger.Error("failed to create pool", slog.String("error", err.Error()))
		os.Exit(1)
	}

	orderService := service.NewOrderService(repository, logger, p)
	router := handler.NewRouter(orderService, logger, tokens, cfg.Auth.Login, cfg.Auth.PasswordHash)

	server := &http.Server{
		Addr:    cfg.HTTPAddr,
		Handler: router,
	}

	grpcListener, err := net.Listen("tcp", cfg.GRPCAddr)
	if err != nil {
		logger.Error("failed to listen gRPC", "error", err)
		os.Exit(1)
	}

	grpcServer := grpc.NewServer()

	ordersv1.RegisterOrderServiceServer(grpcServer, grpcapi.NewServer(orderService))

	logger.Info("starting servers", "http", server.Addr, "grpc", grpcListener.Addr().String())

	if err := runServer(ctx, p, poolCancel, logger, cfg.ShutdownTimeout, server, grpcServer, grpcListener); err != nil {
		logger.Error("server shutdown failed", slog.String("error", err.Error()))
	}
}

type serverResult struct {
	name string
	err  error
}

func runServer(ctx context.Context,
	p *pool.Pool, poolCancel context.CancelFunc,
	logger *slog.Logger, timeout time.Duration,
	server *http.Server,
	grpcServer *grpc.Server, grpcListener net.Listener,
) error {
	done := make(chan serverResult, 2)

	go func() {
		done <- serverResult{"HTTP", server.ListenAndServe()}
	}()

	go func() {
		done <- serverResult{"gRPC", grpcServer.Serve(grpcListener)}
	}()

	results := make([]serverResult, 0, 2)
	select {
	case res := <-done:
		results = append(results, res)
	case <-ctx.Done():
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	logger.Info("graceful shutdown started")

	shutdownErr := shutdown(shutdownCtx, server, p, poolCancel, logger, grpcServer)

	for len(results) < 2 {
		results = append(results, <-done)
	}
	var serverErr error
	for _, res := range results {
		if res.err == nil || errors.Is(res.err, http.ErrServerClosed) || errors.Is(res.err, grpc.ErrServerStopped) {
			continue
		}
		serverErr = errors.Join(serverErr, fmt.Errorf("%s serve: %w", res.name, res.err))
	}

	if err := errors.Join(serverErr, shutdownErr); err != nil {
		return err
	}

	logger.Info("graceful shutdown completed")

	return nil
}

func shutdown(ctx context.Context, server *http.Server, p *pool.Pool, poolCancel context.CancelFunc, logger *slog.Logger, grpcServer *grpc.Server) error {
	var shutdownWG sync.WaitGroup
	shutdownWG.Add(2)

	var httpErr, grpcErr error
	go func() {
		defer shutdownWG.Done()
		httpErr = server.Shutdown(ctx)
		if httpErr != nil {
			httpErr = errors.Join(httpErr, server.Close())
		}
	}()

	go func() {
		defer shutdownWG.Done()
		grpcErr = stopGRPC(ctx, grpcServer)
	}()

	shutdownWG.Wait()

	poolErr := p.Shutdown(ctx)
	if poolErr != nil {
		logger.Warn("worker pool shutdown timed out, canceling pending receipts")
		poolCancel()
	}

	return errors.Join(httpErr, grpcErr, poolErr)
}

func stopGRPC(ctx context.Context, server *grpc.Server) error {
	done := make(chan struct{})

	go func() {
		server.GracefulStop()
		close(done)
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		server.Stop()
		<-done
		return fmt.Errorf("gRPC shutdown: %w", ctx.Err())
	}
}
