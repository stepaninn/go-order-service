package handler

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"example.com/order-service/internal/order"
)

// @Summary Check service health
// @Tags health
// @Produce json
// @Success 200 {object} map[string]string "Service status: status = ok"
// @Router /health [get]
func (h *Handler) health(w http.ResponseWriter, r *http.Request) {
	h.writeJSON(w, r, http.StatusOK, map[string]string{"status": "ok"})
}

// @Summary Create order
// @Description Create order with status new and calculate total price
// @Tags orders
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param input body order.CreateOrderInput true "Items in order"
// @Success 201 {object} order.Order "Order created"
// @Failure 400 {object} errorResponse "Invalid JSON (INVALID_JSON) or invalid order (INVALID_ORDER)"
// @Failure 401 {object} errorResponse "Missing, invalid or expired Bearer token (UNAUTHORIZED)"
// @Failure 500 {object} errorResponse "Internal server error (INTERNAL_ERROR)"
// @Failure 503 {object} errorResponse "Server temporarily unavailable (OPERATION_TIMEOUT)"
// @Router /api/v1/orders [post]
func (h *Handler) createOrder(w http.ResponseWriter, r *http.Request) {
	var input order.CreateOrderInput

	if err := decodeJSON(w, r, &input); err != nil {
		h.writeJSON(w, r, err.status, errorResponse{
			Error: err.message,
			Code:  "INVALID_JSON",
		})
		return
	}

	o, err := h.service.CreateOrder(r.Context(), input)
	if err != nil && h.handleContextError(w, r, err) {
		return
	}
	if errors.Is(err, order.ErrInvalidOrder) {
		h.writeJSON(w, r, http.StatusBadRequest, errorResponse{
			Error: "invalid order",
			Code:  "INVALID_ORDER",
		})
		return
	}

	if err != nil {
		h.logger.ErrorContext(r.Context(), "create order failed", "error", err, "request_id", RequestID(r.Context()))

		h.writeJSON(w, r, http.StatusInternalServerError, errorResponse{
			Error: "internal server error",
			Code:  "INTERNAL_ERROR",
		})
		return
	}

	h.writeJSON(w, r, http.StatusCreated, o)
}

// @Summary Get order by ID
// @Description Return order by its ID
// @Tags orders
// @Security BearerAuth
// @Produce json
// @Param id path int true "Order ID" minimum(1)
// @Success 200 {object} order.Order "Order found"
// @Failure 400 {object} errorResponse "Invalid order ID (INVALID_ID)"
// @Failure 401 {object} errorResponse "Missing, invalid or expired Bearer token (UNAUTHORIZED)"
// @Failure 404 {object} errorResponse "Order not found (ORDER_NOT_FOUND)"
// @Failure 500 {object} errorResponse "Internal server error (INTERNAL_ERROR)"
// @Failure 503 {object} errorResponse "Server temporarily unavailable (OPERATION_TIMEOUT)"
// @Router /api/v1/orders/{id} [get]
func (h *Handler) getOrderByID(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		h.writeJSON(w, r, http.StatusBadRequest, errorResponse{
			Error: "id must be a positive integer",
			Code:  "INVALID_ID",
		})
		return
	}

	o, err := h.service.GetOrderByID(r.Context(), int64(id))
	if err != nil && h.handleContextError(w, r, err) {
		return
	}
	if errors.Is(err, order.ErrOrderNotFound) {
		h.writeJSON(w, r, http.StatusNotFound, errorResponse{
			Error: "order not found",
			Code:  "ORDER_NOT_FOUND",
		})
		return
	}

	if err != nil {
		h.logger.ErrorContext(r.Context(), "get order failed", "error", err, "request_id", RequestID(r.Context()))

		h.writeJSON(w, r, http.StatusInternalServerError, errorResponse{
			Error: "internal server error",
			Code:  "INTERNAL_ERROR",
		})
		return
	}

	h.writeJSON(w, r, http.StatusOK, o)
}

type ListOrdersOutput struct {
	Orders     []order.Order `json:"orders"`
	NextCursor *string       `json:"next_cursor"`
	HasMore    bool          `json:"has_more"`
}

// @Summary List orders
// @Description Orders are sorted by creation time, newest first, then by descending ID
// @Description All supplied filters apply together. Specify each parameter at most once. If both timestamps are supplied, created_from must be earlier than created_to
// @Description Omit cursor for the first page. While has_more is true, pass next_cursor unchanged as cursor and repeat the same filters. You can change limit
// @Tags orders
// @Security BearerAuth
// @Produce json
// @Param limit query int false "Maximum number of orders per page" minimum(1) maximum(100) default(20)
// @Param cursor query string false "Opaque next_cursor from the previous page"
// @Param status query string false "Current order status" Enums(new, processing, completed, cancelled)
// @Param created_from query string false "Include orders created at or after this RFC 3339 timestamp" Format(date-time) example(2026-01-01T00:00:00Z)
// @Param created_to query string false "Include orders created before this RFC 3339 timestamp" Format(date-time) example(2026-02-01T00:00:00Z)
// @Success 200 {object} ListOrdersOutput "Page of orders"
// @Failure 400 {object} errorResponse "Invalid page size (INVALID_LIMIT), invalid filters (INVALID_FILTER), or invalid cursor or filter mismatch (INVALID_CURSOR)"
// @Failure 401 {object} errorResponse "Missing, invalid or expired Bearer token (UNAUTHORIZED)"
// @Failure 500 {object} errorResponse "Internal server error (INTERNAL_ERROR)"
// @Failure 503 {object} errorResponse "Server temporarily unavailable (OPERATION_TIMEOUT)"
// @Router /api/v1/orders [get]
func (h *Handler) listOrders(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()

	limit, err := parseLimit(query)
	if err != nil {
		h.writeJSON(w, r, http.StatusBadRequest, errorResponse{
			Error: "limit must be positive integer",
			Code:  "INVALID_LIMIT",
		})
		return
	}

	filter, err := parseFilter(query)
	if err != nil {
		h.writeJSON(w, r, http.StatusBadRequest, errorResponse{
			Error: "invalid filter",
			Code:  "INVALID_FILTER",
		})
		return
	}

	requestCursor, err := parseCursor(query, filter)
	if err != nil {
		h.writeJSON(w, r, http.StatusBadRequest, errorResponse{
			Error: "invalid cursor",
			Code:  "INVALID_CURSOR",
		})
		return
	}

	params := order.ListOrdersParams{
		Limit:  limit,
		Cursor: requestCursor,
		Filter: filter,
	}

	result, err := h.service.ListOrders(r.Context(), params)
	if err != nil && h.handleContextError(w, r, err) {
		return
	}
	if errors.Is(err, order.ErrInvalidLimit) {
		h.writeJSON(w, r, http.StatusBadRequest, errorResponse{
			Error: fmt.Sprintf("limit must be beetween 1 and %d", order.MaxPageLimit),
			Code:  "INVALID_LIMIT",
		})
		return
	}
	if errors.Is(err, order.ErrInvalidFilter) {
		h.writeJSON(w, r, http.StatusBadRequest, errorResponse{
			Error: "invalid filter",
			Code:  "INVALID_FILTER",
		})
		return
	}
	if err != nil {
		h.logger.ErrorContext(r.Context(), "list orders failed", "error", err, "request_id", RequestID(r.Context()))

		h.writeJSON(w, r, http.StatusInternalServerError, errorResponse{
			Error: "internal server error",
			Code:  "INTERNAL_ERROR",
		})
		return
	}

	nextCursor := result.NextCursor

	var encodedNextCursor string
	if nextCursor != nil {
		nextPageToken := pageToken{
			Cursor: *nextCursor,
			Filter: filter,
		}
		encodedNextCursor, err = encodePageToken(nextPageToken)
		if err != nil {
			h.logger.ErrorContext(r.Context(), "encode cursos failed", "error", err, "request_id", RequestID(r.Context()))

			h.writeJSON(w, r, http.StatusInternalServerError, errorResponse{
				Error: "internal server error",
				Code:  "INTERNAL_ERROR",
			})
			return
		}
	}

	var output ListOrdersOutput
	output.Orders = result.Orders
	if encodedNextCursor != "" {
		output.NextCursor = &encodedNextCursor
	}
	output.HasMore = result.NextCursor != nil
	h.writeJSON(w, r, http.StatusOK, output)
}

func parseLimit(query url.Values) (int, error) {
	if values, ok := query["limit"]; ok {
		if len(values) > 1 {
			return 0, errors.New("limit must be specified once")
		}

		limit, err := strconv.Atoi(values[0])
		if err != nil {
			return 0, fmt.Errorf("parse limit: %w", err)
		}

		return limit, nil
	}

	return order.DefaultPageLimit, nil
}

func parseFilter(query url.Values) (order.Filter, error) {
	var res order.Filter

	if values, ok := query["status"]; ok {
		if len(values) > 1 {
			return order.Filter{}, errors.New("status must be specified once")
		}
		status := order.Status(values[0])
		res.Status = &status
	}

	if values, ok := query["created_from"]; ok {
		if len(values) > 1 {
			return order.Filter{}, errors.New("created_from must be specified once")
		}
		t, err := time.Parse(time.RFC3339, values[0])
		if err != nil {
			return order.Filter{}, fmt.Errorf("parse created_from: %w", err)
		}
		res.CreatedFrom = &t
	}

	if values, ok := query["created_to"]; ok {
		if len(values) > 1 {
			return order.Filter{}, errors.New("created_to must be specified once")
		}
		t, err := time.Parse(time.RFC3339, values[0])
		if err != nil {
			return order.Filter{}, fmt.Errorf("parse created_to: %w", err)
		}
		res.CreatedTo = &t
	}

	return res, nil
}

// @Summary Update order status
// @Description Allowed transitions: new to processing or cancelled; processing to completed or cancelled. Completed and cancelled are final statuses.
// @Tags orders
// @Security BearerAuth
// @Accept json
// @Produce json
// @Param id path int true "Order ID" minimum(1)
// @Param input body order.UpdateStatusInput true "New order status"
// @Success 200 {object} order.Order "Order updated"
// @Failure 400 {object} errorResponse "Invalid ID (INVALID_ID), JSON (INVALID_JSON) or status (INVALID_STATUS)"
// @Failure 401 {object} errorResponse "Missing, invalid or expired Bearer token (UNAUTHORIZED)"
// @Failure 404 {object} errorResponse "Order not found (ORDER_NOT_FOUND)"
// @Failure 409 {object} errorResponse "Status transition is not allowed (INVALID_STATUS_TRANSITION)"
// @Failure 500 {object} errorResponse "Internal server error (INTERNAL_ERROR)"
// @Failure 503 {object} errorResponse "Server temporarily unavailable (OPERATION_TIMEOUT)"
// @Router /api/v1/orders/{id}/status [patch]
func (h *Handler) updateStatus(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		h.writeJSON(w, r, http.StatusBadRequest, errorResponse{
			Error: "id must be a positive integer",
			Code:  "INVALID_ID",
		})
		return
	}

	var input order.UpdateStatusInput

	if err := decodeJSON(w, r, &input); err != nil {
		h.writeJSON(w, r, err.status, errorResponse{
			Error: err.message,
			Code:  "INVALID_JSON",
		})
		return
	}

	o, err := h.service.UpdateStatus(r.Context(), int64(id), input.Status)
	if err != nil && h.handleContextError(w, r, err) {
		return
	}
	if errors.Is(err, order.ErrOrderNotFound) {
		h.writeJSON(w, r, http.StatusNotFound, errorResponse{
			Error: "order not found",
			Code:  "ORDER_NOT_FOUND",
		})
		return
	}

	if errors.Is(err, order.ErrInvalidStatus) {
		h.writeJSON(w, r, http.StatusBadRequest, errorResponse{
			Error: "invalid status",
			Code:  "INVALID_STATUS",
		})
		return
	}

	if errors.Is(err, order.ErrInvalidStatusTransition) {
		h.writeJSON(w, r, http.StatusConflict, errorResponse{
			Error: "status transition is not allowed",
			Code:  "INVALID_STATUS_TRANSITION",
		})
		return
	}

	if err != nil {
		h.logger.ErrorContext(r.Context(), "update status failed", "error", err, "request_id", RequestID(r.Context()))

		h.writeJSON(w, r, http.StatusInternalServerError, errorResponse{
			Error: "internal server error",
			Code:  "INTERNAL_ERROR",
		})
		return
	}

	h.writeJSON(w, r, http.StatusOK, o)
}

// @Summary Get order history
// @Description Return status changes in chronological order
// @Tags orders
// @Security BearerAuth
// @Produce json
// @Param id path int true "Order ID" minimum(1)
// @Success 200 {array} order.StatusChange "Order history"
// @Failure 400 {object} errorResponse "Invalid order ID (INVALID_ID)"
// @Failure 401 {object} errorResponse "Missing, invalid or expired Bearer token (UNAUTHORIZED)"
// @Failure 404 {object} errorResponse "Order not found (ORDER_NOT_FOUND)"
// @Failure 500 {object} errorResponse "Internal server error (INTERNAL_ERROR)"
// @Failure 503 {object} errorResponse "Server temporarily unavailable (OPERATION_TIMEOUT)"
// @Router /api/v1/orders/{id}/history [get]
func (h *Handler) getOrderHistory(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.Atoi(r.PathValue("id"))
	if err != nil || id <= 0 {
		h.writeJSON(w, r, http.StatusBadRequest, errorResponse{
			Error: "id must be a positive integer",
			Code:  "INVALID_ID",
		})
		return
	}

	history, err := h.service.History(r.Context(), int64(id))
	if err != nil && h.handleContextError(w, r, err) {
		return
	}
	if errors.Is(err, order.ErrOrderNotFound) {
		h.writeJSON(w, r, http.StatusNotFound, errorResponse{
			Error: "order not found",
			Code:  "ORDER_NOT_FOUND",
		})
		return
	}

	if err != nil {
		h.logger.ErrorContext(r.Context(), "get order history failed", "error", err, "request_id", RequestID(r.Context()))

		h.writeJSON(w, r, http.StatusInternalServerError, errorResponse{
			Error: "internal server error",
			Code:  "INTERNAL_ERROR",
		})
		return
	}

	h.writeJSON(w, r, http.StatusOK, history)
}

func (h *Handler) handleContextError(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case errors.Is(r.Context().Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		h.logger.Warn("operation timeout", "request_id", RequestID(r.Context()))

		h.writeJSON(w, r, http.StatusServiceUnavailable, errorResponse{
			Error: "service unavailable",
			Code:  "OPERATION_TIMEOUT",
		})

		return true
	case errors.Is(r.Context().Err(), context.Canceled) || errors.Is(err, context.Canceled):
		h.logger.Warn("request cancelled", "request_id", RequestID(r.Context()))
		return true
	}
	return false
}
