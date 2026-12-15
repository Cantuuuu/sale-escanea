-- +goose Up
-- "Closed outside SALE" is the business saying it was paid; SALE does not verify it, so it is not a payment.
ALTER TABLE carts ADD COLUMN closed_outside_at timestamptz;

-- +goose Down
ALTER TABLE carts DROP COLUMN closed_outside_at;
