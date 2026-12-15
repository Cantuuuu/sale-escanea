-- +goose Up
CREATE TABLE forgotten_payers (
    install_id uuid NOT NULL,
    payer_ref text NOT NULL CHECK (payer_ref <> ''),
    forgotten_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (install_id, payer_ref)
);

-- +goose Down
DROP TABLE forgotten_payers;
