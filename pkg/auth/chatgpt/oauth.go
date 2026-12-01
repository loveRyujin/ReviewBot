package chatgpt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/loveRyujin/ReviewBot/ai"
)

// tokenResponse is the token endpoint's answer to both grants.
type tokenResponse struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	IDToken      string `json:"id_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	Scope        string `json:"scope"`
}

// oauthError is a failed token or revocation request.
type oauthError struct {
	Status      int
	Code        string
	Description string
}

func (e *oauthError) Error() string {
	msg := fmt.Sprintf("OpenAI sign-in request failed: HTTP %d", e.Status)
	if e.Code != "" {
		msg += ": " + e.Code
	}
	if e.Description != "" {
		msg += ": " + e.Description
	}
	return msg
}

// terminalRefreshCodes mean the refresh token can never be used again; the
// user has to sign in again.
var terminalRefreshCodes = map[string]bool{
	"invalid_grant":             true,
	"invalid_refresh_token":     true,
	"token_expired":             true,
	"refresh_token_expired":     true,
	"refresh_token_invalidated": true,
	"refresh_token_reused":      true,
}

// postForm sends a form-encoded request to an OAuth endpoint and decodes a
// JSON answer into out (when out is not nil).
func (c *Client) postForm(ctx context.Context, endpoint string, form url.Values, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Accept", "application/json")
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return parseOAuthError(resp.StatusCode, body)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(body, out); err != nil {
		return fmt.Errorf("decode OpenAI sign-in response: %w", err)
	}
	return nil
}

// parseOAuthError reads both the standard {"error": "...",
// "error_description": "..."} shape and {"error": {"code", "message"}}.
func parseOAuthError(status int, body []byte) error {
	e := &oauthError{Status: status}
	var flat struct {
		Error       json.RawMessage `json:"error"`
		Description string          `json:"error_description"`
		Detail      string          `json:"detail"`
	}
	if json.Unmarshal(body, &flat) == nil {
		var code string
		var nested struct{ Code, Message string }
		switch {
		case json.Unmarshal(flat.Error, &code) == nil:
			e.Code, e.Description = code, flat.Description
		case json.Unmarshal(flat.Error, &nested) == nil:
			e.Code, e.Description = nested.Code, nested.Message
		}
		if e.Description == "" {
			e.Description = flat.Detail
		}
	}
	if e.Code == "" && e.Description == "" {
		e.Description = strings.TrimSpace(string(body))
	}
	return e
}

// exchangeCode trades an authorization code for tokens.
func (c *Client) exchangeCode(ctx context.Context, clientID, code, verifier, redirectURI string) (*tokenResponse, error) {
	var tok tokenResponse
	err := c.postForm(ctx, c.Endpoints.Token, url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {clientID},
		"code":          {code},
		"code_verifier": {verifier},
		"redirect_uri":  {redirectURI},
		"resource":      {Resource},
	}, &tok)
	if err != nil {
		var oe *oauthError
		if errors.As(err, &oe) && oe.Code == "invalid_grant" {
			return nil, &ai.Error{Kind: ai.ErrAuthRequired, Message: "OpenAI rejected the sign-in code", Hint: "Run `reviewbot auth login openai` again.", Err: err}
		}
		return nil, err
	}
	if tok.AccessToken == "" {
		return nil, errors.New("OpenAI sign-in returned no access token")
	}
	return &tok, nil
}

// refreshTokens uses the refresh token. The scope is left out so the grant
// is kept as it was.
func (c *Client) refreshTokens(ctx context.Context, clientID, refreshToken string) (*tokenResponse, error) {
	var tok tokenResponse
	err := c.postForm(ctx, c.Endpoints.Token, url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {clientID},
		"refresh_token": {refreshToken},
		"resource":      {Resource},
	}, &tok)
	if err != nil {
		return nil, err
	}
	if tok.AccessToken == "" {
		return nil, errors.New("OpenAI token refresh returned no access token")
	}
	return &tok, nil
}

// classifyRefreshError tells a dead refresh token (sign in again) from a
// failure worth retrying later, which keeps the credentials.
func classifyRefreshError(err error) error {
	var oe *oauthError
	if errors.As(err, &oe) {
		switch {
		case terminalRefreshCodes[oe.Code]:
			return &ai.Error{Kind: ai.ErrAuthRequired, Message: "Your ChatGPT sign-in has expired or was revoked", Hint: "Run `reviewbot auth login openai` to sign in again.", Err: err}
		case oe.Code == "invalid_client":
			return &ai.Error{Kind: ai.ErrFailed, Message: "OpenAI no longer accepts this ReviewBot registration", Hint: "Run `reviewbot auth login openai` again.", Err: err}
		case oe.Status >= 500 || oe.Status == http.StatusTooManyRequests:
			return &ai.Error{Kind: ai.ErrTransient, Message: "Could not refresh the ChatGPT sign-in; try again later", Err: err}
		}
		return &ai.Error{Kind: ai.ErrFailed, Message: "Could not refresh the ChatGPT sign-in", Err: err}
	}
	return &ai.Error{Kind: ai.ErrTransient, Message: "Could not reach OpenAI to refresh the ChatGPT sign-in; try again later", Err: err}
}

func scopesOf(s string) []string {
	return strings.Fields(s)
}
