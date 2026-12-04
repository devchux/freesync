-- name: CreateManagedWriteSession :exec
INSERT INTO managed_write_sessions (id, drive, member, path, base_revision, next_sequence, expires_at)
VALUES (sqlc.arg(id), sqlc.arg(drive), sqlc.arg(member), sqlc.arg(path), sqlc.arg(base_revision), 0, sqlc.arg(expires_at));

-- name: GetManagedWriteSession :one
SELECT * FROM managed_write_sessions
WHERE id = sqlc.arg(id) AND drive = sqlc.arg(drive) AND member = sqlc.arg(member);

-- name: AdvanceManagedWriteSession :execrows
UPDATE managed_write_sessions
SET next_sequence = next_sequence + 1, expires_at = sqlc.arg(new_expiry)
WHERE id = sqlc.arg(id) AND drive = sqlc.arg(drive) AND member = sqlc.arg(member)
  AND next_sequence = sqlc.arg(expected_sequence) AND expires_at > sqlc.arg(now)
  AND published_revision = '';

-- name: InsertManagedWriteBlock :exec
INSERT INTO managed_write_blocks (session_id, sequence_number, byte_offset, byte_length, object_key)
VALUES (sqlc.arg(session_id), sqlc.arg(sequence_number), sqlc.arg(byte_offset), sqlc.arg(byte_length), sqlc.arg(object_key));

-- name: ListManagedWriteBlocks :many
SELECT * FROM managed_write_blocks
WHERE session_id = sqlc.arg(session_id)
ORDER BY sequence_number;

-- name: ListExpiredManagedWriteSessions :many
SELECT * FROM managed_write_sessions
WHERE expires_at <= sqlc.arg(now)
ORDER BY expires_at, id
LIMIT 100;

-- name: DeleteExpiredManagedWriteSession :execrows
DELETE FROM managed_write_sessions
WHERE id = sqlc.arg(id) AND expires_at <= sqlc.arg(now);

-- name: MarkManagedWriteSessionPublished :execrows
UPDATE managed_write_sessions SET published_revision = sqlc.arg(revision)
WHERE id = sqlc.arg(id) AND next_sequence = sqlc.arg(sequence_number)
  AND published_revision = '';
