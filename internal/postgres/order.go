package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"example.com/order-service/internal/config"
	"example.com/order-service/internal/order"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/jmoiron/sqlx"
)

type OrderRepository struct {
	db           *sqlx.DB
	queryTimeout time.Duration
}

func NewOrderRepository(ctx context.Context, cfg config.DBConfig) (*OrderRepository, error) {
	db, err := sqlx.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		return nil, err
	}

	db.SetMaxOpenConns(cfg.DBMaxConns)
	db.SetMaxIdleConns(cfg.DBMaxIdleConns)
	db.SetConnMaxLifetime(cfg.DBConnLifetime)

	pingCtx, cancel := context.WithTimeout(ctx, cfg.DBPingTimeout)
	defer cancel()

	if err := db.PingContext(pingCtx); err != nil {
		db.Close()
		return nil, err
	}

	return &OrderRepository{db, cfg.DBQueryTimeout}, nil
}

func cloneOrder(o order.Order) order.Order {
	cloned := o

	if o.Items != nil {
		cloned.Items = make([]order.Item, len(o.Items))
		copy(cloned.Items, o.Items)
	}
	if o.History != nil {
		cloned.History = make([]order.StatusChange, len(o.History))
		copy(cloned.History, o.History)
	}

	return cloned
}

func (r *OrderRepository) Close() error { return r.db.Close() }

func (r *OrderRepository) DB() *sqlx.DB { return r.db }

func (r *OrderRepository) CreateOrder(ctx context.Context, value order.Order) (order.Order, error) {
	const orders_query = `
		INSERT INTO orders (total_price, status)
		VALUES ($1, $2)
		RETURNING id, created_at
	`
	const items_query = `
		INSERT INTO items (order_id, name, quantity, price)
		VALUES ($1, $2, $3, $4)
	`
	const history_query = `
		INSERT INTO history (order_id, changed_at, status)
		VALUES ($1, $2, $3)
	`

	queryCtx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	tx, err := r.db.BeginTxx(queryCtx, nil)
	if err != nil {
		return order.Order{}, err
	}
	defer tx.Rollback()

	orderData := struct {
		ID        int64     `db:"id"`
		CreatedAt time.Time `db:"created_at"`
	}{}

	if err := tx.GetContext(queryCtx, &orderData, orders_query, value.TotalPrice, value.Status); err != nil {

		return order.Order{}, fmt.Errorf("create order: %w", err)
	}

	for i, item := range value.Items {
		if _, err := tx.ExecContext(queryCtx, items_query, orderData.ID, item.Name, item.Quantity, item.Price); err != nil {
			return order.Order{}, fmt.Errorf("insert item %d for order %d: %w", i, orderData.ID, err)
		}
	}

	o := cloneOrder(value)
	o.CreatedAt = orderData.CreatedAt
	o.ID = orderData.ID

	if _, err := tx.ExecContext(queryCtx, history_query, o.ID, o.CreatedAt, o.Status); err != nil {
		return order.Order{}, fmt.Errorf("insert history for order %d: %w", o.ID, err)
	}

	o.History = []order.StatusChange{{Status: o.Status, ChangedAt: o.CreatedAt}}

	if err := tx.Commit(); err != nil {
		return order.Order{}, err
	}

	return o, nil
}

func (r *OrderRepository) GetOrderByID(ctx context.Context, id int64) (order.Order, error) {
	const orders_query = `
		SELECT id, total_price, status, created_at
		FROM orders
		WHERE id = $1
	`
	const items_query = `
		SELECT name, quantity, price
		FROM items
		WHERE order_id = $1
		ORDER BY id
	`
	const history_query = `
		SELECT status, changed_at
		FROM history
		WHERE order_id = $1
		ORDER BY changed_at, id
	`

	queryCtx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	tx, err := r.db.BeginTxx(queryCtx, nil)
	if err != nil {
		return order.Order{}, err
	}
	defer tx.Rollback()

	var o order.Order
	if err := tx.GetContext(queryCtx, &o, orders_query, id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return order.Order{}, order.ErrOrderNotFound
		}
		return order.Order{}, fmt.Errorf("get order %d: %w", id, err)
	}

	if err := tx.SelectContext(queryCtx, &o.Items, items_query, o.ID); err != nil {
		return order.Order{}, fmt.Errorf("get items for order %d: %w", id, err)
	}

	if err := tx.SelectContext(queryCtx, &o.History, history_query, o.ID); err != nil {
		return order.Order{}, fmt.Errorf("get history for order %d: %w", id, err)
	}

	if err := tx.Commit(); err != nil {
		return order.Order{}, err
	}

	return o, nil
}

func (r *OrderRepository) ListOrders(ctx context.Context, params order.ListOrdersParams) (order.ListOrdersResult, error) {
	const orders_query_start = `
		SELECT id, total_price, status, created_at
		FROM orders
	`

	const orders_query_end = `
		ORDER BY created_at DESC, id DESC
		LIMIT $%d
	`
	const items_query = `
		SELECT order_id, name, quantity, price
		FROM items
		WHERE order_id = ANY($1::BIGINT[])
		ORDER BY order_id, id ASC
	`
	const history_query = `
		SELECT order_id, status, changed_at
		FROM history
		WHERE order_id = ANY($1::BIGINT[])
		ORDER BY order_id, changed_at, id ASC
	`

	queryCtx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	tx, err := r.db.BeginTxx(queryCtx, nil)
	if err != nil {
		return order.ListOrdersResult{}, err
	}
	defer tx.Rollback()

	orders := make([]order.Order, 0)
	var result order.ListOrdersResult

	conditions, args := buildConditions(params)

	args = append(args, params.Limit+1)

	var where string
	if len(conditions) != 0 {
		where = " WHERE " + strings.Join(conditions, " AND ")
	}
	query := orders_query_start + where + fmt.Sprintf(orders_query_end, len(args))

	if err := tx.SelectContext(queryCtx, &orders, query, args...); err != nil {
		return order.ListOrdersResult{}, fmt.Errorf("list orders: %w", err)
	}

	if len(orders) == 0 {
		result.Orders = orders
		return result, nil
	}

	if len(orders) > params.Limit {
		o := &orders[params.Limit-1]
		result.NextCursor = &order.ListOrdersCursor{LastCreatedAt: o.CreatedAt, LastID: o.ID}
		orders = orders[:params.Limit]
	}

	ids := make([]int64, len(orders))
	indexByID := make(map[int64]int, len(orders))
	for i, o := range orders {
		ids[i] = o.ID
		indexByID[o.ID] = i
	}

	type itemRow struct {
		OrderID int64 `db:"order_id"`
		order.Item
	}

	items := make([]itemRow, 0)
	if err := tx.SelectContext(queryCtx, &items, items_query, ids); err != nil {
		return order.ListOrdersResult{}, fmt.Errorf("get items: %w", err)
	}

	type historyRow struct {
		OrderID int64 `db:"order_id"`
		order.StatusChange
	}

	history := make([]historyRow, 0)
	if err := tx.SelectContext(queryCtx, &history, history_query, ids); err != nil {
		return order.ListOrdersResult{}, fmt.Errorf("get history: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return order.ListOrdersResult{}, err
	}

	for _, row := range items {
		o := &orders[indexByID[row.OrderID]]
		o.Items = append(o.Items, row.Item)
	}

	for _, row := range history {
		o := &orders[indexByID[row.OrderID]]
		o.History = append(o.History, row.StatusChange)
	}

	result.Orders = orders
	return result, nil
}

func buildConditions(params order.ListOrdersParams) (conditions []string, args []any) {
	if params.Filter.Status != nil {
		args = append(args, *params.Filter.Status)

		conditions = append(
			conditions,
			fmt.Sprintf("status = $%d", len(args)),
		)
	}
	if params.Filter.CreatedFrom != nil {
		args = append(args, *params.Filter.CreatedFrom)

		conditions = append(
			conditions,
			fmt.Sprintf("created_at >= $%d", len(args)),
		)
	}
	if params.Filter.CreatedTo != nil {
		args = append(args, *params.Filter.CreatedTo)

		conditions = append(
			conditions,
			fmt.Sprintf("created_at < $%d", len(args)),
		)
	}
	if params.Cursor != nil {
		args = append(args, params.Cursor.LastCreatedAt, params.Cursor.LastID)

		conditions = append(
			conditions,
			fmt.Sprintf("(created_at, id) < ($%d, $%d)", len(args)-1, len(args)),
		)
	}

	return conditions, args
}

func (r *OrderRepository) UpdateStatus(ctx context.Context, id int64, from, to order.Status) (order.StatusChange, error) {
	const orders_query = `
		UPDATE orders
		SET status = $1
		WHERE id = $2 AND status = $3
	`
	const history_query = `
		INSERT INTO history (order_id, status)
		VALUES ($1, $2)
		RETURNING status, changed_at
	`

	queryCtx, cancel := context.WithTimeout(ctx, r.queryTimeout)
	defer cancel()

	tx, err := r.db.BeginTxx(queryCtx, nil)
	if err != nil {
		return order.StatusChange{}, err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(queryCtx, orders_query, to, id, from)
	if err != nil {
		return order.StatusChange{}, fmt.Errorf("update order %d status from %s to %s: %w", id, from, to, err)
	}

	affected, err := res.RowsAffected()
	if err != nil {
		return order.StatusChange{}, err
	}

	if affected == 0 {
		return order.StatusChange{}, order.ErrInvalidStatusTransition
	}
	var s order.StatusChange

	if err := tx.GetContext(queryCtx, &s, history_query, id, to); err != nil {
		return order.StatusChange{}, fmt.Errorf("insert history for order %d: %w", id, err)
	}

	if err := tx.Commit(); err != nil {
		return order.StatusChange{}, err
	}

	return s, nil
}
