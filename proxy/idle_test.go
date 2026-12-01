package proxy

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestIdleTimeout checks that the timeout bounds gaps between chunks, not
// the whole response: a stream that keeps sending outlives the timeout.
func TestIdleTimeout(t *testing.T) {
	const timeout = 150 * time.Millisecond
	tests := []struct {
		name    string
		gap     time.Duration
		chunks  int
		wantErr bool
	}{
		{name: "active stream longer than the timeout", gap: timeout / 3, chunks: 9},
		{name: "stalled stream", gap: 3 * timeout, chunks: 2, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				flusher := w.(http.Flusher)
				for i := range tt.chunks {
					if i > 0 {
						select {
						case <-time.After(tt.gap):
						case <-r.Context().Done():
							return
						}
					}
					_, _ = io.WriteString(w, "chunk\n")
					flusher.Flush()
				}
			}))
			defer server.Close()

			client, err := (&Config{Timeout: timeout}).New()
			require.NoError(t, err)
			start := time.Now()
			resp, err := client.Get(server.URL)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			body, err := io.ReadAll(resp.Body)
			if tt.wantErr {
				require.ErrorIs(t, err, os.ErrDeadlineExceeded)
				assert.Contains(t, err.Error(), "no response data received")
				return
			}
			require.NoError(t, err)
			assert.Len(t, body, tt.chunks*len("chunk\n"))
			assert.Greater(t, time.Since(start), timeout, "the stream should outlive the idle timeout")
		})
	}
}
