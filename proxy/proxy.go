package proxy

import (
	"crypto/tls"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/net/http/httpguts"
	"golang.org/x/net/proxy"
)

// minResponseHeaderTimeout bounds the wait for response headers. A
// non-streaming completion sends its headers only once the model has
// finished, which can take minutes, so this is never shorter than that.
const minResponseHeaderTimeout = 10 * time.Minute

type customTransport struct {
	transport http.RoundTripper
	headers   http.Header
	// idle is the longest gap allowed between reads of a response body;
	// zero means no limit.
	idle time.Duration
}

// RoundTrip adds custom headers and forwards HTTP requests
func (c *customTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if c.transport == nil {
		return nil, fmt.Errorf("origin transport is not set")
	}

	// Clone the request so RoundTrip never mutates the caller's request.
	outReq := req.Clone(req.Context())
	for key, values := range c.headers {
		for _, value := range values {
			outReq.Header.Add(key, value)
		}
	}

	resp, err := c.transport.RoundTrip(outReq)
	if err != nil || c.idle <= 0 || resp.Body == nil {
		return resp, err
	}
	resp.Body = newIdleBody(resp.Body, c.idle)
	return resp, nil
}

// ParseHeaders splits a comma-separated list only where a new HTTP field starts.
func ParseHeaders(input string) []string {
	if input == "" {
		return nil
	}
	parts := strings.Split(input, ",")
	var headers []string
	start := 0
	for i := 1; i < len(parts); i++ {
		key, _, ok := strings.Cut(parts[i], "=")
		if ok && httpguts.ValidHeaderFieldName(strings.TrimSpace(key)) {
			headers = append(headers, strings.Join(parts[start:i], ","))
			start = i
			parts[i] = strings.TrimLeft(parts[i], " \t")
		}
	}
	return append(headers, strings.Join(parts[start:], ","))
}

// toHTTPHeaders converts a slice of strings in the format "Key=Value" to http.Header.
func toHTTPHeaders(headers []string) http.Header {
	httpHeaders := make(http.Header)
	for _, header := range headers {
		key, value, ok := strings.Cut(header, "=")
		if !ok {
			continue
		}

		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if key == "" || value == "" {
			continue // Skip empty keys or values
		}

		httpHeaders.Add(key, value)
	}

	return httpHeaders
}

// ErrInvalidURL is returned instead of net/url's raw parse error, which can
// echo credentials or fragments of them (for example when a password contains
// an unencoded '/' or '?').
var ErrInvalidURL = errors.New("invalid URL (details redacted; check scheme, host, port, and percent-encode special characters in credentials)")

// Config tracks proxy configuration fields.
type Config struct {
	ProxyURL   string
	SocksURL   string
	Timeout    time.Duration
	Headers    []string
	SkipVerify bool
}

// New builds an HTTP client for model APIs.
//
// Timeout does not cap a whole request, since a streamed review can run for
// minutes. It bounds connecting (dial and TLS handshake) and each gap while
// a response body is read; waiting for response headers is allowed at least
// minResponseHeaderTimeout. Requests are still cancelled by their context.
func (cfg *Config) New() (*http.Client, error) {
	dialer := &net.Dialer{Timeout: cfg.Timeout, KeepAlive: 30 * time.Second}
	transport := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		DialContext:         dialer.DialContext,
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: cfg.Timeout,
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: cfg.SkipVerify,
		},
	}
	if cfg.Timeout > 0 {
		transport.ResponseHeaderTimeout = max(cfg.Timeout, minResponseHeaderTimeout)
	}

	// Configure proxy settings if provided.
	if cfg.ProxyURL != "" {
		proxyURL, err := url.Parse(cfg.ProxyURL)
		if err != nil {
			return nil, fmt.Errorf("invalid proxy URL: %w", ErrInvalidURL)
		}
		transport.Proxy = http.ProxyURL(proxyURL)
	} else if cfg.SocksURL != "" {
		addr, auth, err := parseSocksURL(cfg.SocksURL)
		if err != nil {
			return nil, err
		}
		socks, err := proxy.SOCKS5("tcp", addr, auth, dialer)
		if err != nil {
			return nil, fmt.Errorf("can't connect to the SOCKS5 proxy: %s", err)
		}
		contextDialer, ok := socks.(proxy.ContextDialer)
		if !ok {
			return nil, fmt.Errorf("SOCKS5 dialer does not support contexts")
		}
		transport.Proxy = nil
		transport.DialContext = contextDialer.DialContext
	}

	// Create the HTTP client with the custom transport and headers.
	httpClient := &http.Client{
		Transport: &customTransport{
			transport: transport,
			headers:   toHTTPHeaders(cfg.Headers),
			idle:      cfg.Timeout,
		},
	}

	return httpClient, nil
}
