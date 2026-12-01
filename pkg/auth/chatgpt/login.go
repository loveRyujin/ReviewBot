package chatgpt

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/loveRyujin/ReviewBot/ai"
)

// LoginOptions tunes a sign-in.
type LoginOptions struct {
	// Port is the loopback port for the redirect. Zero tries DefaultPort and
	// falls back to any free port; a port given explicitly must be free
	// (an SSH tunnel forwards a fixed one).
	Port int
}

// LoginResult describes a completed sign-in.
type LoginResult struct {
	Email string
	// PlanEnabled is false when the user signed in but did not grant plan
	// usage; requests will then be refused.
	PlanEnabled bool
	// FirstUse is true the first time this host signs in, when the one-time
	// "You're using your ChatGPT plan" notice should be shown.
	FirstUse bool
}

type callback struct {
	code     string
	clientID string
	err      error
}

// Login runs the browser sign-in and saves the tokens.
func (c *Client) Login(ctx context.Context, opts LoginOptions) (*LoginResult, error) {
	// The host ID is chosen and saved before the host's first sign-in and
	// reused after; it is opaque and not a credential.
	rec, err := c.Store.update(ctx, func(r *Record) error {
		if r.HostID != "" {
			return nil
		}
		id, err := newHostID()
		r.HostID = id
		return err
	})
	if err != nil {
		return nil, err
	}

	state, err := randomString(32)
	if err != nil {
		return nil, err
	}
	nonce, err := randomString(32)
	if err != nil {
		return nil, err
	}
	verifier, err := randomString(32)
	if err != nil {
		return nil, err
	}
	challenge := sha256.Sum256([]byte(verifier))

	listener, err := listen(opts.Port)
	if err != nil {
		return nil, err
	}
	port := listener.Addr().(*net.TCPAddr).Port
	redirectURI := "http://127.0.0.1:" + strconv.Itoa(port) + callbackPath

	returning := rec.ClientID != ""
	q := url.Values{
		"response_type":         {"code"},
		"redirect_uri":          {redirectURI},
		"scope":                 {scope},
		"resource":              {Resource},
		"state":                 {state},
		"nonce":                 {nonce},
		"code_challenge":        {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
		"ext_agent_host_id":     {rec.HostID},
	}
	if returning {
		q.Set("client_id", rec.ClientID)
		if rec.Email != "" {
			q.Set("login_hint", rec.Email)
		}
	} else {
		q.Set("client_id", dynamicClientID)
		q.Set("agent_name_hint", agentName)
	}
	authURL := c.Endpoints.Authorize + "?" + q.Encode()

	results := make(chan callback, 1)
	server := &http.Server{
		Handler:           callbackHandler(state, results),
		ReadHeaderTimeout: 10 * time.Second,
	}
	go func() { _ = server.Serve(listener) }()
	defer func() {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()

	c.say("Continue with ChatGPT: opening your browser to sign in...")
	open := c.OpenBrowser
	if open == nil {
		open = openBrowser
	}
	if err := open(authURL); err != nil {
		c.say("Could not open a browser. Open this URL to continue:")
	} else {
		c.say("If the browser did not open, visit:")
	}
	c.say(authURL)

	var cb callback
	timer := time.NewTimer(loginTimeout)
	defer timer.Stop()
	select {
	case cb = <-results:
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, fmt.Errorf("sign-in timed out after %s waiting for the browser", loginTimeout)
	}
	if cb.err != nil {
		return nil, cb.err
	}

	clientID := rec.ClientID
	switch {
	case !returning && (cb.clientID == "" || cb.clientID == dynamicClientID):
		return nil, errors.New("OpenAI did not return a client ID, so registration is incomplete; run the sign-in again")
	case !returning:
		clientID = cb.clientID
	case cb.clientID != "" && cb.clientID != rec.ClientID:
		return nil, fmt.Errorf("OpenAI returned a different client ID (%s) than this registration (%s); sign-in rejected", cb.clientID, rec.ClientID)
	}

	tok, err := c.exchangeCode(ctx, clientID, cb.code, verifier, redirectURI)
	if err != nil {
		return nil, err
	}
	idToken, err := c.verifyIDToken(ctx, tok.IDToken, clientID, nonce)
	if err != nil {
		return nil, err
	}
	var claims struct {
		Email string `json:"email"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return nil, fmt.Errorf("read ID token claims: %w", err)
	}

	result := &LoginResult{Email: claims.Email}
	_, err = c.Store.update(ctx, func(r *Record) error {
		if r.Subject != "" && r.Subject != idToken.Subject {
			return fmt.Errorf("signed in as a different account (%s) than the one this ReviewBot registration belongs to (%s); sign in with that account, or delete %s to start over", claims.Email, r.Email, c.Store.Path)
		}
		r.ClientID = clientID
		r.Issuer = idToken.Issuer
		r.Subject = idToken.Subject
		r.Email = claims.Email
		c.applyTokens(r, tok)
		r.IDToken = tok.IDToken
		r.Scopes = scopesOf(tok.Scope)
		result.PlanEnabled = r.PlanEnabled()
		result.FirstUse = !r.Welcomed && result.PlanEnabled
		if result.FirstUse {
			r.Welcomed = true
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return result, nil
}

// verifyIDToken checks the signature against the issuer's published keys,
// the issuer, the audience (the issued client ID), the expiry and the nonce
// of this attempt.
func (c *Client) verifyIDToken(ctx context.Context, raw, clientID, nonce string) (*oidc.IDToken, error) {
	if raw == "" {
		return nil, errors.New("OpenAI sign-in returned no ID token")
	}
	ctx = oidc.ClientContext(ctx, c.httpClient())
	provider, err := oidc.NewProvider(ctx, c.Endpoints.Issuer)
	if err != nil {
		return nil, fmt.Errorf("load OpenAI sign-in configuration: %w", err)
	}
	verifier := provider.Verifier(&oidc.Config{ClientID: clientID, Now: c.now})
	idToken, err := verifier.Verify(ctx, raw)
	if err != nil {
		return nil, fmt.Errorf("verify ID token: %w", err)
	}
	if idToken.Nonce != nonce {
		return nil, errors.New("verify ID token: nonce does not match this sign-in")
	}
	return idToken, nil
}

// listen opens the loopback listener before the browser is sent anywhere.
// OpenAI requires 127.0.0.1, not localhost.
func listen(port int) (net.Listener, error) {
	if port != 0 {
		l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
		if err != nil {
			return nil, fmt.Errorf("listen on 127.0.0.1:%d for the sign-in redirect: %w", port, err)
		}
		return l, nil
	}
	if l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(DefaultPort))); err == nil {
		return l, nil
	}
	return net.Listen("tcp", "127.0.0.1:0")
}

// callbackHandler takes the redirect. A request with the wrong state is
// refused and the wait goes on; the first valid one ends it.
func callbackHandler(state string, results chan<- callback) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(callbackPath, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("state") != state {
			http.Error(w, "This sign-in link is not the one ReviewBot is waiting for.", http.StatusBadRequest)
			return
		}
		var cb callback
		switch {
		case q.Get("error") == "access_denied":
			cb.err = &ai.Error{Kind: ai.ErrAuthRequired, Message: "Sign-in was cancelled in the browser"}
		case q.Get("error") != "":
			cb.err = fmt.Errorf("sign-in failed: %s %s", q.Get("error"), q.Get("error_description"))
		case q.Get("code") == "":
			cb.err = errors.New("sign-in failed: the redirect carried no authorization code")
		default:
			cb.code, cb.clientID = q.Get("code"), q.Get("client_id")
		}
		message := "Signed in. You can close this window and return to the terminal."
		if cb.err != nil {
			message = "Sign-in did not complete: " + cb.err.Error()
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = fmt.Fprintf(w, "<!doctype html><title>ReviewBot</title><p>%s</p>", html.EscapeString(message))
		select {
		case results <- cb:
		default:
		}
	})
	return mux
}
