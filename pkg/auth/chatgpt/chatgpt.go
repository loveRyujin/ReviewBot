// Package chatgpt signs ReviewBot in with "Sign in with ChatGPT" so that
// requests can use the user's ChatGPT plan instead of an API key.
//
// It follows OpenAI's open-source plan-usage flow
// (https://developers.openai.com/siwc/token-sharing-open-source): a browser
// authorization with PKCE and a loopback redirect, dynamic client
// registration on the first sign-in, and rotating refresh tokens kept in a
// local file readable only by the user.
package chatgpt

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"time"
)

const (
	// DefaultIssuer is OpenAI's OAuth and OpenID Connect issuer.
	DefaultIssuer = "https://auth.openai.com"
	// Resource is the API the tokens are issued for; plan requests go to it.
	Resource = "https://api.openai.com/v1"
	// UsageURL is where users review and limit their plan usage.
	UsageURL = "https://chatgpt.com/settings/usage"

	// dynamicClientID starts a first-time registration. It is never saved
	// or used for a token request: the callback returns the issued ID.
	dynamicClientID = "dynamic_agent_client"
	agentName       = "ReviewBot"
	scope           = "openid profile email offline_access resource.invoke chatgpt.tokens.use.direct"
	// planScope is the grant that lets the tokens spend the ChatGPT plan;
	// a valid ID token alone does not.
	planScope = "chatgpt.tokens.use.direct"

	// DefaultPort is the preferred loopback port for the redirect. Only the
	// port of a registered redirect URI may change between sign-ins.
	DefaultPort  = 1455
	callbackPath = "/auth/callback"

	// refreshMargin refreshes an access token this long before it expires.
	refreshMargin = 60 * time.Second
	// loginTimeout bounds the wait for the browser to come back.
	loginTimeout = 5 * time.Minute
)

// Endpoints are the OAuth endpoints. Tests point them at a fake server.
type Endpoints struct {
	// Issuer is the OpenID Connect issuer; its discovery document gives the
	// signing keys and the revocation endpoint.
	Issuer    string
	Authorize string
	Token     string
}

// DefaultEndpoints are OpenAI's production endpoints.
func DefaultEndpoints() Endpoints {
	return Endpoints{
		Issuer:    DefaultIssuer,
		Authorize: DefaultIssuer + "/api/accounts/authorize",
		Token:     DefaultIssuer + "/api/accounts/oauth/token",
	}
}

// Client signs in, keeps the tokens fresh and signs out.
type Client struct {
	Store     Store
	Endpoints Endpoints
	// HTTP carries the OAuth requests; it should honor the user's proxy.
	HTTP *http.Client
	// OpenBrowser opens the authorization page; nil uses the system browser.
	OpenBrowser func(url string) error
	// Out receives the sign-in instructions; nil discards them.
	Out io.Writer
	// Now is the clock; nil uses time.Now.
	Now func() time.Time
}

// New returns a client for the production endpoints that keeps its sign-in
// in path.
func New(path string, httpClient *http.Client) *Client {
	return &Client{Store: Store{Path: path}, Endpoints: DefaultEndpoints(), HTTP: httpClient}
}

func (c *Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return http.DefaultClient
}

// say writes a line of sign-in instructions; a failed write is ignored.
func (c *Client) say(line string) { _, _ = fmt.Fprintln(c.out(), line) }

func (c *Client) out() io.Writer {
	if c.Out != nil {
		return c.Out
	}
	return io.Discard
}

// randomString returns n random bytes, base64url-encoded without padding.
func randomString(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// newHostID makes the opaque per-host identifier OpenAI asks for, in its
// urn:uuid form with a random (version 4) UUID.
func newHostID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("urn:uuid:%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// DefaultPath is where the sign-in is kept inside ReviewBot's config dir.
func DefaultPath(configDir string) string {
	return filepath.Join(configDir, "auth", "chatgpt.json")
}
