package chatgpt

import (
	"context"
	"time"

	"github.com/loveRyujin/ReviewBot/ai"
)

func signInRequired() error {
	return &ai.Error{
		Kind:    ai.ErrAuthRequired,
		Message: "Not signed in to ChatGPT",
		Hint:    "Run `reviewbot auth login openai` to use your ChatGPT plan.",
	}
}

func planNotGranted() error {
	return &ai.Error{
		Kind:    ai.ErrNotEligible,
		Message: "This ChatGPT sign-in does not allow ReviewBot to use your plan (chatgpt.tokens.use.direct was not granted)",
		Hint:    "Run `reviewbot auth login openai` and allow plan usage, or set ai.auth to api_key and use an API key.",
	}
}

// fresh reports whether the access token is good for a while longer.
func (c *Client) fresh(r *Record) bool {
	return r.AccessToken != "" && r.ExpiresAt.After(c.now().Add(refreshMargin))
}

// Token returns an access token for plan requests, refreshing it when it
// is about to expire. Refreshes are serialized across processes and the
// record is read again under the lock, since another run may have already
// rotated the refresh token.
func (c *Client) Token(ctx context.Context) (string, error) {
	r, err := c.Store.Load()
	if err != nil {
		return "", err
	}
	if !r.SignedIn() {
		return "", signInRequired()
	}
	if !r.PlanEnabled() {
		return "", planNotGranted()
	}
	if c.fresh(r) {
		return r.AccessToken, nil
	}

	unlock, err := c.Store.lock(ctx)
	if err != nil {
		return "", err
	}
	defer unlock()
	r, err = c.Store.Load()
	if err != nil {
		return "", err
	}
	if !r.SignedIn() {
		return "", signInRequired()
	}
	if c.fresh(r) {
		return r.AccessToken, nil
	}
	if r.RefreshToken == "" || r.ClientID == "" {
		return "", signInRequired()
	}

	tok, err := c.refreshTokens(ctx, r.ClientID, r.RefreshToken)
	if err != nil {
		classified := classifyRefreshError(err)
		if ai.KindOf(classified) == ai.ErrAuthRequired {
			// The refresh token is dead: forget the tokens, keep the
			// registration, so the next sign-in is a returning one.
			r.clearTokens()
			if saveErr := c.Store.Save(r); saveErr != nil {
				return "", saveErr
			}
		}
		return "", classified
	}
	c.applyTokens(r, tok)
	if err := c.Store.Save(r); err != nil {
		return "", err
	}
	return r.AccessToken, nil
}

// applyTokens replaces the access token, its expiry, the scopes and the
// rotated refresh token together.
func (c *Client) applyTokens(r *Record, tok *tokenResponse) {
	now := c.now()
	r.AccessToken = tok.AccessToken
	if tok.RefreshToken != "" {
		r.RefreshToken = tok.RefreshToken
	}
	if tok.IDToken != "" {
		r.IDToken = tok.IDToken
	}
	if tok.TokenType != "" {
		r.TokenType = tok.TokenType
	}
	r.ExpiresIn = tok.ExpiresIn
	if tok.ExpiresIn > 0 {
		r.ExpiresAt = now.Add(time.Duration(tok.ExpiresIn) * time.Second)
	} else {
		// No lifetime given: treat it as the documented one hour.
		r.ExpiresAt = now.Add(time.Hour)
	}
	if tok.Scope != "" {
		r.Scopes = scopesOf(tok.Scope)
	}
	r.SavedAt = now
}
