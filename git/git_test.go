package git

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCommandAddRequiresPaths verifies Add rejects empty input.
func TestCommandAddRequiresPaths(t *testing.T) {
	cmd := (&Config{DiffUnified: 3}).New()
	if _, err := cmd.Add(); err == nil {
		t.Fatalf("expected error when calling Add with no paths")
	}
}

// TestCommandAddStagesFile ensures Add stages the file.
func TestCommandAddStagesFile(t *testing.T) {
	setupRepo(t)

	if err := os.WriteFile("foo.txt", []byte("hello"), 0o644); err != nil {
		t.Fatalf("write foo.txt: %v", err)
	}

	cmd := (&Config{DiffUnified: 3}).New()
	if _, err := cmd.Add("foo.txt"); err != nil {
		t.Fatalf("cmd.Add: %v", err)
	}

	status := gitRun(t, "status", "--short")
	if !strings.Contains(status, "A  foo.txt") {
		t.Fatalf("expected foo.txt to be staged, git status: %q", status)
	}
}

// TestCommandDiffFiles verifies staged diffs are returned.
func TestCommandDiffFiles(t *testing.T) {
	setupRepo(t)

	if err := os.WriteFile("foo.txt", []byte("hello"), 0o644); err != nil {
		t.Fatalf("write foo.txt: %v", err)
	}

	cmd := (&Config{DiffUnified: 3}).New()
	if _, err := cmd.Add("foo.txt"); err != nil {
		t.Fatalf("cmd.Add: %v", err)
	}

	diff, err := cmd.DiffFiles()
	if err != nil {
		t.Fatalf("DiffFiles: %v", err)
	}
	if !strings.Contains(diff, "foo.txt") {
		t.Fatalf("diff should include foo.txt, got: %q", diff)
	}
}

// TestCommandDiffFilesNoChanges expects error when nothing staged.
func TestCommandDiffFilesNoChanges(t *testing.T) {
	setupRepo(t)

	cmd := (&Config{DiffUnified: 3}).New()
	if _, err := cmd.DiffFiles(); err == nil {
		t.Fatalf("expected error when no staged changes")
	}
}

// TestCommandCommit ensures commit succeeds and cleans working tree.
func TestCommandCommit(t *testing.T) {
	setupRepo(t)

	if err := os.WriteFile("foo.txt", []byte("hello"), 0o644); err != nil {
		t.Fatalf("write foo.txt: %v", err)
	}

	cmd := (&Config{DiffUnified: 3}).New()
	if _, err := cmd.Add("foo.txt"); err != nil {
		t.Fatalf("cmd.Add: %v", err)
	}

	output, err := cmd.Commit("feat: add foo")
	if err != nil {
		t.Fatalf("Commit: %v", err)
	}
	if output == "" {
		t.Fatalf("expected git commit output, got empty string")
	}

	status := gitRun(t, "status", "--short")
	if strings.TrimSpace(status) != "" {
		t.Fatalf("working tree should be clean after commit, status: %q", status)
	}
}

// TestCommandDiffFilesAmend verifies amend mode diffs what "git commit
// --amend" would commit: the last commit plus staged changes, against the
// parent (or the empty tree for a root commit), leaving out unstaged changes.
func TestCommandDiffFilesAmend(t *testing.T) {
	tests := []struct {
		name      string
		commits   []string // one file per commit, named after the entry
		staged    []string // written with "content of <file>" and staged after the commits
		unstaged  []string // written with "unstaged change to <file>" but not staged
		wantIn    []string
		wantNotIn []string
	}{
		{
			name:    "root commit",
			commits: []string{"first.txt"},
			wantIn:  []string{"first.txt"},
		},
		{
			name:      "later commit",
			commits:   []string{"first.txt", "second.txt"},
			wantIn:    []string{"second.txt"},
			wantNotIn: []string{"first.txt"},
		},
		{
			name:      "later commit with staged file",
			commits:   []string{"first.txt", "second.txt"},
			staged:    []string{"third.txt"},
			wantIn:    []string{"second.txt", "third.txt"},
			wantNotIn: []string{"first.txt"},
		},
		{
			name:    "root commit with staged file",
			commits: []string{"first.txt"},
			staged:  []string{"second.txt"},
			wantIn:  []string{"first.txt", "second.txt"},
		},
		{
			name:      "unstaged changes left out",
			commits:   []string{"first.txt", "second.txt"},
			unstaged:  []string{"second.txt", "untracked.txt"},
			wantIn:    []string{"content of second.txt"},
			wantNotIn: []string{"unstaged change", "untracked.txt", "first.txt"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupRepo(t)
			for _, file := range tt.commits {
				writeFile(t, file, "content of "+file)
				gitRun(t, "add", file)
				gitRun(t, "commit", "--message=add "+file)
			}
			for _, file := range tt.staged {
				writeFile(t, file, "content of "+file)
				gitRun(t, "add", file)
			}
			for _, file := range tt.unstaged {
				writeFile(t, file, "unstaged change to "+file)
			}

			cmd := (&Config{DiffUnified: 3, IsAmend: true}).New()
			diff, err := cmd.DiffFiles()
			if err != nil {
				t.Fatalf("DiffFiles: %v", err)
			}
			for _, want := range tt.wantIn {
				if !strings.Contains(diff, want) {
					t.Errorf("diff should include %s, got: %q", want, diff)
				}
			}
			for _, unwanted := range tt.wantNotIn {
				if strings.Contains(diff, unwanted) {
					t.Errorf("diff should not include %s, got: %q", unwanted, diff)
				}
			}
		})
	}
}

// TestCommandDiffFilesAmendNoCommits expects an error when there is no
// commit to amend, even if changes are staged.
func TestCommandDiffFilesAmendNoCommits(t *testing.T) {
	setupRepo(t)
	writeFile(t, "foo.txt", "hello")
	gitRun(t, "add", "foo.txt")

	cmd := (&Config{DiffUnified: 3, IsAmend: true}).New()
	if _, err := cmd.DiffFiles(); err == nil {
		t.Fatalf("expected error when amending without commits")
	}
}

func TestConfigNewClonesDefaultExcludeList(t *testing.T) {
	first := (&Config{DiffUnified: 3, ExcludedList: []string{"custom-a"}}).New()
	second := (&Config{DiffUnified: 3, ExcludedList: []string{"custom-b"}}).New()

	if strings.Contains(strings.Join(first.excludedList, ","), "custom-b") {
		t.Fatalf("first command exclude list should not be affected by later configs: %v", first.excludedList)
	}
	if strings.Contains(strings.Join(second.excludedList, ","), "custom-a") {
		t.Fatalf("second command exclude list should not contain earlier config values: %v", second.excludedList)
	}
}

// TestDiffFilesExcludes checks which staged files reach the diff: built-in
// patterns apply at any depth, while user patterns keep plain pathspec
// semantics.
func TestDiffFilesExcludes(t *testing.T) {
	setupRepo(t)

	tests := []struct {
		path     string
		excluded bool
	}{
		{"main.go", false},
		{"binary.go", false},
		{"src/bin.go", false},
		{"robin/main.go", false},
		{"go.sum", true},
		{"services/api/go.sum", true},
		{"go.work.sum", true},
		{"services/go.work.sum", true},
		{"coverage.out", true},
		{"pkg/coverage.out", true},
		{"go.sum.bak", false},
		{"guide/go.summary.md", false},
		{"bin/app", true},
		{"cmd/tool/bin/app", true},
		{"node_modules/pkg/index.js", true},
		{"web/node_modules/pkg/index.js", true},
		{"x.pyc", true},
		{"a/b/x.pyc", true},
		{"pkg/__pycache__/m.cpython-312.pyc", true},
		{".DS_Store", true},
		{"a/.DS_Store", true},
		{"App.dSYM/Contents/Info.plist", true},
		{"build/out.txt", true},
		{"lib/build/out.txt", true},
		{"server.log", true},
		{"logs/today.log", true},
		// User patterns: a directory prefix and a wildcard that, without
		// glob magic, also matches across directories.
		{"docs/guide.txt", true},
		{"nested/docs/guide.txt", false},
		{"notes/a/b.secret", true},
	}

	paths := make([]string, len(tests))
	for i, tt := range tests {
		paths[i] = tt.path
		if err := os.MkdirAll(filepath.Dir(tt.path), 0o755); err != nil {
			t.Fatalf("mkdir for %s: %v", tt.path, err)
		}
		if err := os.WriteFile(tt.path, []byte("content of "+tt.path+"\n"), 0o644); err != nil {
			t.Fatalf("write %s: %v", tt.path, err)
		}
	}
	// --force: a global gitignore may cover some of these paths.
	gitRun(t, append([]string{"add", "--force", "--"}, paths...)...)

	cmd := (&Config{DiffUnified: 3, ExcludedList: []string{"docs", "*.secret"}}).New()
	diff, err := cmd.DiffFiles()
	if err != nil {
		t.Fatalf("DiffFiles: %v", err)
	}

	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			header := fmt.Sprintf("diff --git a/%s b/%s", tt.path, tt.path)
			if got := strings.Contains(diff, header); got == tt.excluded {
				t.Fatalf("%s: in diff = %v, want %v", tt.path, got, !tt.excluded)
			}
		})
	}
}

// setupRepo initializes a temporary git repository for testing.
func setupRepo(t *testing.T) {
	t.Helper()

	dir := t.TempDir()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatalf("chdir: %v", err)
	}

	t.Cleanup(func() {
		_ = os.Chdir(wd)
	})

	gitRun(t, "init")
	gitRun(t, "config", "user.name", "ReviewBot")
	gitRun(t, "config", "user.email", "bot@example.com")
	gitRun(t, "config", "commit.gpgsign", "false")
}

// writeFile writes content to path, failing the test on error.
func writeFile(t *testing.T, path, content string) {
	t.Helper()

	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write %s: %v", path, err)
	}
}

// gitRun wraps run to fail tests with context on errors.
func gitRun(t *testing.T, args ...string) string {
	t.Helper()

	out, err := run(args...)
	if err != nil {
		t.Fatalf("git %s: %v", strings.Join(args, " "), err)
	}
	return out
}
