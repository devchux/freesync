-- +goose Up
CREATE TABLE IF NOT EXISTS managed_write_sessions (
    id TEXT PRIMARY KEY,
    drive TEXT NOT NULL,
    member TEXT NOT NULL,
    path TEXT NOT NULL,
    base_revision TEXT NOT NULL,
    next_sequence BIGINT NOT NULL,
    expires_at BIGINT NOT NULL,
    FOREIGN KEY (drive) REFERENCES managed_drives(id)
);

CREATE TABLE IF NOT EXISTS managed_write_blocks (
    session_id TEXT NOT NULL,
    sequence_number BIGINT NOT NULL,
    byte_offset BIGINT NOT NULL,
    byte_length BIGINT NOT NULL,
    object_key TEXT NOT NULL,
    PRIMARY KEY (session_id, sequence_number),
    FOREIGN KEY (session_id) REFERENCES managed_write_sessions(id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE IF EXISTS managed_write_blocks;
DROP TABLE IF EXISTS managed_write_sessions;
