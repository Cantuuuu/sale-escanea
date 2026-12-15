-- +goose Up
ALTER TABLE products
    ADD COLUMN photo bytea,
    ADD COLUMN photo_type text,
    ADD COLUMN photo_source text,
    ADD COLUMN photo_updated_at timestamptz,
    ADD CONSTRAINT products_photo_check CHECK (
        (
            photo IS NULL
            AND photo_type IS NULL
            AND photo_source IS NULL
            AND photo_updated_at IS NULL
        )
        OR
        (
            photo IS NOT NULL
            AND photo_type IS NOT NULL
            AND photo_type IN ('image/jpeg', 'image/png', 'image/webp')
            AND photo_source IS NOT NULL
            AND photo_updated_at IS NOT NULL
            AND octet_length(photo) <= 204800
        )
    );

-- +goose Down
ALTER TABLE products
    DROP CONSTRAINT products_photo_check,
    DROP COLUMN photo_updated_at,
    DROP COLUMN photo_source,
    DROP COLUMN photo_type,
    DROP COLUMN photo;
