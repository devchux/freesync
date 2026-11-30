-- +goose Up
CREATE TABLE managed_invite_links (
    drive VARCHAR(255) NOT NULL,
    email VARCHAR(254) NOT NULL,
    token_hash VARCHAR(64) NOT NULL,
    writable INTEGER NOT NULL,
    expires BIGINT NOT NULL,
    PRIMARY KEY (drive, email),
    FOREIGN KEY (drive) REFERENCES managed_drives(id)
);

-- +goose Down
DROP TABLE managed_invite_links;
