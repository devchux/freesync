package managed

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/devchux/freesync/internal/database"
)

// RotateBackupToken saves the hash and returns the new plaintext token once.
func RotateBackupToken(ctx context.Context, db *sql.DB, dialect string) (string, error) {
	token := secret()
	query := "UPDATE managed_backup_token SET token_hash = ? WHERE id = 1"
	if dialect == database.PostgreSQL {
		query = "UPDATE managed_backup_token SET token_hash = $1 WHERE id = 1"
	}
	result, err := db.ExecContext(ctx, query, digest(token))
	if err != nil {
		return "", fmt.Errorf("save backup token hash: %w", err)
	}
	count, err := result.RowsAffected()
	if err != nil {
		return "", fmt.Errorf("check backup token update: %w", err)
	}
	if count != 1 {
		return "", fmt.Errorf("backup token record is missing")
	}
	return token, nil
}
