package managed

import (
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/devchux/freesync/internal/database"
)

const inviteLifetime = 7 * 24 * time.Hour

type linkedInvite struct {
	Email    string `json:"email"`
	Writable bool   `json:"writable"`
}

// SQLite and PostgreSQL both accept numbered placeholders.
var mysqlInvitePlaceholders = strings.NewReplacer("$1", "?", "$2", "?", "$3", "?", "$4", "?", "$5", "?")

func (s *Server) inviteSQL(query string) string {
	if s.DatabaseType == database.MySQL {
		return mysqlInvitePlaceholders.Replace(query)
	}
	return query
}

func (s *Server) inviteLinks(w http.ResponseWriter, r *http.Request, drive string, account Account) error {
	ctx := r.Context()
	now := time.Now()
	if r.Method == http.MethodGet {
		rows, err := s.DB.QueryContext(ctx, s.inviteSQL("SELECT email, writable FROM managed_invite_links WHERE drive = $1 AND expires > $2 ORDER BY email"), drive, now.Unix())
		if err != nil {
			return err
		}
		defer rows.Close()
		invites := []linkedInvite{}
		for rows.Next() {
			var invite linkedInvite
			var writable int
			if err := rows.Scan(&invite.Email, &writable); err != nil {
				return err
			}
			invite.Writable = writable != 0
			invites = append(invites, invite)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		writeJSON(w, http.StatusOK, invites)
		return nil
	}
	if r.Method != http.MethodPost && r.Method != http.MethodDelete {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return nil
	}
	email, valid := emailAddress(r.URL.Query().Get("email"))
	if !valid || email == account.Email {
		return fs.ErrInvalid
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, s.inviteSQL("DELETE FROM managed_invite_links WHERE drive = $1 AND email = $2"), drive, email); err != nil {
		return err
	}
	if r.Method == http.MethodDelete {
		return tx.Commit()
	}
	token := secret()
	writable := permission(r.URL.Query().Get("write") == "true")
	_, err = tx.ExecContext(ctx, s.inviteSQL("INSERT INTO managed_invite_links (drive, email, token_hash, writable, expires) VALUES ($1, $2, $3, $4, $5)"),
		drive, email, digest(token), writable, now.Add(inviteLifetime).Unix())
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	writeJSON(w, http.StatusCreated, struct {
		Token string `json:"token"`
	}{token})
	return nil
}

func (s *Server) claimInvite(r *http.Request, drive string, account Account) error {
	var input struct {
		Token string `json:"token"`
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, 1024))
	if decoder.Decode(&input) != nil || decoder.Decode(new(any)) != io.EOF || input.Token == "" {
		return fs.ErrInvalid
	}
	ctx := r.Context()
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	hash := digest(input.Token)
	now := time.Now().Unix()
	var storedHash string
	var writable int64
	err = tx.QueryRowContext(ctx, s.inviteSQL("SELECT token_hash, writable FROM managed_invite_links WHERE drive = $1 AND email = $2 AND expires > $3"),
		drive, account.Email, now).Scan(&storedHash, &writable)
	if errors.Is(err, sql.ErrNoRows) {
		return fs.ErrPermission
	}
	if err != nil {
		return err
	}
	if subtle.ConstantTimeCompare([]byte(hash), []byte(storedHash)) != 1 {
		return fs.ErrPermission
	}
	result, err := tx.ExecContext(ctx, s.inviteSQL("DELETE FROM managed_invite_links WHERE drive = $1 AND email = $2 AND token_hash = $3 AND expires > $4"),
		drive, account.Email, hash, now)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count != 1 {
		return fs.ErrPermission
	}
	queries := database.NewManagedQueries(tx, s.DatabaseType)
	if err := queries.DeleteManagedGrant(ctx, drive, account.ID); err != nil {
		return err
	}
	if err := queries.InsertManagedGrant(ctx, drive, account.ID, 0, writable); err != nil {
		return err
	}
	return tx.Commit()
}
