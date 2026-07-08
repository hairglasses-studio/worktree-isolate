package gitutil

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// initTempRepo creates a minimal git repo in a temp directory and returns the
// path. The repo has an initial commit so HEAD is valid.
func initTempRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()

	cmds := [][]string{
		{"git", "init", dir},
		{"git", "-C", dir, "config", "user.email", "test@example.com"},
		{"git", "-C", dir, "config", "user.name", "Test"},
		{"git", "-C", dir, "commit", "--allow-empty", "-m", "init"},
	}
	for _, c := range cmds {
		cmd := exec.Command(c[0], c[1:]...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("setup cmd %v: %v: %s", c, err, out)
		}
	}
	return dir
}

func TestRunGit_Success(t *testing.T) {
	dir := initTempRepo(t)

	out, err := RunGit(context.Background(), dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("RunGit rev-parse HEAD: %v", err)
	}
	if len(out) != 40 {
		t.Errorf("expected 40-char SHA, got %q (len=%d)", out, len(out))
	}
}

func TestRunGit_Trimming(t *testing.T) {
	dir := initTempRepo(t)

	// log --oneline --format should return a trimmed single line.
	out, err := RunGit(context.Background(), dir, "log", "--oneline", "-1")
	if err != nil {
		t.Fatalf("RunGit log: %v", err)
	}
	if strings.HasPrefix(out, " ") || strings.HasSuffix(out, "\n") || strings.HasSuffix(out, " ") {
		t.Errorf("output not trimmed: %q", out)
	}
}

func TestRunGit_ErrorContainsStderr(t *testing.T) {
	dir := initTempRepo(t)

	_, err := RunGit(context.Background(), dir, "checkout", "branch-does-not-exist-xyz")
	if err == nil {
		t.Fatal("expected error for bad branch checkout, got nil")
	}
	// git writes the diagnostic to stderr; verify it's surfaced in the error.
	if !strings.Contains(err.Error(), "branch-does-not-exist-xyz") {
		t.Errorf("error should mention the bad branch name; got: %v", err)
	}
}

func TestRunGit_InvalidDir(t *testing.T) {
	_, err := RunGit(context.Background(), "/nonexistent/dir/abc123", "status")
	if err == nil {
		t.Fatal("expected error for non-existent dir, got nil")
	}
}

func TestRunGit_ContextCancellation(t *testing.T) {
	dir := initTempRepo(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // cancel immediately

	_, err := RunGit(ctx, dir, "status")
	if err == nil {
		t.Fatal("expected error for cancelled context, got nil")
	}
}

func TestRunGitSplit_StdoutAndStderrSeparate(t *testing.T) {
	dir := initTempRepo(t)

	// A successful command should return stdout non-empty and empty stderr.
	stdout, stderr, err := RunGitSplit(context.Background(), dir, "rev-parse", "HEAD")
	if err != nil {
		t.Fatalf("RunGitSplit: %v", err)
	}
	if len(stdout) != 40 {
		t.Errorf("expected 40-char SHA in stdout, got %q", stdout)
	}
	if stderr != "" {
		t.Errorf("expected empty stderr on success, got %q", stderr)
	}
}

func TestRunGitSplit_ErrorReturnsStderr(t *testing.T) {
	dir := initTempRepo(t)

	_, stderr, err := RunGitSplit(context.Background(), dir, "checkout", "no-such-branch-xyz")
	if err == nil {
		t.Fatal("expected error")
	}
	// stderr should contain git's diagnostic even though RunGit would merge it.
	if stderr == "" {
		t.Error("expected non-empty stderr on failure")
	}
}

func TestRunGit_AddsFileAndStatus(t *testing.T) {
	dir := initTempRepo(t)

	// Create a file and check porcelain status.
	f := filepath.Join(dir, "hello.txt")
	if err := os.WriteFile(f, []byte("hello\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := RunGit(context.Background(), dir, "status", "--porcelain")
	if err != nil {
		t.Fatalf("RunGit status: %v", err)
	}
	if !strings.Contains(out, "hello.txt") {
		t.Errorf("expected hello.txt in status output, got: %q", out)
	}
}
