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
	ErrInvalidWorkersSize = errors.New("workers must be positive")
	ErrInvalidQueueSize   = errors.New("queue size must be non negative")
	ErrInvalidHandler     = errors.New("handler must be not nil")
)

type Handler func(context.Context, order.Order) (string, error)

type Pool struct {
	jobs    chan order.Order
	workers int
	wg      sync.WaitGroup
	handle  Handler
	logger  *slog.Logger
}

func NewPool(cfg config.WorkerConfig, handle Handler, logger *slog.Logger) (*Pool, error) {
	if cfg.WorkerCount <= 0 {
		return nil, ErrInvalidWorkersSize
	}
	if cfg.WorkerQueueSize < 0 {
		return nil, ErrInvalidQueueSize
	}
	if handle == nil {
		return nil, ErrInvalidHandler
	}

	return &Pool{
		jobs:    make(chan order.Order, cfg.WorkerQueueSize),
		workers: cfg.WorkerCount,
		handle:  handle,
		logger:  logger,
	}, nil
}

func (p *Pool) Submit(ctx context.Context, o order.Order) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	select {
	case <-ctx.Done():
		return ctx.Err()
	case p.jobs <- o:
	}

	return nil
}

func (p *Pool) Wait(ctx context.Context) error {
	done := make(chan struct{})

	go func() {
		p.wg.Wait()
		close(done)
	}()

	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-done:
		return nil
	}
}

func (p *Pool) Start(ctx context.Context) {
	for id := range p.workers {
		p.wg.Add(1)
		go func() {
			defer p.wg.Done()
			for {
				if ctx.Err() != nil {
					return
				}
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
							"worker_id", id+1,
							"order_id", o.ID,
							"error", err)
					} else {
						p.logger.Info("receipt created",
							"worker_id", id+1,
							"order_id", o.ID,
							"receipt", msg)
					}
				}
			}
		}()
	}
}
