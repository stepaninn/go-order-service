package postgres

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"example.com/order-service/internal/auth"
	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/service"
	"github.com/stretchr/testify/require"
)

func TestListOrdersFilters(t *testing.T) {
	repo, _ := openTestRepository(t)
	_, err := repo.DB().Exec(`
		INSERT INTO orders (created_at, status) VALUES
			('2026-01-01 00:00:00+00', 'new'),
			('2026-01-02 00:00:00+00', 'new'),
			('2026-01-03 00:00:00+00', 'completed'),
			('2026-01-04 00:00:00+00', 'new'),
			('2026-01-05 00:00:00+00', 'new');
	`)
	require.NoError(t, err)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	tokens, err := auth.NewManager("01234567890123456789012345678901", 15*time.Minute, "order-service")
	require.NoError(t, err)
	token, err := tokens.Issue("student")
	require.NoError(t, err)
	router := handler.NewRouter(service.NewOrderService(repo, logger, nil), logger, tokens, "student", "")

	get := func(t *testing.T, query string, status int) handler.ListOrdersOutput {
		t.Helper()

		req := httptest.NewRequest(http.MethodGet, "/api/v1/orders?"+query, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, status, rec.Code, rec.Body.String())

		var page handler.ListOrdersOutput
		if status == http.StatusOK {
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &page))
		}
		return page
	}

	const from = "created_from=2026-01-02T00:00:00Z"
	const to = "created_to=2026-01-05T00:00:00Z"
	for _, tt := range []struct {
		query string
		want  []int64
	}{
		{"status=completed", []int64{3}},
		{"status=cancelled", []int64{}},
		{from, []int64{5, 4, 3, 2}},
		{to, []int64{4, 3, 2, 1}},
		{from + "&" + to, []int64{4, 3, 2}},
	} {
		t.Run(tt.query, func(t *testing.T) {
			page := get(t, tt.query, 200)
			require.NotNil(t, page.Orders)
			require.Len(t, page.Orders, len(tt.want))

			for i, id := range tt.want {
				require.Equal(t, id, page.Orders[i].ID)
			}
			require.False(t, page.HasMore)
			require.Nil(t, page.NextCursor)
		})
	}

	t.Run("filters with cursor", func(t *testing.T) {
		const query = "status=new&" + from + "&" + to
		first := get(t, query+"&limit=1", 200)
		require.Len(t, first.Orders, 1)
		require.Equal(t, int64(4), first.Orders[0].ID)
		require.True(t, first.HasMore)
		require.NotNil(t, first.NextCursor)

		last := get(t, query+"&limit=2&cursor="+*first.NextCursor, 200)
		require.Len(t, last.Orders, 1)
		require.Equal(t, int64(2), last.Orders[0].ID)
		require.False(t, last.HasMore)
		require.Nil(t, last.NextCursor)

		get(t, "status=completed&"+from+"&"+to+"&cursor="+*first.NextCursor, 400)
	})
}
