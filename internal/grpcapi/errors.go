package grpcapi

import (
	"context"
	"errors"

	"example.com/order-service/internal/order"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func mapError(err error) error {
	switch {
	case err == nil:
		return nil

	case errors.Is(err, order.ErrOrderNotFound):
		return status.Error(codes.NotFound, "order not found")
	case errors.Is(err, order.ErrInvalidOrder):
		return status.Error(codes.InvalidArgument, "invalid request")
	case errors.Is(err, order.ErrInvalidStatus):
		return status.Error(codes.InvalidArgument, "invalid request")
	case errors.Is(err, order.ErrInvalidStatusTransition):
		return status.Error(codes.FailedPrecondition, "invalid status transition")
	case errors.Is(err, context.Canceled):
		return status.Error(codes.Canceled, "request canceled")
	case errors.Is(err, context.DeadlineExceeded):
		return status.Error(codes.DeadlineExceeded, "request deadline exceeded")

	default:
		return status.Error(codes.Internal, "internal error")
	}
}
