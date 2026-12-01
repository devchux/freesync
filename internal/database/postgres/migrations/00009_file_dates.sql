-- +goose Up
ALTER TABLE managed_files ADD COLUMN created BIGINT NOT NULL DEFAULT 0;
ALTER TABLE catalog_entries ADD COLUMN modified BIGINT NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE catalog_entries DROP COLUMN modified;
ALTER TABLE managed_files DROP COLUMN created;
