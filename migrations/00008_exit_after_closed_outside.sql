-- +goose Up
-- A cart the business closed as paid outside SALE may also leave the store.
ALTER TABLE carts
    DROP CONSTRAINT carts_exit_after_paid,
    ADD CONSTRAINT carts_exit_after_paid CHECK (
        exited_at IS NULL OR paid_at IS NOT NULL OR closed_outside_at IS NOT NULL
    );

-- +goose Down
UPDATE carts SET exited_at = NULL WHERE paid_at IS NULL;
ALTER TABLE carts
    DROP CONSTRAINT carts_exit_after_paid,
    ADD CONSTRAINT carts_exit_after_paid CHECK (exited_at IS NULL OR paid_at IS NOT NULL);
