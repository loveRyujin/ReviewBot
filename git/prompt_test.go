package git

import "testing"

// TestGetCommitMessageTmplKeepsSpecialCharacters guards against HTML escaping
// in the final commit message.
func TestGetCommitMessageTmplKeepsSpecialCharacters(t *testing.T) {
	got, err := GetCommitMessageTmpl(map[string]any{
		CommitMessagePrefix:  "fix",
		CommitMessageTitle:   `handle "a" & 'b'`,
		CommitMessageSummary: "- compare a < b && c > d",
	})
	if err != nil {
		t.Fatalf("GetCommitMessageTmpl: %v", err)
	}

	want := "fix: handle \"a\" & 'b'\n\n- compare a < b && c > d"
	if got != want && got != want+"\n" {
		t.Fatalf("commit message escaped:\ngot  %q\nwant %q", got, want)
	}
}
