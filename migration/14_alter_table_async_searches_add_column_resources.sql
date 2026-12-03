-- +goose Up
-- +goose StatementBegin
ALTER TABLE IF EXISTS async_searches ADD COLUMN IF NOT EXISTS resources text[] NOT NULL DEFAULT '{}';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE IF EXISTS async_searches DROP COLUMN IF EXISTS resources;
-- +goose StatementEnd
