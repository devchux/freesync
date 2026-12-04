package managed

import (
	"bytes"
	"context"
	"crypto/subtle"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"time"
)

type mountGrant struct {
	drive, proof, session string
	account               Account
	expires               time.Time
	writable              bool
}

type mountGrants struct {
	mu            sync.Mutex
	codes, tokens map[string]mountGrant
}

func (s *Server) AuthorizeMount(w http.ResponseWriter, r *http.Request) {
	name, _ := sessionCookieSettings(r)
	cookie, err := r.Cookie(name)
	if err != nil || r.Header.Get("Authorization") != "" || r.Header.Get("Origin") == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var input struct {
		Drive, Challenge string
		Writable         bool
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input) != nil ||
		!validPath(input.Drive) || strings.Contains(input.Drive, "/") || len(input.Drive) > 255 || len(input.Challenge) != len(digest("")) {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	account, err := s.account(r)
	if err != nil {
		s.accountError(w, err)
		return
	}
	owner, err := s.queries().ManagedDriveOwner(r.Context(), input.Drive)
	if err != nil {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if owner != account.ID {
		membership, err := s.queries().ManagedGrantByAccount(r.Context(), input.Drive, account.ID)
		if err != nil || membership.Pending != 0 || (input.Writable && membership.Writable == 0) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
	}
	code := secret()
	grants := &s.mounts
	grants.mu.Lock()
	defer grants.mu.Unlock()
	now := time.Now()
	if grants.codes == nil {
		grants.codes = make(map[string]mountGrant)
		grants.tokens = make(map[string]mountGrant)
	}
	for key, grant := range grants.codes {
		if !now.Before(grant.expires) {
			delete(grants.codes, key)
		}
	}
	if len(grants.codes) >= 1024 {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	grants.codes[digest(code)] = mountGrant{writable: input.Writable, drive: input.Drive, proof: input.Challenge, session: digest(cookie.Value), account: account, expires: now.Add(2 * time.Minute)}
	writeJSON(w, http.StatusOK, struct {
		Code string `json:"code"`
	}{code})
}

type mountCredential struct {
	Account Account `json:"account"`
	Token   string  `json:"token"`
}

func (s *Server) ExchangeMount(w http.ResponseWriter, r *http.Request) {
	var input struct{ Code, Verifier string }
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input) != nil {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	grants := &s.mounts
	grants.mu.Lock()
	key := digest(input.Code)
	grant, ok := grants.codes[key]
	if !ok || !time.Now().Before(grant.expires) || subtle.ConstantTimeCompare([]byte(grant.proof), []byte(digest(input.Verifier))) != 1 {
		grants.mu.Unlock()
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	delete(grants.codes, key)
	grants.mu.Unlock()
	row, err := s.queries().ManagedAccountBySession(r.Context(), grant.session, time.Now().Unix())
	if err != nil || row.ID != grant.account.ID {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	token := "mount-" + secret()
	grants.mu.Lock()
	defer grants.mu.Unlock()
	now := time.Now()
	for key, grant := range grants.tokens {
		if !now.Before(grant.expires) {
			delete(grants.tokens, key)
		}
	}
	if len(grants.tokens) >= 4096 {
		w.WriteHeader(http.StatusTooManyRequests)
		return
	}
	grant.expires = now.Add(sessionLifetime)
	grants.tokens[digest(token)] = grant
	writeJSON(w, http.StatusOK, mountCredential{grant.account, token})
}

func (s *Server) driveAccount(r *http.Request, drive, action string) (Account, bool, error) {
	token := requestToken(r)
	if !strings.HasPrefix(token, "mount-") {
		account, err := s.account(r)
		return account, true, err
	}
	s.mounts.mu.Lock()
	grant, ok := s.mounts.tokens[digest(token)]
	s.mounts.mu.Unlock()
	if !ok || !time.Now().Before(grant.expires) || grant.drive != drive {
		return Account{}, false, sql.ErrNoRows
	}
	switch action {
	case "access", "list", "list-directory", "stat", "read", "file", "directory", "patch-support", "chunk-upload-support", "chunk-plan", "write-session", "move-file", "small-file", "small-file-support", "symlink":
		return grant.account, grant.writable, nil
	default:
		return Account{}, false, sql.ErrNoRows
	}
}

func MountAuthorizationURL(server string) (string, error) {
	base, err := serverURL(server)
	if err != nil {
		return "", err
	}
	return base + "/authorize", nil
}

func MountChallenge(verifier string) string { return digest(verifier) }

func RedeemMount(ctx context.Context, server, code, verifier string) (Account, string, error) {
	base, err := serverURL(server)
	if err != nil {
		return Account{}, "", err
	}
	payload, err := json.Marshal(struct{ Code, Verifier string }{code, verifier})
	if err != nil {
		return Account{}, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/auth/mount/exchange", bytes.NewReader(payload))
	if err != nil {
		return Account{}, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := transport.Do(req)
	if err != nil {
		return Account{}, "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return Account{}, "", errors.New("mount authorization expired or rejected")
	}
	var result mountCredential
	if err := json.NewDecoder(res.Body).Decode(&result); err != nil {
		return Account{}, "", err
	}
	if result.Account.ID == "" || result.Token == "" {
		return Account{}, "", errors.New("invalid mount authorization response")
	}
	return result.Account, result.Token, nil
}
