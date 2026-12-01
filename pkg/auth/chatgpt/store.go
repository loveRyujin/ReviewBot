package chatgpt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/gofrs/flock"
)

// Record is the saved sign-in: one per issued client ID and identity, in
// the shape OpenAI's documentation shows, plus the absolute expiry.
type Record struct {
	Email        string    `json:"email,omitempty"`
	Issuer       string    `json:"issuer,omitempty"`
	Subject      string    `json:"subject,omitempty"`
	ClientID     string    `json:"client_id,omitempty"`
	HostID       string    `json:"ext_agent_host_id,omitempty"`
	IDToken      string    `json:"id_token,omitempty"`
	AccessToken  string    `json:"access_token,omitempty"`
	RefreshToken string    `json:"refresh_token,omitempty"`
	TokenType    string    `json:"token_type,omitempty"`
	ExpiresIn    int       `json:"expires_in,omitempty"`
	ExpiresAt    time.Time `json:"expires_at,omitzero"`
	Scopes       []string  `json:"scopes,omitempty"`
	SavedAt      time.Time `json:"saved_at,omitzero"`
	// Welcomed records that the one-time plan notice was shown.
	Welcomed bool `json:"welcomed,omitempty"`
}

// SignedIn reports whether the record holds tokens.
func (r *Record) SignedIn() bool {
	return r.AccessToken != "" || r.RefreshToken != ""
}

// PlanEnabled reports whether the grant allows ChatGPT plan usage.
func (r *Record) PlanEnabled() bool {
	return slices.Contains(r.Scopes, planScope)
}

// clearTokens forgets the tokens but keeps the registration (client ID),
// the host ID and the account, so the next sign-in is a returning one.
func (r *Record) clearTokens() {
	r.IDToken, r.AccessToken, r.RefreshToken, r.TokenType = "", "", "", ""
	r.ExpiresIn, r.ExpiresAt, r.Scopes = 0, time.Time{}, nil
}

// Store keeps the record in a file only its owner can read.
type Store struct {
	Path string
}

// Load reads the record; a missing file is an empty record.
func (s Store) Load() (*Record, error) {
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, os.ErrNotExist) {
		return &Record{}, nil
	}
	if err != nil {
		return nil, err
	}
	var r Record
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, fmt.Errorf("read %s: %w", s.Path, err)
	}
	return &r, nil
}

// Save writes the record atomically (a temporary file renamed over the old
// one) with owner-only permissions.
func (s Store) Save(r *Record) error {
	dir := filepath.Dir(s.Path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".chatgpt-*.json")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer func() { _ = os.Remove(name) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, s.Path)
}

// lock serializes changes to the record across processes, so two ReviewBot
// runs never race one rotating refresh token.
func (s Store) lock(ctx context.Context) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return nil, err
	}
	l := flock.New(s.Path + ".lock")
	ok, err := l.TryLockContext(ctx, 50*time.Millisecond)
	if err != nil {
		return nil, fmt.Errorf("lock %s: %w", l.Path(), err)
	}
	if !ok {
		return nil, fmt.Errorf("lock %s: not acquired", l.Path())
	}
	return func() { _ = l.Unlock() }, nil
}

// update loads the record under the lock, applies change and saves it.
func (s Store) update(ctx context.Context, change func(*Record) error) (*Record, error) {
	unlock, err := s.lock(ctx)
	if err != nil {
		return nil, err
	}
	defer unlock()
	r, err := s.Load()
	if err != nil {
		return nil, err
	}
	if err := change(r); err != nil {
		return nil, err
	}
	return r, s.Save(r)
}
