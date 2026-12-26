package postgres

import (
	"context"
	"fmt"
	"testing"

	"example.com/order-service/internal/order"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestListOrders(t *testing.T) {
	repo, _ := openTestRepository(t)
	ctx := context.Background()

	_, err := repo.DB().ExecContext(ctx, `
		INSERT INTO orders (created_at, total_price, status) VALUES
			('2025-01-02', 300, 'new'),
			('2025-01-01', 0, 'new'),
			('2025-01-01', 800, 'completed');
		INSERT INTO items (order_id, name, quantity, price) VALUES
			(3, 'adapter', 2, 200),
			(1, 'cable', 3, 100),
			(3, 'mouse', 1, 200),
			(3, 'mouse', 1, 200);
		INSERT INTO history (order_id, status, changed_at) VALUES
			(3, 'processing', '2025-01-01 01:00'),
			(1, 'new', '2025-01-02'),
			(3, 'new', '2025-01-01'),
			(3, 'completed', '2025-01-01 01:00');
	`)
	require.NoError(t, err)

	got, err := repo.ListOrders(ctx, order.ListOrdersParams{Limit: 20})
	require.NoError(t, err)
	require.Nil(t, got.NextCursor)
	require.Len(t, got.Orders, 3)
	assert.Equal(t, int64(2), got.Orders[2].ID)
	assert.Empty(t, got.Orders[2].Items)
	assert.Empty(t, got.Orders[2].History)

	second, err := repo.GetOrderByID(ctx, 3)
	require.NoError(t, err)
	first, err := repo.GetOrderByID(ctx, 1)
	require.NoError(t, err)

	assert.Equal(t, second, got.Orders[1])
	assert.Equal(t, first, got.Orders[0])
}

func TestListOrdersCanceled(t *testing.T) {
	repo, _ := openTestRepository(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := repo.ListOrders(ctx, order.ListOrdersParams{Limit: 20})
	require.ErrorIs(t, err, context.Canceled)
}

type selectCounter struct {
	count int
}

func (*selectCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryStartData) context.Context {
	return ctx
}

func (c *selectCounter) TraceQueryEnd(_ context.Context, _ *pgx.Conn, data pgx.TraceQueryEndData) {
	if data.CommandTag.Select() {
		c.count++
	}
}

func TestListOrdersQueryCount(t *testing.T) {
	setup, cfg := openTestRepository(t)
	ctx := context.Background()

	conn, err := pgx.ParseConfig(cfg.DatabaseURL)
	require.NoError(t, err)
	counter := &selectCounter{}
	conn.Tracer = counter
	db := sqlx.NewDb(stdlib.OpenDB(*conn), "pgx")
	defer db.Close()
	repo := &OrderRepository{db: db, queryTimeout: cfg.DBQueryTimeout}

	empty, err := repo.ListOrders(ctx, order.ListOrdersParams{Limit: 20})
	require.NoError(t, err)
	assert.Equal(t, []order.Order{}, empty.Orders)
	assert.Nil(t, empty.NextCursor)
	assert.Equal(t, 1, counter.count)

	for i := 1; i <= 3; i++ {
		_, err := setup.CreateOrder(ctx, sampleOrder())
		require.NoError(t, err)

		counter.count = 0
		orders, err := repo.ListOrders(ctx, order.ListOrdersParams{Limit: 20})
		require.NoError(t, err)
		require.Len(t, orders.Orders, i)
		assert.Equal(t, 3, counter.count, "orders: %d", i)
	}

	params := order.ListOrdersParams{Limit: 2}
	for _, size := range []int{2, 1} {
		counter.count = 0
		page, err := repo.ListOrders(ctx, params)
		require.NoError(t, err)
		require.Len(t, page.Orders, size)
		require.Equal(t, 3, counter.count)
		for _, got := range page.Orders {
			want, err := setup.GetOrderByID(ctx, got.ID)
			require.NoError(t, err)
			require.Equal(t, want, got)
		}
		params.Cursor = page.NextCursor
	}
	require.Nil(t, params.Cursor)
}

func TestListOrdersPages(t *testing.T) {
	repo, _ := openTestRepository(t)
	ctx := context.Background()

	_, err := repo.DB().ExecContext(ctx, `
		INSERT INTO orders (created_at) VALUES
		('2026-01-01 12:00:00.123455+00'),
		('2026-01-01 12:00:00.123456+00'),
		('2026-01-01 12:00:00.123455+00'),
		('2026-01-01 12:00:00.123454+00'),
		('2026-01-01 12:00:00.123455+00'),
		('2026-01-01 12:00:00.123453+00');
 	`)
	require.NoError(t, err)

	want := []int64{2, 5, 3, 1, 4, 6}
	for _, limit := range []int{1, 2, 3, 4, 6, 100} {
		t.Run(fmt.Sprintf("limit=%d", limit), func(t *testing.T) {
			params := order.ListOrdersParams{Limit: limit}
			for start := 0; start < len(want); start += limit {
				page, err := repo.ListOrders(ctx, params)
				require.NoError(t, err)

				end := min(start+limit, len(want))
				require.Len(t, page.Orders, end-start)

				for i, o := range page.Orders {
					require.Equal(t, want[start+i], o.ID)
				}
				if end == len(want) {
					require.Nil(t, page.NextCursor)
					break
				}

				last := page.Orders[len(page.Orders)-1]
				require.NotNil(t, page.NextCursor)
				require.Equal(t, last.ID, page.NextCursor.LastID)
				require.True(t, last.CreatedAt.Equal(page.NextCursor.LastCreatedAt))
				params.Cursor = page.NextCursor
			}
		})
	}
}

func TestListOrdersAfterBoundaryDeleted(t *testing.T) {
	repo, _ := openTestRepository(t)
	ctx := context.Background()
	_, err := repo.DB().ExecContext(ctx, `INSERT INTO orders (created_at) VALUES ('2026-01-01'),('2026-01-02'),('2026-01-03')`)
	require.NoError(t, err)

	first, err := repo.ListOrders(ctx, order.ListOrdersParams{Limit: 2})
	require.NoError(t, err)

	require.NotNil(t, first.NextCursor)
	require.Equal(t, int64(2), first.NextCursor.LastID)

	_, err = repo.DB().ExecContext(ctx, `DELETE FROM orders WHERE id=2; INSERT INTO orders (created_at) VALUES ('2026-01-04')`)
	require.NoError(t, err)

	last, err := repo.ListOrders(ctx, order.ListOrdersParams{Limit: 2, Cursor: first.NextCursor})
	require.NoError(t, err)

	require.Len(t, last.Orders, 1)
	require.Equal(t, int64(1), last.Orders[0].ID)
	require.Nil(t, last.NextCursor)
}
