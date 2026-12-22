package main

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"example.com/order-service/internal/config"
	"example.com/order-service/internal/order"
	"example.com/order-service/internal/pool"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/health"
	healthpb "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/test/bufconn"
)

func TestShutdownFinishesReceipts(t *testing.T) {
	deadline, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()

	poolCtx, poolCancel := context.WithCancel(context.Background())
	defer poolCancel()

	server := &http.Server{}
	httpStopped := make(chan struct{})
	server.RegisterOnShutdown(func() { close(httpStopped) })

	finished := make(chan int64, 2)
	handle := func(ctx context.Context, o order.Order) (string, error) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-httpStopped:
			finished <- o.ID
			return "ok", nil
		}
	}

	p, err := pool.NewPool(poolCtx, config.WorkerConfig{WorkerCount: 1, WorkerQueueSize: 1}, handle, slog.Default())
	require.NoError(t, err)
	require.NoError(t, p.Submit(deadline, order.Order{ID: 1}))
	require.NoError(t, p.Submit(deadline, order.Order{ID: 2}))

	require.NoError(t, shutdown(deadline, server, p, poolCancel, slog.Default(), grpc.NewServer()))
	require.NoError(t, poolCtx.Err())
	require.Len(t, finished, 2)
	require.Equal(t, int64(1), <-finished)
	require.Equal(t, int64(2), <-finished)
}

func TestShutdownCancelsWorkersOnTimeout(t *testing.T) {
	poolCtx, poolCancel := context.WithCancel(context.Background())
	defer poolCancel()

	handle := func(ctx context.Context, o order.Order) (string, error) {
		<-ctx.Done()
		return "", ctx.Err()
	}

	p, err := pool.NewPool(poolCtx, config.WorkerConfig{WorkerCount: 1}, handle, slog.Default())
	require.NoError(t, err)

	deadline, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()

	require.NoError(t, p.Submit(deadline, order.Order{ID: 1}))

	ctx, cancel := context.WithTimeout(deadline, 20*time.Millisecond)
	defer cancel()

	err = shutdown(ctx, &http.Server{}, p, poolCancel, slog.Default(), grpc.NewServer())
	require.ErrorIs(t, err, context.DeadlineExceeded)
	require.ErrorIs(t, poolCtx.Err(), context.Canceled)
	require.NoError(t, p.Wait(deadline))
}

func TestRunServerReportsGRPCFailure(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	poolCtx, poolCancel := context.WithCancel(context.Background())
	defer poolCancel()

	p, err := pool.NewPool(poolCtx, config.WorkerConfig{WorkerCount: 1}, func(context.Context, order.Order) (string, error) {
		return "ok", nil
	}, slog.Default())
	require.NoError(t, err)

	listener := bufconn.Listen(1024)
	require.NoError(t, listener.Close())
	server := &http.Server{Addr: "127.0.0.1:0"}
	err = runServer(ctx, p, poolCancel, slog.Default(), time.Second, server, grpc.NewServer(), listener)
	require.ErrorContains(t, err, "gRPC serve")
	require.NoError(t, p.Wait(ctx))
}

func TestStopGRPCForcesActiveRPCOnTimeout(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	listener := bufconn.Listen(1024 * 1024)
	server := grpc.NewServer()
	defer server.Stop()

	healthpb.RegisterHealthServer(server, health.NewServer())

	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()

	conn, err := grpc.NewClient("passthrough:///test",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	defer conn.Close()

	stream, err := healthpb.NewHealthClient(conn).Watch(ctx, &healthpb.HealthCheckRequest{})
	require.NoError(t, err)
	_, err = stream.Recv()
	require.NoError(t, err)

	deadline, stop := context.WithTimeout(ctx, 20*time.Millisecond)
	defer stop()

	require.ErrorIs(t, stopGRPC(deadline, server), context.DeadlineExceeded)
	_, err = stream.Recv()
	require.Error(t, err)
	require.NoError(t, ctx.Err())

	select {
	case err := <-done:
		require.NoError(t, err)
	case <-ctx.Done():
		t.Fatal("Serve did not return after Stop")
	}
}
