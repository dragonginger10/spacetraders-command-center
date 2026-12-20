// Package tokens stores the SpaceTraders account and agent tokens, sealed by
// the vault, in SQLite. Errors from this package never contain token text.
package tokens

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/dragonginger10/spacetraders-command-center/internal/secret"
	"github.com/dragonginger10/spacetraders-command-center/internal/store"
	"github.com/dragonginger10/spacetraders-command-center/internal/store/db"
	"github.com/dragonginger10/spacetraders-command-center/internal/vault"
)

// Kind names which token a row holds.
type Kind string

// Token kinds.
const (
	Account Kind = "account"
	Agent   Kind = "agent"
	XMPP    Kind = "xmpp" // the XMPP URL notable events are pushed to
)

var (
	// ErrNotFound means no token of that kind is stored.
	ErrNotFound = errors.New("tokens: not found")
	// ErrLocked means the encryption key is unavailable, so tokens cannot be read or written.
	ErrLocked = errors.New("tokens: locked, encryption key unavailable")
	// ErrMalformed means a pasted token is empty or contains whitespace.
	ErrMalformed = errors.New("tokens: malformed token")
)

// Store reads and writes sealed tokens.
type Store struct {
	s *store.Store
	v *vault.Vault
}

// New returns a token store. v may be nil when the key is unreadable; the
// store is then locked.
func New(s *store.Store, v *vault.Vault) *Store {
	return &Store{s: s, v: v}
}

// Locked reports whether the store has no vault.
func (t *Store) Locked() bool { return t.v == nil }

// Put seals and stores tok under kind, replacing any existing token.
func (t *Store) Put(ctx context.Context, kind Kind, tok secret.Secret) error {
	if t.v == nil {
		return ErrLocked
	}
	sealed, err := t.v.Seal([]byte(tok.Reveal()))
	if err != nil {
		return fmt.Errorf("seal %s token: %w", kind, err)
	}
	err = t.s.Q.PutToken(ctx, db.PutTokenParams{Kind: string(kind), Sealed: sealed, UpdatedAt: time.Now().UTC()})
	if err != nil {
		return fmt.Errorf("store %s token: %w", kind, err)
	}
	return nil
}

// Get returns the token of the given kind.
func (t *Store) Get(ctx context.Context, kind Kind) (secret.Secret, error) {
	if t.v == nil {
		return "", ErrLocked
	}
	row, err := t.s.Q.GetToken(ctx, string(kind))
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	if err != nil {
		return "", fmt.Errorf("load %s token: %w", kind, err)
	}
	plain, err := t.v.Open(row.Sealed)
	if err != nil {
		return "", fmt.Errorf("open %s token: %w", kind, err)
	}
	return secret.Secret(plain), nil
}

// Wipe deletes every stored token (the XMPP URL too) and the agent row in
// one transaction.
func (t *Store) Wipe(ctx context.Context) error {
	tx, err := t.s.DB.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("wipe: begin: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	q := t.s.Q.WithTx(tx)
	if err := q.DeleteTokens(ctx); err != nil {
		return fmt.Errorf("wipe tokens: %w", err)
	}
	if err := q.DeleteAgent(ctx); err != nil {
		return fmt.Errorf("wipe agent: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("wipe: commit: %w", err)
	}
	return nil
}

// Delete removes one stored token; a missing one is not an error.
func (t *Store) Delete(ctx context.Context, kind Kind) error {
	if err := t.s.Q.DeleteToken(ctx, string(kind)); err != nil {
		return fmt.Errorf("delete %s token: %w", kind, err)
	}
	return nil
}

// Ready reports whether an agent token can be read. A missing token, a locked
// store or a token the key cannot open is (false, nil); only an unexpected
// database error is returned.
func (t *Store) Ready(ctx context.Context) (bool, error) {
	_, err := t.Get(ctx, Agent)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrLocked), errors.Is(err, vault.ErrDecrypt):
		return false, nil
	default:
		return false, err
	}
}

// Undecryptable reports whether a stored token exists that the current key
// cannot open, as after the key file was lost or swapped. It is false when the
// store is locked.
func (t *Store) Undecryptable(ctx context.Context) bool {
	if t.v == nil {
		return false
	}
	for _, kind := range []Kind{Agent, Account} {
		if _, err := t.Get(ctx, kind); errors.Is(err, vault.ErrDecrypt) {
			return true
		}
	}
	return false
}

// Normalize cleans a pasted token: it trims whitespace, strips a
// case-insensitive "Bearer " prefix, and rejects empty or whitespace-containing input.
func Normalize(raw string) (secret.Secret, error) {
	s := strings.TrimSpace(raw)
	if len(s) >= 6 && strings.EqualFold(s[:6], "bearer") && (len(s) == 6 || unicode.IsSpace(rune(s[6]))) {
		s = strings.TrimSpace(s[6:])
	}
	if s == "" || strings.IndexFunc(s, unicode.IsSpace) >= 0 {
		return "", ErrMalformed
	}
	return secret.Secret(s), nil
}
