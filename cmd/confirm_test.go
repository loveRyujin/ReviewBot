package cmd

import (
	"bytes"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfirmFrom(t *testing.T) {
	tests := []struct {
		name       string
		input      string
		defaultYes bool
		want       bool
		wantErr    string
	}{
		{name: "yes", input: "y\n", want: true},
		{name: "yes in words, any case", input: " YES \n", want: true},
		{name: "no", input: "n\n", defaultYes: true, want: false},
		{name: "no without a newline, CRLF", input: "n\r", defaultYes: true, want: false},
		{name: "empty line takes the default yes", input: "\n", defaultYes: true, want: true},
		{name: "empty line takes the default no", input: "\n", want: false},
		{name: "empty input never confirms", input: "", defaultYes: true, wantErr: "no answer"},
		{name: "unrecognized answer", input: "maybe\n", defaultYes: true, wantErr: `unrecognized answer "maybe"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			got, err := confirmFrom(strings.NewReader(tt.input), &out, "Commit?", tt.defaultYes)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.False(t, got)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.want, got)
			}
			hint := "[y/N]"
			if tt.defaultYes {
				hint = "[Y/n]"
			}
			assert.Contains(t, out.String(), "Commit? "+hint)
		})
	}
}
