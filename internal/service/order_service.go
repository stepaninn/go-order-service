package service

import (
	"context"
	"fmt"
	"math"
	"strings"

	"example.com/order-service/internal/order"
	"example.com/order-service/internal/pool"
)

type OrderService struct {
	repository order.Repository
	pool       *pool.Pool
}

func NewOrderService(repository order.Repository, pool *pool.Pool) *OrderService {
	return &OrderService{repository: repository, pool: pool}
}

func validateItem(item order.Item) error {
	if strings.TrimSpace(item.Name) == "" {
		return fmt.Errorf("empty name: %w", order.ErrInvalidOrder)
	}
	if item.Quantity <= 0 {
		return fmt.Errorf("quantity %d: %w", item.Quantity, order.ErrInvalidOrder)
	}
	if item.Price <= 0 {
		return fmt.Errorf("price %d: %w", item.Price, order.ErrInvalidOrder)
	}
	return nil
}

func (s *OrderService) CreateOrder(ctx context.Context, input order.CreateOrderInput) (order.Order, error) {
	if len(input.Items) == 0 {
		return order.Order{}, fmt.Errorf("no items: %w", order.ErrInvalidOrder)
	}

	var total int64
	for i, it := range input.Items {
		if err := validateItem(it); err != nil {
			return order.Order{}, fmt.Errorf("item %d: %w", i, err)
		}

		quantity := int64(it.Quantity)
		if it.Price > (math.MaxInt64-total)/quantity {
			return order.Order{}, fmt.Errorf("item %d, total price overflow: %w", i, order.ErrInvalidOrder)
		}
		total += int64(it.Quantity) * it.Price
	}

	created, err := s.repository.CreateOrder(ctx, order.Order{
		Items:      input.Items,
		TotalPrice: total,
		Status:     order.StatusNew,
	})
	if err := s.pool.Submit(ctx, created); err != nil {
		return order.Order{}, fmt.Errorf("submitting order: %w", err)
	}

	return created, err
}

func (s *OrderService) GetOrderByID(ctx context.Context, id int64) (order.Order, error) {
	o, err := s.repository.GetOrderByID(ctx, id)
	if err != nil {
		return order.Order{}, fmt.Errorf("order id %d: %w", id, err)
	}

	return o, nil
}

func (s *OrderService) ListOrders(ctx context.Context) ([]order.Order, error) {
	return s.repository.ListOrders(ctx)
}

func (s *OrderService) UpdateStatus(ctx context.Context, id int64, status order.Status) (order.Order, error) {
	o, err := s.GetOrderByID(ctx, id)
	if err != nil {
		return order.Order{}, err
	}

	if !status.Valid() {
		return order.Order{}, fmt.Errorf("status %q: %w", status, order.ErrInvalidStatus)
	}

	allowed := (o.Status == order.StatusNew && (status == order.StatusProcessing || status == order.StatusCancelled)) ||
		(o.Status == order.StatusProcessing && (status == order.StatusCancelled || status == order.StatusCompleted))
	if !allowed {
		return order.Order{}, fmt.Errorf(
			"order id %d, transition %q --> %q: %w", id, o.Status, status, order.ErrInvalidStatusTransition)
	}

	res, err := s.repository.UpdateStatus(ctx, id, o.Status, status)
	if err != nil {
		return order.Order{}, err
	}

	o.Status = res.Status
	o.History = append(o.History, res)

	return o, nil
}

func (s *OrderService) History(ctx context.Context, id int64) ([]order.StatusChange, error) {
	o, err := s.repository.GetOrderByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("order id %d: %w", id, err)
	}

	return o.History, nil
}
