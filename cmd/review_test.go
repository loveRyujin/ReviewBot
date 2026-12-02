package cmd

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/loveRyujin/ReviewBot/pkg/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// countingReader yields an endless stream of 'x' and counts bytes served.
type countingReader struct{ n int }

func (r *countingReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 'x'
	}
	r.n += len(p)
	return len(p), nil
}

type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func TestReadDiffInput(t *testing.T) {
	const limit = 10
	tests := []struct {
		name    string
		r       io.Reader
		want    string
		wantErr string
	}{
		{name: "empty", r: strings.NewReader(""), want: ""},
		{name: "under the limit", r: strings.NewReader("diff"), want: "diff"},
		{name: "one byte under the limit", r: strings.NewReader(strings.Repeat("a", limit-1)), want: strings.Repeat("a", limit-1)},
		{name: "at the limit", r: strings.NewReader(strings.Repeat("a", limit)), wantErr: "git diff input size exceeds limit"},
		{name: "over the limit", r: strings.NewReader(strings.Repeat("a", 3*limit)), wantErr: "git diff input size exceeds limit"},
		{name: "read error", r: failingReader{}, wantErr: "boom"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := readDiffInput(tt.r, limit)
			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestReadDiffInputStopsAtLimit(t *testing.T) {
	r := &countingReader{}
	_, err := readDiffInput(r, 1024)
	require.EqualError(t, err, "git diff input size exceeds limit")
	assert.LessOrEqual(t, r.n, 1024, "must not read past the limit")
}

func withMaxInputSize(t *testing.T, size int) {
	t.Helper()
	previous := globalConfig
	globalConfig = config.NewDefault()
	globalConfig.Git.MaxInputSize = size
	t.Cleanup(func() { globalConfig = previous })
}

func TestProcessStdinInputEnforcesLimitOnPipe(t *testing.T) {
	withMaxInputSize(t, 1024)
	r, w, err := os.Pipe()
	require.NoError(t, err)
	previous := os.Stdin
	os.Stdin = r
	t.Cleanup(func() {
		os.Stdin = previous
		_ = r.Close()
	})
	go func() {
		// Write far more than the limit; the write fails once the reader closes.
		_, _ = w.Write([]byte(strings.Repeat("x", 64*1024)))
		_ = w.Close()
	}()

	_, err = processStdinInput()
	require.EqualError(t, err, "git diff input size exceeds limit")
}

func TestProcessFileInputLimit(t *testing.T) {
	withMaxInputSize(t, 16)
	dir := t.TempDir()
	small := filepath.Join(dir, "small.diff")
	big := filepath.Join(dir, "big.diff")
	require.NoError(t, os.WriteFile(small, []byte("diff"), 0o600))
	require.NoError(t, os.WriteFile(big, []byte(strings.Repeat("x", 64)), 0o600))

	got, err := processFileInput(small)
	require.NoError(t, err)
	assert.Equal(t, "diff", got)

	_, err = processFileInput(big)
	require.EqualError(t, err, "git diff input size exceeds limit")
}
