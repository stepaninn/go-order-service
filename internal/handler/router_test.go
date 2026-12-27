package handler_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/order-service/internal/auth"
	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/order"
	"example.com/order-service/internal/service"
	"github.com/stretchr/testify/require"
	"golang.org/x/crypto/bcrypt"
)

type repository struct {
	stored      order.Order
	listErr     error
	listSubject string
	listParams  *order.ListOrdersParams
	nextCursor  *order.ListOrdersCursor
}

func (r *repository) CreateOrder(_ context.Context, o order.Order) (order.Order, error) {
	o.ID = 7
	o.CreatedAt = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	o.History = []order.StatusChange{{Status: o.Status, ChangedAt: o.CreatedAt}}
	r.stored = o

	return o, nil
}

func (r *repository) GetOrderByID(_ context.Context, id int64) (order.Order, error) {
	if id != r.stored.ID {
		return order.Order{}, order.ErrOrderNotFound
	}

	return r.stored, nil
}

func (r *repository) ListOrders(ctx context.Context, params order.ListOrdersParams) (order.ListOrdersResult, error) {
	r.listParams = &params
	r.listSubject, _ = handler.SubjectFromContext(ctx)
	if ctx.Err() != nil {
		return order.ListOrdersResult{}, ctx.Err()
	}
	if r.listErr != nil {
		return order.ListOrdersResult{}, r.listErr
	}
	if r.stored.ID == 0 {
		return order.ListOrdersResult{Orders: []order.Order{}}, nil
	}

	return order.ListOrdersResult{Orders: []order.Order{r.stored}, NextCursor: r.nextCursor}, nil
}

func (r *repository) UpdateStatus(_ context.Context, id int64, from, to order.Status) (order.StatusChange, error) {
	if id != r.stored.ID || from != r.stored.Status {
		return order.StatusChange{}, order.ErrInvalidStatusTransition
	}

	change := order.StatusChange{Status: to, ChangedAt: r.stored.CreatedAt.Add(time.Minute)}
	r.stored.Status = to
	r.stored.History = append(r.stored.History, change)

	return change, nil
}

type submitter struct{}

func (submitter) Submit(context.Context, order.Order) error { return nil }

func newTestRouter(t *testing.T, repo *repository) (http.Handler, *auth.Manager) {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	tokens, err := auth.NewManager("01234567890123456789012345678901", 15*time.Minute, "order-service")
	require.NoError(t, err)
	hash, err := bcrypt.GenerateFromPassword([]byte("test-password"), bcrypt.MinCost)
	require.NoError(t, err)

	orders := service.NewOrderService(repo, logger, submitter{})
	return handler.NewRouter(orders, logger, tokens, "student", string(hash)), tokens
}

func TestOrdersHTTP(t *testing.T) {
	repo := &repository{}
	router, tokens := newTestRouter(t, repo)
	token, err := tokens.Issue("student")
	require.NoError(t, err)

	const orders = "/api/v1/orders"
	check := func(method, path, body string, status int, want string) {
		t.Helper()

		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		if strings.HasPrefix(path, orders) {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		require.Equal(t, status, rec.Code, "%s %s: %s", method, path, rec.Body)
		require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		require.NotEmpty(t, rec.Header().Get("X-Request-ID"))
		require.JSONEq(t, want, rec.Body.String(), "%s %s", method, path)
	}

	const input = `{"items":[{"name":"keyboard","quantity":2,"price":500}]}`
	const created = `{"id":7,"items":[{"name":"keyboard","quantity":2,"price":500}],"total_price":1000,"status":"new","created_at":"2026-01-01T00:00:00Z"}`

	processing := strings.Replace(created, `"new"`, `"processing"`, 1)

	check("GET", "/health", "", 200, `{"status":"ok"}`)
	check("POST", orders, `{`, 400, `{"error":"invalid JSON body","code":"INVALID_JSON"}`)
	check("POST", orders, `{"items":[]}`, 400, `{"error":"invalid order","code":"INVALID_ORDER"}`)
	check("GET", orders, "", 200, `{"orders":[],"next_cursor":null,"has_more":false}`)
	check("POST", orders, input, 201, created)
	check("GET", orders, "", 200, `{"orders":[`+created+`],"next_cursor":null,"has_more":false}`)
	check("GET", orders+"/7", "", 200, created)
	check("GET", orders+"/0", "", 400, `{"error":"id must be a positive integer","code":"INVALID_ID"}`)
	check("GET", orders+"/8", "", 404, `{"error":"order not found","code":"ORDER_NOT_FOUND"}`)
	check("PATCH", orders+"/7/status", `{"status":"unknown"}`, 400, `{"error":"invalid status","code":"INVALID_STATUS"}`)
	check("PATCH", orders+"/7/status", `{"status":"processing"}`, 200, processing)
	check("PATCH", orders+"/7/status", `{"status":"new"}`, 409,
		`{"error":"status transition is not allowed","code":"INVALID_STATUS_TRANSITION"}`,
	)
	check("GET", orders+"/7/history", "", 200,
		`[{"status":"new","changed_at":"2026-01-01T00:00:00Z"}, {"status":"processing","changed_at":"2026-01-01T00:01:00Z"}]`,
	)

	repo.listErr = errors.New("SQL: permission denied for table orders")
	check("GET", orders, "", 500, `{"error":"internal server error","code":"INTERNAL_ERROR"}`)
	repo.listErr = context.DeadlineExceeded
	check("GET", orders, "", 503, `{"error":"service unavailable","code":"OPERATION_TIMEOUT"}`)
}

func TestLoginHTTP(t *testing.T) {
	repo := &repository{}
	router, _ := newTestRouter(t, repo)
	login := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/api/v1/auth/login", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		return rec
	}

	for _, tc := range []struct{ name, body string }{
		{"wrong login", `{"login":"other","password":"test-password"}`},
		{"wrong password", `{"login":"student","password":"wrong"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := login(tc.body)
			require.Equal(t, http.StatusUnauthorized, rec.Code)
			require.JSONEq(t, `{"error":"invalid credentials","code":"INVALID_CREDENTIALS"}`, rec.Body.String())
		})
	}

	t.Run("invalid JSON", func(t *testing.T) {
		rec := login("{")
		require.Equal(t, http.StatusBadRequest, rec.Code)
		require.JSONEq(t, `{"error":"invalid JSON body","code":"INVALID_JSON"}`, rec.Body.String())
	})

	t.Run("access orders with issued token", func(t *testing.T) {
		rec := login(`{"login":"student","password":"test-password"}`)
		require.Equal(t, http.StatusOK, rec.Code)

		var result struct {
			AccessToken string `json:"access_token"`
			TokenType   string `json:"token_type"`
			ExpiresIn   int64  `json:"expires_in"`
		}

		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &result))
		require.NotEmpty(t, result.AccessToken)
		require.Equal(t, "Bearer", result.TokenType)
		require.Equal(t, int64(900), result.ExpiresIn)

		req := httptest.NewRequest("GET", "/api/v1/orders", nil)
		req.Header.Set("Authorization", "Bearer "+result.AccessToken)
		rec = httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		require.Equal(t, http.StatusOK, rec.Code)
		require.JSONEq(t, `{"orders":[],"next_cursor":null,"has_more":false}`, rec.Body.String())
		require.Equal(t, "student", repo.listSubject)
	})
}

func TestOrdersRequireJWT(t *testing.T) {
	router, tokens := newTestRouter(t, &repository{})
	token, err := tokens.Issue("student")
	require.NoError(t, err)

	for _, tc := range []struct{ method, path, header string }{
		{"GET", "/api/v1/orders", ""},
		{"POST", "/api/v1/orders", ""},
		{"GET", "/api/v1/orders/7", ""},
		{"PATCH", "/api/v1/orders/7/status", ""},
		{"GET", "/api/v1/orders/7/history", ""},
		{"GET", "/api/v1/orders", "Basic " + token},
		{"GET", "/api/v1/orders", "Bearer"},
		{"GET", "/api/v1/orders", "Bearer " + token + "extra"},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			req := httptest.NewRequest(tc.method, tc.path, nil)
			if tc.header != "" {
				req.Header.Set("Authorization", tc.header)
			}
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)
			require.Equal(t, http.StatusUnauthorized, rec.Code)
			require.JSONEq(t, `{"error":"unauthorized","code":"UNAUTHORIZED"}`, rec.Body.String())
		})
	}
}

func TestListOrdersPaginationHTTP(t *testing.T) {
	repo := &repository{}
	router, tokens := newTestRouter(t, repo)
	token, err := tokens.Issue("student")
	require.NoError(t, err)

	get := func(t *testing.T, query string, status int) []byte {
		t.Helper()

		req := httptest.NewRequest(http.MethodGet, "/api/v1/orders"+query, nil)

		req.Header.Set("Authorization", "Bearer "+token)

		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)

		require.Equal(t, status, rec.Code, rec.Body.String())

		return rec.Body.Bytes()
	}

	t.Run("round trip", func(t *testing.T) {
		stamp := time.Date(2026, 1, 1, 12, 30, 0, 123456000, time.UTC)
		first := &order.ListOrdersCursor{LastID: 7, LastCreatedAt: stamp}
		repo.stored = order.Order{ID: 7, CreatedAt: stamp}
		repo.nextCursor = first

		var page struct {
			Orders []order.Order `json:"orders"`
			Next   string        `json:"next_cursor"`
			More   bool          `json:"has_more"`
		}

		body := get(t, "", 200)
		err := json.Unmarshal(body, &page)
		require.NoError(t, err)

		require.Equal(t, &order.ListOrdersParams{Limit: 20}, repo.listParams)
		require.Len(t, page.Orders, 1)

		require.Equal(t, int64(7), page.Orders[0].ID)
		require.True(t, page.More)
		require.NotEmpty(t, page.Next)

		_, err = base64.RawURLEncoding.DecodeString(page.Next)
		require.NoError(t, err)

		repo.nextCursor = nil
		repo.stored = order.Order{}
		body = get(t, "?limit=1&cursor="+page.Next, 200)

		require.Equal(t, &order.ListOrdersParams{Limit: 1, Cursor: first}, repo.listParams)
		require.JSONEq(t, `{"orders":[],"next_cursor":null,"has_more":false}`, string(body))
	})

	t.Run("cursor with different status", func(t *testing.T) {
		stamp := time.Date(2026, 1, 4, 0, 0, 0, 0, time.UTC)
		repo.stored = order.Order{ID: 4, CreatedAt: stamp, Status: order.StatusNew}
		repo.nextCursor = &order.ListOrdersCursor{LastID: 4, LastCreatedAt: stamp}

		const dates = "&created_from=2026-01-02T00:00:00Z&created_to=2026-01-05T00:00:00Z"
		var page handler.ListOrdersOutput
		body := get(t, "?status=new"+dates, 200)
		require.NoError(t, json.Unmarshal(body, &page))
		require.NotNil(t, page.NextCursor)

		repo.nextCursor = nil
		get(t, "?status=new"+dates+"&cursor="+*page.NextCursor, 200)
		repo.listParams = nil
		get(t, "?status=completed"+dates+"&cursor="+*page.NextCursor, 400)
		require.Nil(t, repo.listParams)
	})

	encode := func(raw string) string { return base64.RawURLEncoding.EncodeToString([]byte(raw)) }
	for _, query := range []string{"limit=", "limit=abc", "limit=0", "limit=-1", "limit=101", "cursor=", "cursor=***", "cursor=" + encode("{"), "cursor=" + encode("{}"), "cursor=" + encode("null"), "cursor=" + encode(`{"LastID":7}`), "cursor=" + encode(`{"LastID":-1,"LastCreatedAt":"2026-01-01T00:00:00Z"}`)} {
		t.Run(query, func(t *testing.T) {
			repo.listParams = nil
			body := get(t, "?"+query, 400)
			var response struct {
				Code string `json:"code"`
			}
			require.NoError(t, json.Unmarshal(body, &response))
			if strings.HasPrefix(query, "limit") {
				require.Equal(t, "INVALID_LIMIT", response.Code)
			} else {
				require.Equal(t, "INVALID_CURSOR", response.Code)
			}
			require.Nil(t, repo.listParams)
		})
	}
}

func TestListOrdersInvalidFiltersHTTP(t *testing.T) {
	repo := &repository{}
	router, tokens := newTestRouter(t, repo)
	token, err := tokens.Issue("student")
	require.NoError(t, err)

	for _, query := range []string{
		"status=unknown",
		"status=new&status=completed",
		"created_from=yesterday",
		"created_to=2026-01-01",
		"created_from=2026-01-02T00:00:00Z&created_to=2026-01-01T00:00:00Z",
		"created_from=2026-01-01T00:00:00Z&created_to=2026-01-01T00:00:00Z",
	} {
		t.Run(query, func(t *testing.T) {
			repo.listParams = nil
			req := httptest.NewRequest(http.MethodGet, "/api/v1/orders?"+query, nil)
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, req)

			require.Equal(t, http.StatusBadRequest, rec.Code, rec.Body.String())
			require.Nil(t, repo.listParams)
		})
	}
}
