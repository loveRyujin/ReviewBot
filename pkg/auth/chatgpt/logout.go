package chatgpt

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
)

// Status describes the saved sign-in.
type Status struct {
	SignedIn    bool
	Email       string
	PlanEnabled bool
	ExpiresAt   time.Time
	Path        string
}

// Status reads the saved sign-in without contacting OpenAI.
func (c *Client) Status() (*Status, error) {
	r, err := c.Store.Load()
	if err != nil {
		return nil, err
	}
	return &Status{
		SignedIn:    r.SignedIn(),
		Email:       r.Email,
		PlanEnabled: r.PlanEnabled(),
		ExpiresAt:   r.ExpiresAt,
		Path:        c.Store.Path,
	}, nil
}

// ErrRevocationUnconfirmed means the tokens were removed locally but OpenAI
// did not confirm revoking them.
var ErrRevocationUnconfirmed = errors.New("signed out locally, but OpenAI did not confirm revoking the sign-in; you can disconnect ReviewBot in ChatGPT settings")

// Logout revokes the refresh token and forgets the tokens. The registration
// (client ID), the host ID and the account are kept for the next sign-in.
// When revocation fails, the tokens are still removed and the returned
// error wraps ErrRevocationUnconfirmed.
func (c *Client) Logout(ctx context.Context) error {
	r, err := c.Store.Load()
	if err != nil {
		return err
	}
	if !r.SignedIn() {
		return nil
	}
	var revokeErr error
	if r.RefreshToken != "" && r.ClientID != "" {
		revokeErr = c.revoke(ctx, r.ClientID, r.RefreshToken)
	}
	if _, err := c.Store.update(ctx, func(r *Record) error {
		r.clearTokens()
		return nil
	}); err != nil {
		return err
	}
	if revokeErr != nil {
		return fmt.Errorf("%w (%v)", ErrRevocationUnconfirmed, revokeErr)
	}
	return nil
}

// revoke posts the refresh token to the revocation endpoint named by the
// issuer's discovery document. An already invalid token also answers 200.
func (c *Client) revoke(ctx context.Context, clientID, refreshToken string) error {
	provider, err := oidc.NewProvider(oidc.ClientContext(ctx, c.httpClient()), c.Endpoints.Issuer)
	if err != nil {
		return err
	}
	var doc struct {
		RevocationEndpoint string `json:"revocation_endpoint"`
	}
	if err := provider.Claims(&doc); err != nil {
		return err
	}
	if doc.RevocationEndpoint == "" {
		return errors.New("the sign-in configuration names no revocation endpoint")
	}
	return c.postForm(ctx, doc.RevocationEndpoint, url.Values{
		"token":           {refreshToken},
		"token_type_hint": {"refresh_token"},
		"client_id":       {clientID},
	}, nil)
}
