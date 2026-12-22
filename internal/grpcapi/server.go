package grpcapi

import (
	"context"

	ordersv1 "example.com/order-service/gen/orders/v1"
	"example.com/order-service/internal/order"
)

var _ ordersv1.OrderServiceServer = (*Server)(nil)

type OrderService interface {
	GetOrderByID(ctx context.Context, id int64) (order.Order, error)
	History(ctx context.Context, id int64) ([]order.StatusChange, error)
}

type Server struct {
	ordersv1.UnimplementedOrderServiceServer
	service OrderService
}

func NewServer(service OrderService) *Server {
	return &Server{service: service}
}
