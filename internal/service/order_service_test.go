package service_test

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"testing"
	"time"

	"example.com/order-service/internal/order"
	"example.com/order-service/internal/service"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testRepository struct {
	order.Repository
	orders      []order.Order
	listErr     error
	listParams  *order.ListOrdersParams
	nextCursor  *order.ListOrdersCursor
	createErr   error
	storedOrder order.Order
	getErr      error
	updateErr   error
}

type testPool struct {
	submitted []order.Order
	err       error
}

func (p *testPool) Submit(ctx context.Context, o order.Order) error {
	p.submitted = append(p.submitted, o)
	return p.err
}

func (r *testRepository) GetOrderByID(ctx context.Context, id int64) (order.Order, error) {
	return r.storedOrder, r.getErr
}

func (r *testRepository) UpdateStatus(ctx context.Context, id int64, from, to order.Status) (order.StatusChange, error) {
	if r.updateErr != nil {
		return order.StatusChange{}, r.updateErr
	}

	now := time.Now().UTC()
	r.storedOrder.Status = to
	r.storedOrder.History = append(r.storedOrder.History, order.StatusChange{Status: to, ChangedAt: now})
	return order.StatusChange{
		Status:    to,
		ChangedAt: now,
	}, nil
}

func (r *testRepository) CreateOrder(ctx context.Context, value order.Order) (order.Order, error) {
	now := time.Now().UTC()
	if r.createErr != nil {
		return order.Order{}, r.createErr
	}
	value.ID = 42
	value.CreatedAt = now
	value.History = []order.StatusChange{{Status: "new", ChangedAt: now}}
	return value, nil
}

func (r *testRepository) ListOrders(_ context.Context, params order.ListOrdersParams) (order.ListOrdersResult, error) {
	r.listParams = &params
	return order.ListOrdersResult{Orders: r.orders, NextCursor: r.nextCursor}, r.listErr
}

func TestListOrders(t *testing.T) {
	repositoryErr := errors.New("repository error")

	tests := []struct {
		name    string
		orders  []order.Order
		wantErr error
	}{
		{
			name: "success 1",
			orders: []order.Order{
				{ID: 1, Status: order.StatusNew, TotalPrice: 100},
			},
		},
		{
			name: "success 2",
			orders: []order.Order{
				{ID: 2, Status: order.StatusProcessing, TotalPrice: 200},
				{ID: 1, Status: order.StatusNew, TotalPrice: 100},
			},
		},
		{
			name:   "empty orders",
			orders: []order.Order{},
		},
		{
			name: "nil orders",
		},
		{
			name:    "repository error",
			wantErr: repositoryErr,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			svc := service.NewOrderService(&testRepository{
				orders:  tt.orders,
				listErr: tt.wantErr,
			}, slog.Default(), &testPool{})

			result, err := svc.ListOrders(ctx, order.ListOrdersParams{Limit: 20})

			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.orders, result.Orders)
		})
	}
}

func TestCreateOrder(t *testing.T) {
	commitErr := errors.New("commit failed")
	tests := []struct {
		name       string
		input      order.CreateOrderInput
		totalPrice int64
		createErr  error
		wantErr    error
	}{
		{
			name: "success 1",
			input: order.CreateOrderInput{Items: []order.Item{
				{
					Name:     "test item 1",
					Quantity: 1,
					Price:    1,
				},
				{
					Name:     "test item 2",
					Quantity: 2,
					Price:    2,
				},
			},
			},
			totalPrice: 1*1 + 2*2,
			wantErr:    nil,
		},
		{
			name: "success 2",
			input: order.CreateOrderInput{Items: []order.Item{
				{
					Name:     "test item 1",
					Quantity: 12,
					Price:    23,
				},
				{
					Name:     "test item 2",
					Quantity: 21,
					Price:    32,
				},
			},
			},
			totalPrice: 12*23 + 21*32,
			wantErr:    nil,
		},
		{
			name: "success 3",
			input: order.CreateOrderInput{Items: []order.Item{
				{
					Name:     "test item 1",
					Quantity: 4522,
					Price:    73,
				},
				{
					Name:     "test item 2",
					Quantity: 3963,
					Price:    46,
				},
			},
			},
			totalPrice: 4522*73 + 3963*46,
			wantErr:    nil,
		},
		{
			name:      "commit failed",
			input:     order.CreateOrderInput{Items: []order.Item{{Name: "keyboard", Quantity: 2, Price: 500}}},
			createErr: commitErr,
			wantErr:   commitErr,
		},
		{
			name: "total at int64 limit",
			input: order.CreateOrderInput{Items: []order.Item{
				{Name: "first", Quantity: 1, Price: math.MaxInt64 - 1},
				{Name: "second", Quantity: 1, Price: 1},
			}},
			totalPrice: math.MaxInt64,
		},
		{
			name: "mul overflow",
			input: order.CreateOrderInput{Items: []order.Item{
				{Name: "item", Quantity: 2, Price: math.MaxInt64/2 + 1},
			}},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "sum overflow",
			input: order.CreateOrderInput{Items: []order.Item{
				{Name: "first", Quantity: 1, Price: math.MaxInt64},
				{Name: "second", Quantity: 1, Price: 1},
			}},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name:    "order with no items",
			input:   order.CreateOrderInput{Items: []order.Item{}},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name:    "order with nil items",
			input:   order.CreateOrderInput{},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "empty item name 1",
			input: order.CreateOrderInput{Items: []order.Item{
				{
					Name:     "test item 1",
					Quantity: 1,
					Price:    1,
				},
				{
					Name:     "",
					Quantity: 2,
					Price:    2,
				},
			},
			},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "empty item name 2",
			input: order.CreateOrderInput{Items: []order.Item{
				{Name: " \t\n", Quantity: 1, Price: 1},
			}},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "zero quantity",
			input: order.CreateOrderInput{Items: []order.Item{
				{
					Name:     "test item 1",
					Quantity: 1,
					Price:    1,
				},
				{
					Name:     "test item 2",
					Quantity: 0,
					Price:    2,
				},
			},
			},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "negative quantity",
			input: order.CreateOrderInput{Items: []order.Item{
				{
					Name:     "test item 1",
					Quantity: -1,
					Price:    1,
				},
				{
					Name:     "test item 2",
					Quantity: 2,
					Price:    2,
				},
			},
			},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "zero price",
			input: order.CreateOrderInput{Items: []order.Item{
				{
					Name:     "test item 1",
					Quantity: 1,
					Price:    0,
				},
				{
					Name:     "test item 2",
					Quantity: 2,
					Price:    2,
				},
			},
			},
			wantErr: order.ErrInvalidOrder,
		},
		{
			name: "negative price",
			input: order.CreateOrderInput{Items: []order.Item{
				{
					Name:     "test item 1",
					Quantity: 1,
					Price:    1,
				},
				{
					Name:     "test item 2",
					Quantity: 2,
					Price:    -2,
				},
			},
			},
			wantErr: order.ErrInvalidOrder,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			pool := &testPool{}
			svc := service.NewOrderService(&testRepository{createErr: tt.createErr}, slog.Default(), pool)

			o, err := svc.CreateOrder(ctx, tt.input)

			if tt.wantErr != nil {
				assert.Empty(t, pool.submitted)
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, []order.Order{o}, pool.submitted)
			assert.Equal(t, tt.input.Items, o.Items)
			assert.Equal(t, order.StatusNew, o.Status)
			assert.Equal(t, tt.totalPrice, o.TotalPrice)

			require.Equal(t, len(o.History), 1)
			assert.Equal(t, order.StatusNew, o.History[0].Status)
			assert.Equal(t, o.CreatedAt, o.History[0].ChangedAt)
		})
	}
}

func TestUpdateStatus(t *testing.T) {
	repositoryErr := errors.New("repository error")

	tests := []struct {
		name      string
		from      order.Status
		to        order.Status
		getErr    error
		updateErr error
		wantErr   error
	}{
		{
			name: "new to processing",
			from: order.StatusNew,
			to:   order.StatusProcessing,
		},
		{
			name: "new to cancelled",
			from: order.StatusNew,
			to:   order.StatusCancelled,
		},
		{
			name: "processing to completed",
			from: order.StatusProcessing,
			to:   order.StatusCompleted,
		},
		{
			name: "processing to cancelled",
			from: order.StatusProcessing,
			to:   order.StatusCancelled,
		},
		{
			name:    "new to new",
			from:    order.StatusNew,
			to:      order.StatusNew,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "new to completed",
			from:    order.StatusNew,
			to:      order.StatusCompleted,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "processing to new",
			from:    order.StatusProcessing,
			to:      order.StatusNew,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "processing to processing",
			from:    order.StatusProcessing,
			to:      order.StatusProcessing,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "completed to new",
			from:    order.StatusCompleted,
			to:      order.StatusNew,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "completed to processing",
			from:    order.StatusCompleted,
			to:      order.StatusProcessing,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "completed to completed",
			from:    order.StatusCompleted,
			to:      order.StatusCompleted,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "completed to cancelled",
			from:    order.StatusCompleted,
			to:      order.StatusCancelled,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "cancelled to new",
			from:    order.StatusCancelled,
			to:      order.StatusNew,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "cancelled to processing",
			from:    order.StatusCancelled,
			to:      order.StatusProcessing,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "cancelled to completed",
			from:    order.StatusCancelled,
			to:      order.StatusCompleted,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "cancelled to cancelled",
			from:    order.StatusCancelled,
			to:      order.StatusCancelled,
			wantErr: order.ErrInvalidStatusTransition,
		},
		{
			name:    "empty status",
			from:    order.StatusNew,
			to:      "",
			wantErr: order.ErrInvalidStatus,
		},
		{
			name:    "unknown status",
			from:    order.StatusNew,
			to:      "unknown",
			wantErr: order.ErrInvalidStatus,
		},
		{
			name:    "order not found",
			to:      order.StatusProcessing,
			getErr:  order.ErrOrderNotFound,
			wantErr: order.ErrOrderNotFound,
		},
		{
			name:    "get error",
			to:      order.StatusProcessing,
			getErr:  repositoryErr,
			wantErr: repositoryErr,
		},
		{
			name:      "update error",
			from:      order.StatusNew,
			to:        order.StatusProcessing,
			updateErr: repositoryErr,
			wantErr:   repositoryErr,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			firstChange := order.StatusChange{
				Status:    tt.from,
				ChangedAt: time.Date(2026, time.January, 1, 12, 0, 0, 0, time.UTC),
			}
			repo := &testRepository{
				storedOrder: order.Order{
					ID:      1,
					Status:  tt.from,
					History: []order.StatusChange{firstChange},
				},
				getErr:    tt.getErr,
				updateErr: tt.updateErr,
			}
			svc := service.NewOrderService(repo, slog.Default(), &testPool{})

			o, err := svc.UpdateStatus(ctx, 1, tt.to)

			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				assert.Equal(t, tt.from, repo.storedOrder.Status)
				require.Equal(t, len(repo.storedOrder.History), 1)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, int64(1), o.ID)
			assert.Equal(t, tt.to, o.Status)
			assert.Equal(t, o, repo.storedOrder)
			require.Equal(t, len(o.History), 2)
			assert.Equal(t, firstChange, o.History[0])
			assert.Equal(t, tt.to, o.History[1].Status)
		})
	}
}

func TestGetOrderByID(t *testing.T) {
	tests := []struct {
		name    string
		value   order.Order
		wantErr error
	}{
		{
			name:  "existing order",
			value: order.Order{ID: 1, Status: order.StatusNew, TotalPrice: 100},
		},
		{
			name:    "order not found",
			wantErr: order.ErrOrderNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			svc := service.NewOrderService(&testRepository{
				storedOrder: tt.value,
				getErr:      tt.wantErr,
			}, slog.Default(), &testPool{})

			o, err := svc.GetOrderByID(ctx, 1)

			if tt.wantErr != nil {
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.value, o)
		})
	}
}

func TestSubmitFailureKeepsCreatedOrder(t *testing.T) {
	pool := &testPool{err: context.DeadlineExceeded}
	svc := service.NewOrderService(&testRepository{}, slog.Default(), pool)
	created, err := svc.CreateOrder(context.Background(), order.CreateOrderInput{
		Items: []order.Item{{Name: "keyboard", Quantity: 2, Price: 500}},
	})
	require.NoError(t, err)
	require.Equal(t, int64(42), created.ID)
	require.Equal(t, []order.Order{created}, pool.submitted)
}

func TestListOrdersLimits(t *testing.T) {
	for _, limit := range []int{-1, 0, 1, 100, 101} {
		repo := &testRepository{nextCursor: &order.ListOrdersCursor{LastID: 5, LastCreatedAt: time.Unix(100, 0)}}
		svc := service.NewOrderService(repo, slog.Default(), &testPool{})
		params := order.ListOrdersParams{Limit: limit, Cursor: &order.ListOrdersCursor{LastID: 8, LastCreatedAt: time.Unix(200, 0)}}
		result, err := svc.ListOrders(context.Background(), params)
		if limit < 1 || limit > 100 {
			require.ErrorIs(t, err, order.ErrInvalidLimit, "limit=%d", limit)
			require.Nil(t, repo.listParams)
			continue
		}
		require.NoError(t, err)
		require.Equal(t, &params, repo.listParams)
		require.Equal(t, repo.nextCursor, result.NextCursor)
	}
}
