-- +goose Up
CREATE TABLE managed_backup_token (
    id INTEGER PRIMARY KEY,
    token_hash VARCHAR(64) NOT NULL
);
INSERT INTO managed_backup_token (id, token_hash) VALUES (1, '');

-- +goose Down
DROP TABLE managed_backup_token;
