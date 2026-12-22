package grpcapi

import (
	"context"

	ordersv1 "example.com/order-service/gen/orders/v1"
	"example.com/order-service/internal/order"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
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

func (s *Server) GetOrder(ctx context.Context, req *ordersv1.GetOrderRequest) (*ordersv1.GetOrderResponse, error) {
	if req.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "id must be positive")
	}

	o, err := s.service.GetOrderByID(ctx, req.GetId())
	if err != nil {
		return nil, mapError(err)
	}

	return &ordersv1.GetOrderResponse{Order: ordersToProto(o)}, nil
}

func (s *Server) GetOrderHistory(ctx context.Context, req *ordersv1.GetOrderHistoryRequest) (*ordersv1.GetOrderHistoryResponse, error) {
	if req.GetId() <= 0 {
		return nil, status.Error(codes.InvalidArgument, "id must be positive")
	}

	h, err := s.service.History(ctx, req.GetId())
	if err != nil {
		return nil, mapError(err)
	}

	return &ordersv1.GetOrderHistoryResponse{History: historyToProto(h)}, nil
}
