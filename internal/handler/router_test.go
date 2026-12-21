package handler_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"example.com/order-service/internal/handler"
	"example.com/order-service/internal/order"
	"example.com/order-service/internal/service"
	"github.com/stretchr/testify/require"
)

type repository struct {
	stored  order.Order
	listErr error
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

func (r *repository) ListOrders(ctx context.Context) ([]order.Order, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if r.listErr != nil {
		return nil, r.listErr
	}
	if r.stored.ID == 0 {
		return []order.Order{}, nil
	}

	return []order.Order{r.stored}, nil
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

func TestOrdersHTTP(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	repo := &repository{}
	router := handler.NewRouter(service.NewOrderService(repo, logger, submitter{}), logger)

	check := func(method, path, body string, status int, want string) {
		t.Helper()

		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()

		router.ServeHTTP(rec, req)

		require.Equal(t, status, rec.Code, "%s %s: %s", method, path, rec.Body)
		require.Equal(t, "application/json", rec.Header().Get("Content-Type"))
		require.NotEmpty(t, rec.Header().Get("X-Request-ID"))
		require.JSONEq(t, want, rec.Body.String(), "%s %s", method, path)
	}

	const orders = "/api/v1/orders"
	const input = `{"items":[{"name":"keyboard","quantity":2,"price":500}]}`
	const created = `{"id":7,"items":[{"name":"keyboard","quantity":2,"price":500}],"total_price":1000,"status":"new","created_at":"2026-01-01T00:00:00Z"}`

	processing := strings.Replace(created, `"new"`, `"processing"`, 1)

	check("GET", "/health", "", 200, `{"status":"ok"}`)
	check("POST", orders, `{`, 400, `{"error":"invalid JSON body","code":"INVALID_JSON"}`)
	check("POST", orders, `{"items":[]}`, 400, `{"error":"invalid order","code":"INVALID_ORDER"}`)
	check("GET", orders, "", 200, "[]")
	check("POST", orders, input, 201, created)
	check("GET", orders, "", 200, "["+created+"]")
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
