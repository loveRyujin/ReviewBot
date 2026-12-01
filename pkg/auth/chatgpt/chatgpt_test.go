package chatgpt

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/loveRyujin/ReviewBot/ai"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func authPath(t *testing.T) string {
	return filepath.Join(t.TempDir(), "auth", "chatgpt.json")
}

func login(t *testing.T, c *Client) (*LoginResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	return c.Login(ctx, LoginOptions{})
}

func TestFirstAndReturningLogin(t *testing.T) {
	f := newFakeOpenAI(t)
	path := authPath(t)
	c := f.client(path)

	res, err := login(t, c)
	require.NoError(t, err)
	assert.Equal(t, &LoginResult{Email: "user@example.com", PlanEnabled: true, FirstUse: true}, res)

	first := f.lastAuthorize
	assert.Equal(t, dynamicClientID, first.Get("client_id"))
	assert.Equal(t, agentName, first.Get("agent_name_hint"))
	assert.Equal(t, scope, first.Get("scope"))
	assert.Equal(t, Resource, first.Get("resource"))
	assert.Equal(t, "S256", first.Get("code_challenge_method"))
	assert.Equal(t, "code", first.Get("response_type"))
	assert.Empty(t, first.Get("login_hint"))
	assert.Empty(t, first.Get("id_token_hint"), "the URL is printed, so it must not carry tokens")
	assert.Regexp(t, `^http://127\.0\.0\.1:\d+/auth/callback$`, first.Get("redirect_uri"))
	hostID := first.Get("ext_agent_host_id")
	assert.Regexp(t, `^urn:uuid:[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`, hostID)

	rec, err := c.Store.Load()
	require.NoError(t, err)
	assert.Equal(t, "oaiapp_test", rec.ClientID)
	assert.Equal(t, "user-1", rec.Subject)
	assert.Equal(t, "access-1", rec.AccessToken)
	assert.Equal(t, "refresh-1", rec.RefreshToken)
	assert.True(t, rec.PlanEnabled())
	if runtime.GOOS != "windows" {
		info, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, os.FileMode(0o600), info.Mode().Perm())
	}

	// A fresh access token is used as is.
	tok, err := c.Token(t.Context())
	require.NoError(t, err)
	assert.Equal(t, "access-1", tok)
	assert.Zero(t, f.refreshes)

	// Signing in again reuses the registration and the host ID.
	res, err = login(t, c)
	require.NoError(t, err)
	assert.False(t, res.FirstUse, "the plan notice is shown once")
	again := f.lastAuthorize
	assert.Equal(t, "oaiapp_test", again.Get("client_id"))
	assert.Empty(t, again.Get("agent_name_hint"))
	assert.Equal(t, "user@example.com", again.Get("login_hint"))
	assert.Equal(t, hostID, again.Get("ext_agent_host_id"))
	assert.NotEqual(t, first.Get("state"), again.Get("state"))
	assert.NotEqual(t, first.Get("nonce"), again.Get("nonce"))
}

func TestLoginFailures(t *testing.T) {
	empty, other := "", "oaiapp_other"
	tests := []struct {
		name      string
		returning bool
		setup     func(f *fakeOpenAI)
		wantErr   string
		wantKind  ai.ErrorKind
	}{
		{
			name:    "first sign-in without an issued client ID",
			setup:   func(f *fakeOpenAI) { f.callbackClientID = &empty },
			wantErr: "registration is incomplete",
		},
		{
			name:    "first sign-in returning the dynamic client ID",
			setup:   func(f *fakeOpenAI) { s := dynamicClientID; f.callbackClientID = &s },
			wantErr: "registration is incomplete",
		},
		{
			name:      "returning sign-in with another client ID",
			returning: true,
			setup:     func(f *fakeOpenAI) { f.callbackClientID = &other },
			wantErr:   "different client ID",
		},
		{
			name:     "user denies access",
			setup:    func(f *fakeOpenAI) { f.denied = true },
			wantErr:  "cancelled",
			wantKind: ai.ErrAuthRequired,
		},
		{
			name:    "ID token for another attempt",
			setup:   func(f *fakeOpenAI) { f.nonceOverride = "stale" },
			wantErr: "nonce does not match",
		},
		{
			name:      "returning sign-in as another account",
			returning: true,
			setup:     func(f *fakeOpenAI) { f.subject, f.email = "user-2", "other@example.com" },
			wantErr:   "different account",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeOpenAI(t)
			c := f.client(authPath(t))
			if tt.returning {
				_, err := login(t, c)
				require.NoError(t, err)
			}
			before, err := c.Store.Load()
			require.NoError(t, err)
			tt.setup(f)
			_, err = login(t, c)
			require.ErrorContains(t, err, tt.wantErr)
			if tt.wantKind != "" {
				assert.Equal(t, tt.wantKind, ai.KindOf(err))
			}
			after, err := c.Store.Load()
			require.NoError(t, err)
			// The host ID is saved before a host's first sign-in, by design;
			// nothing else may change.
			assert.NotEmpty(t, after.HostID)
			if before.HostID == "" {
				before.HostID = after.HostID
			}
			assert.Equal(t, before, after, "a failed sign-in must not change the saved one")
		})
	}
}

func TestLoginIgnoresForeignCallbacks(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(authPath(t))
	browser := c.OpenBrowser
	c.OpenBrowser = func(authURL string) error {
		// A stale tab hits the redirect with another state first.
		redirect := strings.SplitN(authURL, "redirect_uri=", 2)[1]
		redirect, _, _ = strings.Cut(redirect, "&")
		redirect = strings.NewReplacer("%3A", ":", "%2F", "/").Replace(redirect)
		resp, err := http.Get(redirect + "?state=wrong&code=evil")
		require.NoError(t, err)
		assert.Equal(t, http.StatusBadRequest, resp.StatusCode)
		_ = resp.Body.Close()
		return browser(authURL)
	}
	res, err := login(t, c)
	require.NoError(t, err)
	assert.Equal(t, "user@example.com", res.Email)
}

func TestLoginWithoutPlanScope(t *testing.T) {
	f := newFakeOpenAI(t)
	f.grantScope = "openid profile email offline_access"
	c := f.client(authPath(t))
	res, err := login(t, c)
	require.NoError(t, err)
	assert.False(t, res.PlanEnabled)
	assert.False(t, res.FirstUse)
	_, err = c.Token(t.Context())
	assert.Equal(t, ai.ErrNotEligible, ai.KindOf(err))
}

func TestLoginOnExplicitPort(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(authPath(t))
	// An explicitly chosen port (an SSH tunnel's) must not silently move.
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = busy.Close() }()
	_, err = c.Login(t.Context(), LoginOptions{Port: busy.Addr().(*net.TCPAddr).Port})
	require.ErrorContains(t, err, "listen on 127.0.0.1:")

	// A free explicit port is used as given.
	free, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	port := free.Addr().(*net.TCPAddr).Port
	require.NoError(t, free.Close())
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	_, err = c.Login(ctx, LoginOptions{Port: port})
	require.NoError(t, err)
	assert.Equal(t, fmt.Sprintf("http://127.0.0.1:%d/auth/callback", port), f.lastAuthorize.Get("redirect_uri"))
}

func TestTokenRefresh(t *testing.T) {
	tests := []struct {
		name          string
		status        int
		code          string
		wantKind      ai.ErrorKind
		wantForgotten bool
	}{
		{name: "rotates the refresh token"},
		{name: "dead refresh token", status: http.StatusBadRequest, code: "invalid_grant", wantKind: ai.ErrAuthRequired, wantForgotten: true},
		{name: "reused refresh token", status: http.StatusBadRequest, code: "refresh_token_reused", wantKind: ai.ErrAuthRequired, wantForgotten: true},
		{name: "server unavailable", status: http.StatusServiceUnavailable, code: "temporarily_unavailable", wantKind: ai.ErrTransient},
		{name: "client no longer accepted", status: http.StatusUnauthorized, code: "invalid_client", wantKind: ai.ErrFailed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeOpenAI(t)
			c := f.client(authPath(t))
			_, err := login(t, c)
			require.NoError(t, err)
			expire(t, c)
			f.refreshStatus, f.refreshCode = tt.status, tt.code

			tok, err := c.Token(t.Context())
			rec, loadErr := c.Store.Load()
			require.NoError(t, loadErr)
			if tt.wantKind == "" {
				require.NoError(t, err)
				assert.Equal(t, "access-2", tok)
				assert.Equal(t, "refresh-2", rec.RefreshToken)
				assert.WithinDuration(t, time.Now().Add(time.Hour), rec.ExpiresAt, time.Minute)
				return
			}
			assert.Equal(t, tt.wantKind, ai.KindOf(err))
			if tt.wantForgotten {
				assert.False(t, rec.SignedIn())
				assert.Equal(t, "oaiapp_test", rec.ClientID, "the registration is kept for the next sign-in")
				assert.NotEmpty(t, rec.HostID)
			} else {
				assert.Equal(t, "refresh-1", rec.RefreshToken, "a temporary failure keeps the credentials")
			}
		})
	}
}

// Two runs that need a refresh at once must rotate the token only once.
func TestConcurrentRefresh(t *testing.T) {
	f := newFakeOpenAI(t)
	path := authPath(t)
	_, err := login(t, f.client(path))
	require.NoError(t, err)
	expire(t, f.client(path))

	var wg sync.WaitGroup
	tokens := make([]string, 4)
	errs := make([]error, 4)
	for i := range tokens {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tokens[i], errs[i] = f.client(path).Token(t.Context())
		}()
	}
	wg.Wait()
	for i := range tokens {
		require.NoError(t, errs[i])
		assert.Equal(t, "access-2", tokens[i])
	}
	assert.Equal(t, 1, f.refreshes)
}

func TestTokenNotSignedIn(t *testing.T) {
	c := newFakeOpenAI(t).client(authPath(t))
	_, err := c.Token(t.Context())
	assert.Equal(t, ai.ErrAuthRequired, ai.KindOf(err))
	assert.Contains(t, err.Error(), "reviewbot auth login openai")
}

func TestLogout(t *testing.T) {
	tests := []struct {
		name         string
		revokeStatus int
		wantErr      error
	}{
		{name: "revoked"},
		{name: "revocation unconfirmed", revokeStatus: http.StatusInternalServerError, wantErr: ErrRevocationUnconfirmed},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeOpenAI(t)
			c := f.client(authPath(t))
			_, err := login(t, c)
			require.NoError(t, err)
			f.revokeStatus = tt.revokeStatus

			err = c.Logout(t.Context())
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, []string{"refresh-1"}, f.revoked)
			}
			rec, err := c.Store.Load()
			require.NoError(t, err)
			assert.False(t, rec.SignedIn())
			assert.Empty(t, rec.IDToken)
			assert.Equal(t, "oaiapp_test", rec.ClientID)
			assert.Equal(t, "user@example.com", rec.Email)
			assert.NotEmpty(t, rec.HostID)

			status, err := c.Status()
			require.NoError(t, err)
			assert.False(t, status.SignedIn)
			require.NoError(t, c.Logout(t.Context()), "signing out twice is fine")
		})
	}
}

func TestLoginCancelled(t *testing.T) {
	f := newFakeOpenAI(t)
	c := f.client(authPath(t))
	c.OpenBrowser = func(string) error { return errors.New("no browser") }
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	var out strings.Builder
	c.Out = &out
	_, err := c.Login(ctx, LoginOptions{})
	require.ErrorIs(t, err, context.DeadlineExceeded)
	assert.Contains(t, out.String(), "Continue with ChatGPT")
	assert.Contains(t, out.String(), "Open this URL to continue")
}

func expire(t *testing.T, c *Client) {
	t.Helper()
	_, err := c.Store.update(t.Context(), func(r *Record) error {
		r.ExpiresAt = time.Now().Add(-time.Minute)
		return nil
	})
	require.NoError(t, err)
}
