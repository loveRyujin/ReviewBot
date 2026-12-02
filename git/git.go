package git

import (
	"bytes"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strconv"
	"strings"
)

// excludeFromDiff lists built-in exclusions as glob pathspecs, relative to the
// repository root: "**/" matches any directory (including none) and a
// trailing "/**" matches everything inside a directory.
var excludeFromDiff = []string{
	// Go module checksums and coverage profiles, in any module of a monorepo
	"**/go.sum",
	"**/go.work.sum",
	"**/coverage.out",

	// Generic build outputs
	"**/bin/**",
	"**/build/**",
	"**/dist/**",
	"**/out/**",
	"**/release/**",
	"**/tmp/**",
	"**/coverage/**",

	// JavaScript / TypeScript
	"**/node_modules/**",
	"**/.next/**",
	"**/.nuxt/**",
	"**/.turbo/**",

	// Python
	"**/__pycache__/**",
	"**/*.pyc",
	"**/.pytest_cache/**",
	"**/.mypy_cache/**",
	"**/.ruff_cache/**",

	// Java / Kotlin / JVM
	"**/.gradle/**",
	"**/*.class",
	"**/target/**",

	// .NET
	"**/obj/**",

	// Apple / Xcode
	"**/DerivedData/**",
	"**/*.xcuserstate",

	// IDE / OS metadata
	"**/.DS_Store",
	"**/.idea/**",
	"**/.vscode/**",
	"**/*.iml",

	// Compiled binaries and archives
	"**/*.exe",

	// C, C++, Rust, Go
	"**/*.obj",
	"**/*.pdb",
	"**/*.lib",
	"**/*.gcda",
	"**/*.gcno",
	"**/*.gch",
	"**/*.pch",
	"**/*.rlib",
	"**/*.dSYM/**",
	"**/*.profraw",
	"**/*.profdata",
	"**/*.prof",
	"**/*.test",
	"**/*.dll",
	"**/*.so",
	"**/*.dylib",
	"**/*.a",
	"**/*.o",
	"**/*.jar",
	"**/*.war",
	"**/*.zip",
	"**/*.tar",
	"**/*.tgz",
	"**/*.gz",

	// Logs and editor backups
	"**/*.log",
	"**/*.tmp",
	"**/*.swp",
	"**/*.swo",
}

// Command wraps git operations used by ReviewBot.
// It encapsulates default diff settings, exclusion patterns, and amend mode.
type Command struct {
	diffUnified  int
	excludedList []string
	isAmend      bool
}

// run executes a git command and returns trimmed stdout or an error with stderr.
func run(args ...string) (string, error) {
	if len(args) == 0 {
		return "", errors.New("no git command provided")
	}

	cmd := exec.Command("git", args...)
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}

	return strings.TrimSpace(stdout.String()), nil
}

// excludedFiles returns the exclude pathspecs for the diff. Built-in patterns
// use glob magic so "**" works; user patterns keep plain pathspec semantics.
func (cmd *Command) excludedFiles() []string {
	excludedFiles := make([]string, 0, len(excludeFromDiff)+len(cmd.excludedList))
	for _, pattern := range excludeFromDiff {
		excludedFiles = append(excludedFiles, ":(exclude,top,glob)"+pattern)
	}
	for _, pattern := range cmd.excludedList {
		excludedFiles = append(excludedFiles, ":(exclude,top)"+pattern)
	}
	return excludedFiles
}

// diffRevisions returns what to diff: the index against HEAD or, when
// amending, the index against HEAD's parent, which is what "git commit
// --amend" commits: the last commit plus any staged changes. A root commit
// has no parent, so the index is diffed against the empty tree.
func (cmd *Command) diffRevisions() ([]string, error) {
	if !cmd.isAmend {
		return []string{"--cached"}, nil
	}
	if _, err := run("rev-parse", "--verify", "--quiet", "HEAD^"); err == nil {
		return []string{"--cached", "HEAD^"}, nil
	}
	if _, err := run("rev-parse", "--verify", "--quiet", "HEAD"); err != nil {
		return nil, errors.New("nothing to amend: the repository has no commits yet")
	}
	// Hashing an empty tree yields the empty tree's ID in the repository's
	// object format (SHA-1 or SHA-256); run gives git an empty stdin.
	emptyTree, err := run("hash-object", "-t", "tree", "--stdin")
	if err != nil {
		return nil, err
	}
	return []string{"--cached", emptyTree}, nil
}

// diffNameArgs builds the git diff command (name-only) with exclusions applied.
func (cmd *Command) diffNameArgs(revisions []string) []string {
	args := []string{
		"diff",
		"--name-only",
	}
	args = append(args, revisions...)

	excludedFiles := cmd.excludedFiles()
	args = append(args, excludedFiles...)

	return args
}

// diffFilesArgs builds git diff arguments with ReviewBot defaults.
func (cmd *Command) diffFilesArgs(revisions []string) []string {
	args := []string{
		"diff",
		"--ignore-all-space",
		"--diff-algorithm=minimal",
		"--unified=" + strconv.Itoa(cmd.diffUnified),
	}
	args = append(args, revisions...)

	excludedFiles := cmd.excludedFiles()
	args = append(args, excludedFiles...)

	return args
}

// commitArgs builds git commit arguments (always signoff, optional amend).
func (cmd *Command) commitArgs(msg string) []string {
	args := []string{
		"commit",
		"--signoff",
		fmt.Sprintf("--message=%s", msg),
	}

	if cmd.isAmend {
		args = append(args, "--amend")
	}

	return args
}

// Commit runs git commit and returns stdout. It errors if nothing is staged.
func (cmd *Command) Commit(msg string) (string, error) {
	output, err := run(cmd.commitArgs(msg)...)
	if err != nil {
		return "", err
	}
	if output == "" {
		return "", errors.New("please add your staged changes using git add <files...>")
	}

	return output, nil
}

// DiffFiles returns the staged diff or, when amending, the diff of the last
// commit combined with any staged changes. Unstaged changes are never included.
func (cmd *Command) DiffFiles() (string, error) {
	revisions, err := cmd.diffRevisions()
	if err != nil {
		return "", err
	}
	names, err := run(cmd.diffNameArgs(revisions)...)
	if err != nil {
		return "", err
	}
	if names == "" {
		return "", errors.New("please add your staged changes using git add <files...>")
	}

	return run(cmd.diffFilesArgs(revisions)...)
}

// Add stages the provided paths using git add. Paths must be non-empty.
func (cmd *Command) Add(paths ...string) (string, error) {
	if len(paths) == 0 {
		return "", errors.New("no paths provided to git add")
	}

	args := append([]string{"add"}, paths...)
	return run(args...)
}

type Config struct {
	DiffUnified  int
	ExcludedList []string
	IsAmend      bool
}

// New creates a new Command instance with the provided options.
// It applies the given options to configure the Command and returns it.
func (cfg *Config) New() *Command {
	command := &Command{
		diffUnified:  cfg.DiffUnified,
		excludedList: slices.Clone(cfg.ExcludedList),
		isAmend:      cfg.IsAmend,
	}

	return command
}
