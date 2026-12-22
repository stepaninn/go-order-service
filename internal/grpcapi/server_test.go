package grpcapi

import (
	"context"
	"errors"
	"net"
	"testing"
	"time"

	ordersv1 "example.com/order-service/gen/orders/v1"
	"example.com/order-service/internal/order"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

type stubOrderService struct {
	value order.Order
	err   error
}

func (s stubOrderService) GetOrderByID(_ context.Context, id int64) (order.Order, error) {
	if s.err != nil {
		return order.Order{}, s.err
	}
	if id != s.value.ID {
		return order.Order{}, order.ErrOrderNotFound
	}
	return s.value, nil
}

func (s stubOrderService) History(ctx context.Context, id int64) ([]order.StatusChange, error) {
	o, err := s.GetOrderByID(ctx, id)
	return o.History, err
}

func newTestClient(t *testing.T, service OrderService) ordersv1.OrderServiceClient {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	ordersv1.RegisterOrderServiceServer(server, NewServer(service))
	t.Cleanup(server.Stop)
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			t.Errorf("Serve: %v", err)
		}
	}()

	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = conn.Close() })
	return ordersv1.NewOrderServiceClient(conn)
}

func TestGetOrder(t *testing.T) {
	created := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	client := newTestClient(t, stubOrderService{value: order.Order{
		ID: 42, Status: order.StatusNew, TotalPrice: 700, CreatedAt: created,
		Items: []order.Item{{Name: "Coffee", Quantity: 2, Price: 350}},
	}})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	resp, err := client.GetOrder(ctx, &ordersv1.GetOrderRequest{Id: 42})
	require.NoError(t, err)
	o := resp.GetOrder()
	require.Equal(t, int64(42), o.GetId())
	require.Equal(t, int64(700), o.GetTotalPrice())
	require.Equal(t, ordersv1.OrderStatus_ORDER_STATUS_NEW, o.GetStatus())
	require.Equal(t, created, o.GetCreatedAt().AsTime())
	require.Len(t, o.GetItems(), 1)
	item := o.GetItems()[0]
	require.Equal(t, "Coffee", item.GetName())
	require.Equal(t, int64(2), item.GetQuantity())
	require.Equal(t, int64(350), item.GetPrice())
}

func TestGetOrderHistory(t *testing.T) {
	start := time.Date(2026, 1, 1, 12, 0, 0, 123, time.UTC)
	end := start.Add(time.Minute)
	client := newTestClient(t, stubOrderService{value: order.Order{
		ID: 42,
		History: []order.StatusChange{
			{Status: order.StatusNew, ChangedAt: start},
			{Status: order.StatusProcessing, ChangedAt: end},
		},
	}})

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	resp, err := client.GetOrderHistory(ctx, &ordersv1.GetOrderHistoryRequest{Id: 42})
	require.NoError(t, err)
	h := resp.GetHistory()
	require.Len(t, h, 2)
	require.Equal(t, ordersv1.OrderStatus_ORDER_STATUS_NEW, h[0].GetStatus())
	require.Equal(t, start, h[0].GetChangedAt().AsTime())
	require.Equal(t, ordersv1.OrderStatus_ORDER_STATUS_PROCESSING, h[1].GetStatus())
	require.Equal(t, end, h[1].GetChangedAt().AsTime())
}

func TestGetOrderErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		id   int64
		err  error
		want codes.Code
	}{
		{"NotFound", 999, nil, codes.NotFound},
		{"InvalidArgument", 0, nil, codes.InvalidArgument},
		{"Internal", 42, errors.New("postgres: connection failed"), codes.Internal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := newTestClient(t, stubOrderService{value: order.Order{ID: 42}, err: tc.err})

			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()

			_, err := client.GetOrder(ctx, &ordersv1.GetOrderRequest{Id: tc.id})
			require.Equal(t, tc.want, status.Code(err))
			if tc.want == codes.Internal {
				require.Equal(t, "internal error", status.Convert(err).Message())
			}
		})
	}
}

func TestGetOrderContext(t *testing.T) {
	client := newTestClient(t, stubOrderService{value: order.Order{ID: 42}})
	req := &ordersv1.GetOrderRequest{Id: 42}

	t.Run("Canceled", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := client.GetOrder(ctx, req)
		require.Equal(t, codes.Canceled, status.Code(err))
		require.Equal(t, codes.Canceled, status.Code(mapError(ctx.Err())))
	})

	t.Run("DeadlineExceeded", func(t *testing.T) {
		ctx, cancel := context.WithTimeout(context.Background(), -time.Second)
		defer cancel()

		_, err := client.GetOrder(ctx, req)
		require.Equal(t, codes.DeadlineExceeded, status.Code(err))
		require.Equal(t, codes.DeadlineExceeded, status.Code(mapError(ctx.Err())))
	})
}
