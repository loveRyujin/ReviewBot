package form

import (
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSkipGitStillOffersProxy(t *testing.T) {
	m := NewModel()
	// Advance past the 4 AI inputs to step 1 (update Git? yes/no).
	for range 4 {
		m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	}
	require.Equal(t, 1, m.steps)

	// Move cursor from "true" to "false" and press enter.
	m.Update(tea.KeyMsg{Type: tea.KeyDown})
	_, cmd := m.Update(tea.KeyMsg{Type: tea.KeyEnter})
	assert.Nil(t, cmd, "skipping Git config must not quit before offering Proxy config")
	assert.Equal(t, 3, m.steps)
	assert.False(t, m.Cancelled())
}

func TestCancelMarksFormCancelled(t *testing.T) {
	for _, key := range []tea.KeyMsg{
		{Type: tea.KeyEsc},
		{Type: tea.KeyCtrlC},
	} {
		t.Run(key.String(), func(t *testing.T) {
			m := NewModel()
			m.Update(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune("openai")})
			_, cmd := m.Update(key)
			require.NotNil(t, cmd)
			assert.True(t, m.Cancelled())
		})
	}
}
