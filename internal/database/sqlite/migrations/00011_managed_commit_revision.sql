-- +goose Up
ALTER TABLE managed_commits ADD COLUMN published_revision TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE managed_commits DROP COLUMN published_revision;
