-- +goose Up

ALTER TABLE orders
    ADD CONSTRAINT chk_orders_total_price 
        CHECK (total_price >= 0),
    ADD CONSTRAINT chk_orders_status
        CHECK (status IN ('new', 'processing', 'completed', 'cancelled'));

ALTER TABLE items
    ADD CONSTRAINT chk_items_name
        CHECK (btrim(name) <> '');

ALTER TABLE history
    ADD CONSTRAINT chk_history_status
        CHECK (status IN ('new', 'processing', 'completed', 'cancelled'));

-- +goose Down

ALTER TABLE history
    DROP CONSTRAINT chk_history_status;

ALTER TABLE items
    DROP CONSTRAINT chk_items_name;

ALTER TABLE orders
    DROP CONSTRAINT chk_orders_status,
    DROP CONSTRAINT chk_orders_total_price;
