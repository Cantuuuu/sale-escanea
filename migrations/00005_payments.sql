-- +goose Up
CREATE TABLE payments (
    payment_id uuid PRIMARY KEY,
    install_id uuid NOT NULL,
    amount_cents bigint NOT NULL,
    concept text NOT NULL DEFAULT '',
    cart_id uuid,
    point_id uuid,
    point_name text,
    payer_ref text NOT NULL DEFAULT '',
    paid_at timestamptz NOT NULL,
    FOREIGN KEY (cart_id, install_id) REFERENCES carts (id, install_id) ON DELETE SET NULL (cart_id)
);
CREATE INDEX payments_recent ON payments (install_id, paid_at DESC);
CREATE INDEX payments_payers ON payments (install_id, payer_ref) WHERE payer_ref <> '';

ALTER TABLE carts
    ADD COLUMN exited_at timestamptz,
    ADD CONSTRAINT carts_exit_after_paid CHECK (exited_at IS NULL OR paid_at IS NOT NULL);

-- +goose Down
ALTER TABLE carts
    DROP CONSTRAINT carts_exit_after_paid,
    DROP COLUMN exited_at;
DROP TABLE payments;
