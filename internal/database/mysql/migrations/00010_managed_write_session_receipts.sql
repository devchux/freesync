-- +goose Up
ALTER TABLE managed_write_sessions ADD COLUMN published_revision VARBINARY(64) NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE managed_write_sessions DROP COLUMN published_revision;
