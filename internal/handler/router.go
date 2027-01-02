package handler

import (
	"context"
	"log/slog"
	"net/http"

	_ "example.com/order-service/gen/swagger"
	"example.com/order-service/internal/auth"
	"example.com/order-service/internal/order"
	"github.com/go-chi/chi/v5"
	httpSwagger "github.com/swaggo/http-swagger"
)

type OrderService interface {
	CreateOrder(ctx context.Context, input order.CreateOrderInput) (order.Order, error)
	GetOrderByID(ctx context.Context, id int64) (order.Order, error)
	ListOrders(ctx context.Context, params order.ListOrdersParams) (order.ListOrdersResult, error)
	UpdateStatus(ctx context.Context, id int64, status order.Status) (order.Order, error)
	History(ctx context.Context, id int64) ([]order.StatusChange, error)
}

type Handler struct {
	service      OrderService
	logger       *slog.Logger
	tokens       *auth.Manager
	loginName    string
	passwordHash []byte
}

func NewRouter(
	service OrderService,
	logger *slog.Logger,
	tokens *auth.Manager,
	loginName string,
	passwordHash string,
) http.Handler {
	h := &Handler{
		service:      service,
		logger:       logger,
		tokens:       tokens,
		loginName:    loginName,
		passwordHash: []byte(passwordHash),
	}
	router := chi.NewRouter()
	router.Use(requestIDMiddleware, h.requestLoggingMiddleware, h.recoveryMiddleware)

	router.Get("/health", h.health)
	router.Get("/swagger/*", httpSwagger.Handler(httpSwagger.URL("/swagger/doc.json")))

	router.Post("/api/v1/auth/login", h.login)

	router.Route("/api/v1/orders", func(r chi.Router) {
		r.Use(h.authMiddleware)

		r.Post("/", h.createOrder)
		r.Get("/", h.listOrders)
		r.Get("/{id}", h.getOrderByID)
		r.Patch("/{id}/status", h.updateStatus)
		r.Get("/{id}/history", h.getOrderHistory)
	})

	return router
}

type errorResponse struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}
