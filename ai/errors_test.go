package ai

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestError(t *testing.T) {
	cause := errors.New("cause")
	tests := []struct {
		name     string
		err      *Error
		wantText string
	}{
		{
			name:     "message only",
			err:      &Error{Kind: ErrFailed, Message: "failed"},
			wantText: "failed",
		},
		{
			name:     "message, request id and hint",
			err:      &Error{Kind: ErrQuotaExceeded, Message: "Usage limit reached", RequestID: "req_1", Hint: "Manage usage"},
			wantText: "Usage limit reached (request id: req_1)\nManage usage",
		},
		{
			name:     "falls back to the cause",
			err:      &Error{Kind: ErrTransient, Err: cause},
			wantText: "cause",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.wantText, tt.err.Error())
			wrapped := fmt.Errorf("review: %w", tt.err)
			assert.Equal(t, tt.err.Kind, KindOf(wrapped))
		})
	}
	assert.ErrorIs(t, &Error{Err: cause}, cause)
	assert.Equal(t, ErrorKind(""), KindOf(cause))
}
