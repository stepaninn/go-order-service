package pool_test

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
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

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := pool.NewPool(ctx, config.WorkerConfig{WorkerCount: workers, WorkerQueueSize: 1}, handle, slog.Default())
	require.NoError(t, err)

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
	require.ErrorIs(t, p.Submit(deadline, order.Order{}), pool.ErrPoolClosed)
	require.Empty(t, started, "queued order started after cancellation")
	require.Len(t, finished, workers)
	require.ElementsMatch(t, []int64{1, 2}, []int64{<-finished, <-finished})
}

func TestPoolStopsOnCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	p, err := pool.NewPool(ctx, config.WorkerConfig{WorkerCount: 2}, func(context.Context, order.Order) (string, error) {
		return "", nil
	}, slog.Default())
	require.NoError(t, err)

	cancel()

	deadline, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()

	require.NoError(t, p.Wait(deadline))
	require.ErrorIs(t, p.Submit(deadline, order.Order{}), pool.ErrPoolClosed)
}

func TestPoolShutdownDrainsQueue(t *testing.T) {
	deadline, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()

	started := make(chan struct{})
	release := make(chan struct{})
	finished := make(chan int64, 3)
	handle := func(ctx context.Context, o order.Order) (string, error) {
		if o.ID == 1 {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		finished <- o.ID
		return "ok", nil
	}

	p, err := pool.NewPool(deadline, config.WorkerConfig{WorkerCount: 1, WorkerQueueSize: 2}, handle, slog.Default())
	require.NoError(t, err)
	for id := int64(1); id <= 3; id++ {
		require.NoError(t, p.Submit(deadline, order.Order{ID: id}))
	}
	select {
	case <-started:
	case <-deadline.Done():
		t.Fatal("worker did not start")
	}

	submitted := make(chan error, 1)
	go func() { submitted <- p.Submit(deadline, order.Order{ID: 4}) }()
	select {
	case err := <-submitted:
		t.Fatalf("Submit returned while the queue was full: %v", err)
	case <-time.After(20 * time.Millisecond):
	}

	stopped := make(chan error, 1)
	go func() { stopped <- p.Shutdown(deadline) }()
	require.ErrorIs(t, <-submitted, pool.ErrPoolClosed)
	require.ErrorIs(t, p.Submit(deadline, order.Order{ID: 5}), pool.ErrPoolClosed)
	require.Empty(t, stopped)

	close(release)
	require.NoError(t, <-stopped)
	require.Len(t, finished, 3)
	require.Equal(t, []int64{1, 2, 3}, []int64{<-finished, <-finished, <-finished})
	require.NoError(t, p.Shutdown(deadline))
	require.ErrorIs(t, p.Submit(deadline, order.Order{}), pool.ErrPoolClosed)
}

func TestPoolShutdownTimeout(t *testing.T) {
	deadline, stop := context.WithTimeout(context.Background(), 3*time.Second)
	defer stop()

	release := make(chan struct{})
	finished := make(chan int64, 2)
	handle := func(ctx context.Context, o order.Order) (string, error) {
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-release:
			finished <- o.ID
			return "ok", nil
		}
	}

	p, err := pool.NewPool(deadline, config.WorkerConfig{WorkerCount: 1, WorkerQueueSize: 1}, handle, slog.Default())
	require.NoError(t, err)
	require.NoError(t, p.Submit(deadline, order.Order{ID: 1}))
	require.NoError(t, p.Submit(deadline, order.Order{ID: 2}))

	ctx, cancel := context.WithTimeout(deadline, 20*time.Millisecond)
	defer cancel()
	require.ErrorIs(t, p.Shutdown(ctx), context.DeadlineExceeded)
	require.ErrorIs(t, p.Submit(deadline, order.Order{}), pool.ErrPoolClosed)

	close(release)
	require.NoError(t, p.Wait(deadline))
	require.ErrorIs(t, p.Submit(deadline, order.Order{}), pool.ErrPoolClosed)
	require.Len(t, finished, 2)
	require.Equal(t, int64(1), <-finished)
	require.Equal(t, int64(2), <-finished)
}

func TestPoolConcurrentShutdown(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	const orders = 100
	var finished [orders]atomic.Int32
	handle := func(ctx context.Context, o order.Order) (string, error) {
		finished[o.ID].Add(1)
		return "ok", nil
	}
	p, err := pool.NewPool(ctx, config.WorkerConfig{WorkerCount: 4, WorkerQueueSize: 8}, handle, slog.Default())
	require.NoError(t, err)

	var wg sync.WaitGroup
	var results [orders]error
	var shutdownErrors [5]error
	start := make(chan struct{})
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			results[i] = p.Submit(ctx, order.Order{ID: int64(i)})
		}()
	}
	for i := range shutdownErrors {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			shutdownErrors[i] = p.Shutdown(ctx)
		}()
	}
	close(start)
	wg.Wait()

	for _, err := range shutdownErrors {
		require.NoError(t, err)
	}
	for i, err := range results {
		if err == nil {
			require.Equal(t, int32(1), finished[i].Load())
		} else {
			require.ErrorIs(t, err, pool.ErrPoolClosed)
			require.Zero(t, finished[i].Load())
		}
	}
}
