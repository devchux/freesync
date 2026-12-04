-- +goose NO TRANSACTION
-- +goose Up
CREATE TABLE IF NOT EXISTS managed_write_sessions (
    id VARBINARY(128) PRIMARY KEY,
    drive VARBINARY(255) NOT NULL,
    member VARBINARY(64) NOT NULL,
    path VARBINARY(2048) NOT NULL,
    base_revision VARBINARY(64) NOT NULL,
    next_sequence BIGINT NOT NULL,
    expires_at BIGINT NOT NULL,
    FOREIGN KEY (drive) REFERENCES managed_drives(id)
) ENGINE=InnoDB;

CREATE TABLE IF NOT EXISTS managed_write_blocks (
    session_id VARBINARY(128) NOT NULL,
    sequence_number BIGINT NOT NULL,
    byte_offset BIGINT NOT NULL,
    byte_length BIGINT NOT NULL,
    object_key VARBINARY(2048) NOT NULL,
    PRIMARY KEY (session_id, sequence_number),
    FOREIGN KEY (session_id) REFERENCES managed_write_sessions(id) ON DELETE CASCADE
) ENGINE=InnoDB;

-- +goose Down
DROP TABLE IF EXISTS managed_write_blocks;
DROP TABLE IF EXISTS managed_write_sessions;
