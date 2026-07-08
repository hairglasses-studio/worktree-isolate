package gitutil

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func initRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	ctx := context.Background()
	for _, args := range [][]string{
		{"init", "-q", "-b", "feat/x"},
		{"config", "user.email", "t@t"},
		{"config", "user.name", "t"},
	} {
		if _, err := RunGit(ctx, dir, args...); err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
	}
	return dir
}

func TestCommitOnFeatBranch_CommitsAndExcludesSecrets(t *testing.T) {
	dir := initRepo(t)
	ctx := context.Background()
	if err := os.WriteFile(filepath.Join(dir, "code.go"), []byte("package x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte("SECRET=1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	committed, err := CommitOnFeatBranch(ctx, dir, "feat/x", "wave w1: add code")
	if err != nil {
		t.Fatalf("CommitOnFeatBranch: %v", err)
	}
	if !committed {
		t.Fatal("expected committed=true")
	}
	// The commit is on feat/x and did NOT touch a target branch.
	branch, _ := RunGit(ctx, dir, "rev-parse", "--abbrev-ref", "HEAD")
	if got := trimEOL(branch); got != "feat/x" {
		t.Fatalf("HEAD on %q, want feat/x", got)
	}
	// .env must not be in the commit.
	files, _ := RunGit(ctx, dir, "show", "--name-only", "--pretty=format:", "HEAD")
	if containsLine(files, ".env") {
		t.Errorf(".env was committed: %s", files)
	}
	if !containsLine(files, "code.go") {
		t.Errorf("code.go missing from commit: %s", files)
	}
}

func TestCommitOnFeatBranch_NothingToCommit(t *testing.T) {
	dir := initRepo(t)
	committed, err := CommitOnFeatBranch(context.Background(), dir, "feat/x", "noop")
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if committed {
		t.Fatal("expected committed=false for empty worktree")
	}
}

func trimEOL(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == '\r') {
		s = s[:len(s)-1]
	}
	return s
}

func containsLine(haystack, line string) bool {
	for _, l := range ParseLines([]byte(haystack)) {
		if l == line {
			return true
		}
	}
	return false
}
