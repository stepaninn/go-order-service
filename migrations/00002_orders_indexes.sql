-- +goose Up

CREATE INDEX idx_items_order_id ON items (order_id, id);
CREATE INDEX idx_history_order_id ON history (order_id, changed_at, id);

-- +goose Down

DROP INDEX idx_items_order_id;
DROP INDEX idx_history_order_id;
