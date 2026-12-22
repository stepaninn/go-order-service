package grpcapi

import (
	ordersv1 "example.com/order-service/gen/orders/v1"
	"example.com/order-service/internal/order"
	"google.golang.org/protobuf/types/known/timestamppb"
)

func statusToProto(value order.Status) ordersv1.OrderStatus {
	switch value {
	case order.StatusNew:
		return ordersv1.OrderStatus_ORDER_STATUS_NEW
	case order.StatusProcessing:
		return ordersv1.OrderStatus_ORDER_STATUS_PROCESSING
	case order.StatusCompleted:
		return ordersv1.OrderStatus_ORDER_STATUS_COMPLETED
	case order.StatusCancelled:
		return ordersv1.OrderStatus_ORDER_STATUS_CANCELLED
	default:
		return ordersv1.OrderStatus_ORDER_STATUS_UNSPECIFIED
	}
}

func ordersToProto(value order.Order) *ordersv1.Order {
	items := make([]*ordersv1.Item, 0, len(value.Items))
	for _, item := range value.Items {
		items = append(items, &ordersv1.Item{
			Name:     item.Name,
			Quantity: int64(item.Quantity),
			Price:    item.Price,
		})
	}

	return &ordersv1.Order{
		Id:         value.ID,
		Items:      items,
		TotalPrice: value.TotalPrice,
		Status:     statusToProto(value.Status),
		CreatedAt:  timestamppb.New(value.CreatedAt),
	}
}

func historyToProto(value []order.StatusChange) []*ordersv1.StatusChange {
	history := make([]*ordersv1.StatusChange, 0, len(value))
	for _, statusChange := range value {
		history = append(history, &ordersv1.StatusChange{
			Status:    statusToProto(statusChange.Status),
			ChangedAt: timestamppb.New(statusChange.ChangedAt),
		})
	}

	return history
}
