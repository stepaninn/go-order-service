package main

import (
	"context"
	"log/slog"
	"net/http"
	"testing"
	"time"

	"example.com/order-service/internal/config"
	"example.com/order-service/internal/order"
	"example.com/order-service/internal/pool"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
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
