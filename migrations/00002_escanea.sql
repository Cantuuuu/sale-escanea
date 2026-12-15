-- +goose Up
CREATE TABLE products (
    install_id uuid NOT NULL,
    code text NOT NULL CHECK (code ~ '^[0-9]+$'),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
    price_cents bigint NOT NULL CHECK (price_cents > 0),
    stock integer CHECK (stock IS NULL OR stock >= 0),
    restricted boolean NOT NULL DEFAULT false,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (install_id, code)
);

CREATE TABLE carts (
    id uuid PRIMARY KEY,
    install_id uuid NOT NULL,
    folio text NOT NULL CHECK (folio ~ '^[ABCDEFGHJKMNPQRSTUVWXYZ23456789]{4}$'),
    screen text NOT NULL CHECK (screen IN ('customer', 'team')),
    subtotal_cents bigint NOT NULL CHECK (subtotal_cents > 0),
    discount_percent integer NOT NULL DEFAULT 0 CHECK (discount_percent BETWEEN 0 AND 50),
    total_cents bigint NOT NULL CHECK (total_cents > 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    payment_id uuid UNIQUE,
    paid_at timestamptz,
    point_id uuid,
    point_name text,
    UNIQUE (id, install_id),
    CHECK ((payment_id IS NULL) = (paid_at IS NULL))
);
CREATE INDEX carts_recent_folios ON carts (install_id, folio, created_at DESC);
CREATE INDEX carts_paid ON carts (install_id, paid_at DESC) WHERE paid_at IS NOT NULL;

CREATE TABLE cart_lines (
    cart_id uuid NOT NULL,
    install_id uuid NOT NULL,
    code text NOT NULL CHECK (code ~ '^[0-9]+$'),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
    unit_cents bigint NOT NULL CHECK (unit_cents > 0),
    qty integer NOT NULL CHECK (qty BETWEEN 1 AND 99),
    PRIMARY KEY (cart_id, code),
    FOREIGN KEY (cart_id, install_id) REFERENCES carts (id, install_id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE cart_lines;
DROP TABLE carts;
DROP TABLE products;
