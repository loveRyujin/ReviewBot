package proxy

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"golang.org/x/net/proxy"
)

// defaultSocksPort is used when a SOCKS URL names no port.
const defaultSocksPort = "1080"

// ValidateSocksURL checks that raw is a valid socks5:// or socks5h:// URL
// with a host, without echoing credentials on parse failures.
func ValidateSocksURL(raw string) error {
	_, _, err := parseSocksURL(raw)
	return err
}

// parseSocksURL turns a SOCKS URL such as socks5://user:pass@host:port into
// the proxy address and the credentials to offer it, if any. socks5 and
// socks5h are both accepted; the dialer always lets the proxy resolve host
// names, so they behave the same. Errors never repeat the URL, which may
// hold a password.
func parseSocksURL(raw string) (string, *proxy.Auth, error) {
	if !strings.Contains(raw, "://") {
		return "", nil, errors.New("invalid SOCKS URL: missing scheme, use socks5://host:port")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", nil, fmt.Errorf("invalid SOCKS URL: %w", ErrInvalidURL)
	}
	switch scheme := strings.ToLower(u.Scheme); scheme {
	case "socks5", "socks5h":
	default:
		return "", nil, fmt.Errorf("invalid SOCKS URL: unsupported scheme %q, use socks5 or socks5h", scheme)
	}
	host := u.Hostname()
	if host == "" {
		return "", nil, errors.New("invalid SOCKS URL: missing host")
	}
	port := u.Port()
	if port == "" {
		port = defaultSocksPort
	}

	var auth *proxy.Auth
	if u.User != nil {
		password, _ := u.User.Password()
		auth = &proxy.Auth{User: u.User.Username(), Password: password}
	}
	return net.JoinHostPort(host, port), auth, nil
}
