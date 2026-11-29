-- +goose Up
CREATE TABLE managed_invite_links (
    drive VARBINARY(255) NOT NULL,
    email VARBINARY(254) NOT NULL,
    token_hash VARBINARY(64) NOT NULL,
    writable INTEGER NOT NULL,
    expires BIGINT NOT NULL,
    PRIMARY KEY (drive, email),
    FOREIGN KEY (drive) REFERENCES managed_drives(id)
) ENGINE=InnoDB;

-- +goose Down
DROP TABLE managed_invite_links;
