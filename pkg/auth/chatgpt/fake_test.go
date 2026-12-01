package chatgpt

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/stretchr/testify/require"
)

// fakeOpenAI plays auth.openai.com: discovery, JWKS, authorization (driven
// by the test's browser), token and revocation endpoints.
type fakeOpenAI struct {
	t        *testing.T
	server   *httptest.Server
	key      *rsa.PrivateKey
	clientID string

	mu sync.Mutex
	// What the user does in the browser.
	subject, email string
	grantScope     string
	denied         bool
	// callbackClientID overrides the client_id put on the redirect; nil
	// means the issued ID on a first sign-in and none on a returning one.
	callbackClientID *string
	// nonceOverride replaces the nonce in the ID token.
	nonceOverride string
	// refreshStatus/refreshCode make refresh requests fail.
	refreshStatus int
	refreshCode   string
	revokeStatus  int

	codes         map[string]pendingCode
	refreshTokens map[string]bool
	lastAuthorize url.Values
	refreshes     int
	revoked       []string
	issued        int
}

type pendingCode struct {
	challenge, nonce, clientID, redirectURI string
}

func newFakeOpenAI(t *testing.T) *fakeOpenAI {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	require.NoError(t, err)
	f := &fakeOpenAI{
		t: t, key: key, clientID: "oaiapp_test",
		subject: "user-1", email: "user@example.com", grantScope: scope,
		codes: map[string]pendingCode{}, refreshTokens: map[string]bool{},
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", f.discovery)
	mux.HandleFunc("/jwks", f.jwks)
	mux.HandleFunc("/token", f.token)
	mux.HandleFunc("/revoke", f.revoke)
	f.server = httptest.NewServer(mux)
	t.Cleanup(f.server.Close)
	return f
}

func (f *fakeOpenAI) endpoints() Endpoints {
	return Endpoints{Issuer: f.server.URL, Authorize: f.server.URL + "/authorize", Token: f.server.URL + "/token"}
}

func (f *fakeOpenAI) client(path string) *Client {
	return &Client{Store: Store{Path: path}, Endpoints: f.endpoints(), HTTP: f.server.Client(), OpenBrowser: f.browser}
}

func (f *fakeOpenAI) discovery(w http.ResponseWriter, _ *http.Request) {
	_ = json.NewEncoder(w).Encode(map[string]any{
		"issuer":                                f.server.URL,
		"authorization_endpoint":                f.server.URL + "/authorize",
		"token_endpoint":                        f.server.URL + "/token",
		"jwks_uri":                              f.server.URL + "/jwks",
		"revocation_endpoint":                   f.server.URL + "/revoke",
		"id_token_signing_alg_values_supported": []string{"RS256"},
	})
}

func (f *fakeOpenAI) jwks(w http.ResponseWriter, _ *http.Request) {
	_ = json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{
		Key: &f.key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig",
	}}})
}

// browser follows the authorization URL as a user who approves (or
// denies) would, then hits the loopback redirect.
func (f *fakeOpenAI) browser(authURL string) error {
	u, err := url.Parse(authURL)
	if err != nil {
		return err
	}
	q := u.Query()
	f.mu.Lock()
	f.lastAuthorize = q
	redirect, _ := url.Parse(q.Get("redirect_uri"))
	back := url.Values{"state": {q.Get("state")}}
	if f.denied {
		back.Set("error", "access_denied")
	} else {
		code := "code-" + strconv.Itoa(len(f.codes)+1)
		clientID := q.Get("client_id")
		if clientID == dynamicClientID {
			clientID = f.clientID
		}
		f.codes[code] = pendingCode{q.Get("code_challenge"), q.Get("nonce"), clientID, q.Get("redirect_uri")}
		back.Set("code", code)
		back.Set("scope", f.grantScope)
		switch {
		case f.callbackClientID != nil:
			if *f.callbackClientID != "" {
				back.Set("client_id", *f.callbackClientID)
			}
		case q.Get("client_id") == dynamicClientID:
			back.Set("client_id", f.clientID)
		}
	}
	f.mu.Unlock()
	redirect.RawQuery = back.Encode()
	go func() {
		resp, err := http.Get(redirect.String())
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	return nil
}

func (f *fakeOpenAI) idToken(nonce string) string {
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: f.key},
		(&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k1"))
	require.NoError(f.t, err)
	claims, _ := json.Marshal(map[string]any{
		"iss": f.server.URL, "aud": f.clientID, "sub": f.subject, "email": f.email,
		"nonce": nonce, "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
	})
	jws, err := signer.Sign(claims)
	require.NoError(f.t, err)
	out, err := jws.CompactSerialize()
	require.NoError(f.t, err)
	return out
}

func oauthFail(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code})
}

func (f *fakeOpenAI) token(w http.ResponseWriter, r *http.Request) {
	require.NoError(f.t, r.ParseForm())
	f.mu.Lock()
	defer f.mu.Unlock()
	form := r.PostForm
	if form.Get("resource") != Resource {
		oauthFail(w, http.StatusBadRequest, "invalid_target")
		return
	}
	var nonce string
	switch form.Get("grant_type") {
	case "authorization_code":
		pending, ok := f.codes[form.Get("code")]
		delete(f.codes, form.Get("code"))
		sum := sha256.Sum256([]byte(form.Get("code_verifier")))
		if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != pending.challenge ||
			form.Get("client_id") != pending.clientID || form.Get("redirect_uri") != pending.redirectURI {
			oauthFail(w, http.StatusBadRequest, "invalid_grant")
			return
		}
		nonce = pending.nonce
		if f.nonceOverride != "" {
			nonce = f.nonceOverride
		}
	case "refresh_token":
		f.refreshes++
		if form.Get("scope") != "" || form.Get("client_id") != f.clientID {
			oauthFail(w, http.StatusBadRequest, "invalid_request")
			return
		}
		if f.refreshStatus != 0 {
			oauthFail(w, f.refreshStatus, f.refreshCode)
			return
		}
		if !f.refreshTokens[form.Get("refresh_token")] {
			oauthFail(w, http.StatusBadRequest, "refresh_token_reused")
			return
		}
		delete(f.refreshTokens, form.Get("refresh_token")) // rotation
	default:
		oauthFail(w, http.StatusBadRequest, "unsupported_grant_type")
		return
	}
	f.issued++
	refresh := fmt.Sprintf("refresh-%d", f.issued)
	f.refreshTokens[refresh] = true
	resp := map[string]any{
		"access_token": fmt.Sprintf("access-%d", f.issued), "refresh_token": refresh,
		"token_type": "Bearer", "expires_in": 3600, "scope": f.grantScope,
	}
	if nonce != "" {
		resp["id_token"] = f.idToken(nonce)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(resp)
}

func (f *fakeOpenAI) revoke(w http.ResponseWriter, r *http.Request) {
	require.NoError(f.t, r.ParseForm())
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.revokeStatus != 0 {
		w.WriteHeader(f.revokeStatus)
		return
	}
	if r.PostForm.Get("token_type_hint") != "refresh_token" || r.PostForm.Get("client_id") != f.clientID {
		oauthFail(w, http.StatusBadRequest, "invalid_request")
		return
	}
	f.revoked = append(f.revoked, r.PostForm.Get("token"))
	delete(f.refreshTokens, r.PostForm.Get("token"))
}
