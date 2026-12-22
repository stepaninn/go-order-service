package pool

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"example.com/order-service/internal/config"
	"example.com/order-service/internal/order"
)

var (
	ErrPoolClosed         = errors.New("pool closed")
	ErrInvalidWorkersSize = errors.New("workers must be positive")
	ErrInvalidQueueSize   = errors.New("queue size must be non negative")
	ErrInvalidHandler     = errors.New("handler must be not nil")
)

type Handler func(context.Context, order.Order) (string, error)

type Pool struct {
	jobs   chan order.Order
	handle Handler
	logger *slog.Logger

	mu    sync.RWMutex
	once  sync.Once
	stop  chan struct{}
	done  chan struct{}
	abort <-chan struct{}
}

func NewPool(ctx context.Context, cfg config.WorkerConfig, handle Handler, logger *slog.Logger) (*Pool, error) {
	if cfg.WorkerCount <= 0 {
		return nil, ErrInvalidWorkersSize
	}
	if cfg.WorkerQueueSize < 0 {
		return nil, ErrInvalidQueueSize
	}
	if handle == nil {
		return nil, ErrInvalidHandler
	}

	p := &Pool{
		jobs:   make(chan order.Order, cfg.WorkerQueueSize),
		stop:   make(chan struct{}),
		done:   make(chan struct{}),
		abort:  ctx.Done(),
		handle: handle,
		logger: logger,
	}

	var wg sync.WaitGroup
	for id := range cfg.WorkerCount {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p.runWorker(ctx, id+1)
		}()
	}

	go func() {
		wg.Wait()
		close(p.done)
	}()

	return p, nil
}

func (p *Pool) Submit(ctx context.Context, o order.Order) error {
	p.mu.RLock()
	defer p.mu.RUnlock()

	select {
	case <-p.stop:
		return ErrPoolClosed
	case <-p.abort:
		return ErrPoolClosed
	default:
	}
	if err := ctx.Err(); err != nil {
		return err
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.stop:
		return ErrPoolClosed
	case <-p.abort:
		return ErrPoolClosed
	case p.jobs <- o:
		return nil
	}
}

func (p *Pool) Shutdown(ctx context.Context) error {
	p.once.Do(func() {
		close(p.stop)
		go func() {
			p.mu.Lock()
			defer p.mu.Unlock()
			close(p.jobs)
		}()
	})
	return p.Wait(ctx)
}

func (p *Pool) Wait(ctx context.Context) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-p.done:
		return nil
	}
}

func (p *Pool) runWorker(ctx context.Context, id int) {
	for {
		select {
		case <-ctx.Done():
			return
		case o, ok := <-p.jobs:
			if !ok || ctx.Err() != nil {
				return
			}

			msg, err := p.handle(ctx, o)
			if errors.Is(err, context.Canceled) && ctx.Err() != nil {
				return
			}
			if err != nil {
				p.logger.Error("creating receipt failure",
					"worker_id", id,
					"order_id", o.ID,
					"error", err)
				continue
			}
			p.logger.Info("receipt created",
				"worker_id", id,
				"order_id", o.ID,
				"receipt", msg)
		}
	}
}
