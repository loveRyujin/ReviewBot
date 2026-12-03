package proxy

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/net/proxy"
)

// socksServer is a minimal SOCKS5 server (RFC 1928, CONNECT only) with
// optional username/password auth (RFC 1929), for tests.
type socksServer struct {
	ln       net.Listener
	user     string
	password string

	mu      sync.Mutex
	targets []string
}

func startSocksServer(t *testing.T, user, password string) *socksServer {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	s := &socksServer{ln: ln, user: user, password: password}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return s
}

func (s *socksServer) addr() string { return s.ln.Addr().String() }

func (s *socksServer) connected() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.targets...)
}

func (s *socksServer) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	r := bufio.NewReader(conn)
	target, err := s.handshake(r, conn)
	if err != nil {
		return
	}
	upstream, err := net.Dial("tcp", target)
	if err != nil {
		_, _ = conn.Write([]byte{5, 5, 0, 1, 0, 0, 0, 0, 0, 0})
		return
	}
	defer func() { _ = upstream.Close() }()
	s.mu.Lock()
	s.targets = append(s.targets, target)
	s.mu.Unlock()
	if _, err := conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0}); err != nil {
		return
	}
	go func() { _, _ = io.Copy(upstream, r) }()
	_, _ = io.Copy(conn, upstream)
}

func (s *socksServer) handshake(r *bufio.Reader, w io.Writer) (string, error) {
	head := make([]byte, 2)
	if _, err := io.ReadFull(r, head); err != nil || head[0] != 5 {
		return "", errors.New("bad greeting")
	}
	methods := make([]byte, head[1])
	if _, err := io.ReadFull(r, methods); err != nil {
		return "", err
	}
	want := byte(0)
	if s.user != "" {
		want = 2
	}
	if !bytesContain(methods, want) {
		_, _ = w.Write([]byte{5, 0xff})
		return "", errors.New("no acceptable method")
	}
	if _, err := w.Write([]byte{5, want}); err != nil {
		return "", err
	}
	if want == 2 {
		if err := s.authenticate(r, w); err != nil {
			return "", err
		}
	}

	req := make([]byte, 4)
	if _, err := io.ReadFull(r, req); err != nil || req[1] != 1 {
		return "", errors.New("bad request")
	}
	var host string
	switch req[3] {
	case 1:
		ip := make([]byte, 4)
		if _, err := io.ReadFull(r, ip); err != nil {
			return "", err
		}
		host = net.IP(ip).String()
	case 3:
		n, err := r.ReadByte()
		if err != nil {
			return "", err
		}
		name := make([]byte, n)
		if _, err := io.ReadFull(r, name); err != nil {
			return "", err
		}
		host = string(name)
	default:
		return "", errors.New("unsupported address type")
	}
	port := make([]byte, 2)
	if _, err := io.ReadFull(r, port); err != nil {
		return "", err
	}
	return net.JoinHostPort(host, strconv.Itoa(int(binary.BigEndian.Uint16(port)))), nil
}

func (s *socksServer) authenticate(r *bufio.Reader, w io.Writer) error {
	read := func() (string, error) {
		n, err := r.ReadByte()
		if err != nil {
			return "", err
		}
		b := make([]byte, n)
		_, err = io.ReadFull(r, b)
		return string(b), err
	}
	if v, err := r.ReadByte(); err != nil || v != 1 {
		return errors.New("bad auth version")
	}
	user, err := read()
	if err != nil {
		return err
	}
	password, err := read()
	if err != nil {
		return err
	}
	if user != s.user || password != s.password {
		_, _ = w.Write([]byte{1, 1})
		return errors.New("bad credentials")
	}
	_, err = w.Write([]byte{1, 0})
	return err
}

func bytesContain(b []byte, v byte) bool {
	for _, x := range b {
		if x == v {
			return true
		}
	}
	return false
}

func TestConfig_New_SocksProxyCarriesRequests(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "via socks")
	}))
	defer backend.Close()

	tests := []struct {
		name     string
		user     string
		password string
		url      func(addr string) string
	}{
		{name: "socks5 without auth", url: func(addr string) string { return "socks5://" + addr }},
		{name: "socks5h without auth", url: func(addr string) string { return "socks5h://" + addr }},
		{
			name: "socks5 with userinfo auth", user: "alice", password: "s3cr:et",
			url: func(addr string) string { return "socks5://alice:s3cr%3Aet@" + addr },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := startSocksServer(t, tt.user, tt.password)
			client, err := (&Config{SocksURL: tt.url(server.addr()), Timeout: 5 * time.Second}).New()
			require.NoError(t, err)

			resp, err := client.Get(backend.URL)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			body, err := io.ReadAll(resp.Body)
			require.NoError(t, err)

			assert.Equal(t, "via socks", string(body))
			assert.Equal(t, []string{backend.Listener.Addr().String()}, server.connected())
		})
	}
}

func TestConfig_New_SocksProxyRejectsWrongCredentials(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer backend.Close()
	server := startSocksServer(t, "alice", "right")

	client, err := (&Config{SocksURL: "socks5://alice:wrong@" + server.addr(), Timeout: 5 * time.Second}).New()
	require.NoError(t, err)
	_, err = client.Get(backend.URL)
	assert.Error(t, err)
	assert.Empty(t, server.connected())
}

func TestParseSocksURL(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		wantAddr string
		wantAuth *proxy.Auth
		wantErr  string
	}{
		{name: "socks5 host and port", raw: "socks5://127.0.0.1:1080", wantAddr: "127.0.0.1:1080"},
		{name: "socks5h host name", raw: "socks5h://proxy.example.com:9050", wantAddr: "proxy.example.com:9050"},
		{name: "scheme is case-insensitive", raw: "SOCKS5://proxy.example.com:1080", wantAddr: "proxy.example.com:1080"},
		{name: "default port", raw: "socks5://proxy.example.com", wantAddr: "proxy.example.com:1080"},
		{name: "ipv6 default port", raw: "socks5://[::1]", wantAddr: "[::1]:1080"},
		{
			name: "user and password", raw: "socks5://bob:p%40ss@proxy.example.com:1080",
			wantAddr: "proxy.example.com:1080", wantAuth: &proxy.Auth{User: "bob", Password: "p@ss"},
		},
		{
			name: "user only", raw: "socks5://bob@proxy.example.com:1080",
			wantAddr: "proxy.example.com:1080", wantAuth: &proxy.Auth{User: "bob"},
		},
		{name: "bare host:port", raw: "127.0.0.1:1080", wantErr: "missing scheme"},
		{name: "bare host name:port", raw: "localhost:1080", wantErr: "missing scheme"},
		{name: "http scheme", raw: "http://proxy.example.com:8080", wantErr: `unsupported scheme "http"`},
		{name: "socks4 scheme", raw: "socks4://proxy.example.com:1080", wantErr: `unsupported scheme "socks4"`},
		{name: "missing host", raw: "socks5://:1080", wantErr: "missing host"},
		{name: "unparsable", raw: "socks5://%zz", wantErr: "invalid SOCKS URL"},
		{name: "unparsable with password", raw: "socks5://bob:hunter2@%zz", wantErr: "invalid SOCKS URL"},
		{name: "password with unencoded slash", raw: "socks5://bob:S3CRETX/Y@proxy.example:1080", wantErr: "invalid SOCKS URL"},
		{name: "password with unencoded question mark", raw: "socks5://bob:S3CRETX?Y@proxy.example:1080", wantErr: "invalid SOCKS URL"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			addr, auth, err := parseSocksURL(tt.raw)
			if tt.wantErr != "" {
				require.Error(t, err)
				assert.Contains(t, err.Error(), tt.wantErr)
				assert.NotContains(t, err.Error(), "hunter2")
				assert.NotContains(t, err.Error(), "S3CRETX")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantAddr, addr)
			assert.Equal(t, tt.wantAuth, auth)
		})
	}
}

func TestConfig_New_BadSocksURL(t *testing.T) {
	_, err := (&Config{SocksURL: "http://proxy.example.com:8080"}).New()
	require.Error(t, err)
	assert.Contains(t, err.Error(), "unsupported scheme")
}

func TestConfig_New_SocksKeepsTimeouts(t *testing.T) {
	client, err := (&Config{SocksURL: "socks5://127.0.0.1:1080", Timeout: 30 * time.Second}).New()
	require.NoError(t, err)
	ct := client.Transport.(*customTransport)
	assert.Equal(t, 30*time.Second, ct.idle)
	inner := ct.transport.(*http.Transport)
	assert.Equal(t, minResponseHeaderTimeout, inner.ResponseHeaderTimeout)
	assert.Equal(t, 30*time.Second, inner.TLSHandshakeTimeout)
	assert.Nil(t, inner.Proxy)
}
