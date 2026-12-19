package order

import "context"

type Repository interface {
	CreateOrder(ctx context.Context, value Order) (Order, error)
	GetOrderByID(ctx context.Context, id int64) (Order, error)
	ListOrders(ctx context.Context) ([]Order, error)
	UpdateStatus(ctx context.Context, id int64, from, to Status) (StatusChange, error)
}
