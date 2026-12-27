package postgres

import (
	"context"
	"testing"
	"time"

	"example.com/order-service/internal/order"
	"github.com/stretchr/testify/require"
)

func TestListOrdersFilters(t *testing.T) {
	repo, _ := openTestRepository(t)
	ctx := context.Background()

	_, err := repo.DB().ExecContext(ctx, `
		INSERT INTO orders (created_at, status) VALUES
			('2026-01-01 00:00:00+00', 'new'),
			('2026-01-02 00:00:00+00', 'new'),
			('2026-01-03 00:00:00+00', 'completed'),
			('2026-01-04 00:00:00+00', 'new'),
			('2026-01-05 00:00:00+00', 'new');
	`)
	require.NoError(t, err)

	from := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	to := time.Date(2026, 1, 5, 0, 0, 0, 0, time.UTC)
	completed, cancelled := order.StatusCompleted, order.StatusCancelled

	for _, tt := range []struct {
		name   string
		filter order.Filter
		want   []int64
	}{
		{"status", order.Filter{Status: &completed}, []int64{3}},
		{"no matches", order.Filter{Status: &cancelled}, []int64{}},
		{"created_from", order.Filter{CreatedFrom: &from}, []int64{5, 4, 3, 2}},
		{"created_to", order.Filter{CreatedTo: &to}, []int64{4, 3, 2, 1}},
		{"time range", order.Filter{CreatedFrom: &from, CreatedTo: &to}, []int64{4, 3, 2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			page, err := repo.ListOrders(ctx, order.ListOrdersParams{Limit: 20, Filter: tt.filter})
			require.NoError(t, err)
			require.NotNil(t, page.Orders)
			require.Len(t, page.Orders, len(tt.want))
			require.Nil(t, page.NextCursor)

			for i, id := range tt.want {
				require.Equal(t, id, page.Orders[i].ID)
			}
		})
	}

	t.Run("filters with cursor", func(t *testing.T) {
		status := order.StatusNew
		params := order.ListOrdersParams{
			Limit:  1,
			Filter: order.Filter{Status: &status, CreatedFrom: &from, CreatedTo: &to},
		}
		first, err := repo.ListOrders(ctx, params)
		require.NoError(t, err)
		require.Len(t, first.Orders, 1)
		require.Equal(t, int64(4), first.Orders[0].ID)
		require.NotNil(t, first.NextCursor)

		params.Cursor = first.NextCursor
		params.Limit = 2
		last, err := repo.ListOrders(ctx, params)
		require.NoError(t, err)
		require.Len(t, last.Orders, 1)
		require.Equal(t, int64(2), last.Orders[0].ID)
		require.Nil(t, last.NextCursor)
	})
}
