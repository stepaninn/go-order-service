package pool_test

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"example.com/order-service/internal/config"
	"example.com/order-service/internal/order"
	"example.com/order-service/internal/pool"
	"github.com/stretchr/testify/require"
)

func TestPoolLimitsWorkersAndStopsOnCancel(t *testing.T) {
	const workers = 2
	started := make(chan int64, 4)
	finished := make(chan int64, 4)

	handle := func(ctx context.Context, o order.Order) (string, error) {
		started <- o.ID
		<-ctx.Done()
		finished <- o.ID
		return "", ctx.Err()
	}

	p, err := pool.NewPool(config.WorkerConfig{WorkerCount: workers, WorkerQueueSize: 1}, handle, slog.Default())
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p.Start(ctx)

	deadline, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()
	for id := int64(1); id <= workers; id++ {
		require.NoError(t, p.Submit(deadline, order.Order{ID: id}))
		select {
		case got := <-started:
			require.Equal(t, id, got)
		case <-deadline.Done():
			t.Fatal("worker did not start")
		}
	}

	require.NoError(t, p.Submit(deadline, order.Order{ID: 3}))
	submitCtx, stopSubmit := context.WithTimeout(deadline, 100*time.Millisecond)
	defer stopSubmit()

	require.ErrorIs(t, p.Submit(submitCtx, order.Order{ID: 4}), context.DeadlineExceeded)
	require.Empty(t, started)

	cancel()
	require.NoError(t, p.Wait(deadline))
	require.Empty(t, started, "queued order started after cancellation")
	require.Len(t, finished, workers)
	require.ElementsMatch(t, []int64{1, 2}, []int64{<-finished, <-finished})
}

func TestPoolStopsOnCancel(t *testing.T) {
	p, err := pool.NewPool(config.WorkerConfig{WorkerCount: 2}, func(context.Context, order.Order) (string, error) {
		return "", nil
	}, slog.Default())
	require.NoError(t, err)

	ctx, cancel := context.WithCancel(context.Background())

	p.Start(ctx)
	cancel()

	deadline, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()

	require.NoError(t, p.Wait(deadline))
}
