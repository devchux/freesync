-- +goose Up
CREATE INDEX managed_files_directory_path ON managed_files (drive, path COLLATE "C");

-- +goose Down
DROP INDEX managed_files_directory_path;
