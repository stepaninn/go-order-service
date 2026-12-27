package service

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"strings"

	"example.com/order-service/internal/order"
)

type OrderSubmitter interface {
	Submit(ctx context.Context, o order.Order) error
}

type OrderService struct {
	repository     order.Repository
	logger         *slog.Logger
	orderSubmitter OrderSubmitter
}

func NewOrderService(repository order.Repository, logger *slog.Logger, orderSubmitter OrderSubmitter) *OrderService {
	return &OrderService{
		repository:     repository,
		logger:         logger,
		orderSubmitter: orderSubmitter,
	}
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
	if err != nil {
		return order.Order{}, err
	}
	if err := s.orderSubmitter.Submit(ctx, created); err != nil {
		s.logger.Error("failed to create receipt",
			"order_id", created.ID,
			"error", err,
		)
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

func (s *OrderService) ListOrders(ctx context.Context, params order.ListOrdersParams) (order.ListOrdersResult, error) {
	if params.Limit < 1 || params.Limit > order.MaxPageLimit {
		return order.ListOrdersResult{}, fmt.Errorf("limit %d: %w", params.Limit, order.ErrInvalidLimit)
	}
	if params.Filter.Status != nil && !params.Filter.Status.Valid() {
		return order.ListOrdersResult{}, fmt.Errorf("status %s: %w", *params.Filter.Status, order.ErrInvalidFilter)
	}
	if params.Filter.CreatedFrom != nil && params.Filter.CreatedTo != nil &&
		!params.Filter.CreatedFrom.Before(*params.Filter.CreatedTo) {
		return order.ListOrdersResult{}, fmt.Errorf("time from: %v; to: %v: %w", *params.Filter.CreatedFrom, *params.Filter.CreatedTo, order.ErrInvalidFilter)
	}
	return s.repository.ListOrders(ctx, params)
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
