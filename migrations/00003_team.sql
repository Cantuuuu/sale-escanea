-- +goose Up
CREATE TABLE settings (
    install_id uuid PRIMARY KEY,
    team_discounts integer[] NOT NULL DEFAULT '{}' CHECK (cardinality(team_discounts) <= 4)
);

-- +goose Down
DROP TABLE settings;
