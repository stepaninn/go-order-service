package postgres

import (
	"context"
	"testing"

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

	got, err := repo.ListOrders(ctx)
	require.NoError(t, err)
	require.Len(t, got, 3)
	assert.Equal(t, int64(2), got[0].ID)
	assert.Empty(t, got[0].Items)
	assert.Empty(t, got[0].History)

	second, err := repo.GetOrderByID(ctx, 3)
	require.NoError(t, err)
	third, err := repo.GetOrderByID(ctx, 1)
	require.NoError(t, err)

	assert.Equal(t, second, got[1])
	assert.Equal(t, third, got[2])
}

func TestListOrdersCanceled(t *testing.T) {
	repo, _ := openTestRepository(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := repo.ListOrders(ctx)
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

	empty, err := repo.ListOrders(ctx)
	require.NoError(t, err)
	assert.Empty(t, empty)
	assert.Equal(t, 1, counter.count)

	for i := 1; i <= 3; i++ {
		_, err := setup.CreateOrder(ctx, sampleOrder())
		require.NoError(t, err)

		counter.count = 0
		orders, err := repo.ListOrders(ctx)
		require.NoError(t, err)
		require.Len(t, orders, i)
		assert.Equal(t, 3, counter.count, "orders: %d", i)
	}
}
