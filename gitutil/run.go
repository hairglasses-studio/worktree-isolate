// Package gitutil provides thin, dependency-free helpers around the git CLI:
// running commands (RunGit), capturing diffs and diffstats, validating refs,
// tagging, worktree cleanup, and committing agent work onto feature branches.
package gitutil

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// RunGit runs a git command in dir with the given args and returns trimmed
// stdout. If the command exits non-zero, the error message includes both the
// exit status and any combined stderr+stdout output.
//
// This is the primary helper for callers that only need stdout and want
// failures surfaced as an error.
func RunGit(ctx context.Context, dir string, args ...string) (string, error) {
	stdout, _, err := runGitFull(ctx, dir, args...)
	return stdout, err
}

// RunGitSplit runs a git command in dir and returns stdout and stderr
// separately. The error (if non-nil) contains the exit error only; stderr is
// returned as a separate string so callers can inspect or log it independently.
func RunGitSplit(ctx context.Context, dir string, args ...string) (stdout, stderr string, err error) {
	return runGitFull(ctx, dir, args...)
}

// runGitFull is the shared implementation. It captures stdout and stderr
// separately but merges them into the error message on failure (combined-stderr
// semantics) so that error strings include useful diagnostic output.
func runGitFull(ctx context.Context, dir string, args ...string) (stdout, stderr string, err error) {
	// Prepend -C <dir> so callers don't have to set cmd.Dir themselves.
	fullArgs := make([]string, 0, len(args)+2)
	fullArgs = append(fullArgs, "-C", dir)
	fullArgs = append(fullArgs, args...)

	var stdoutBuf, stderrBuf bytes.Buffer
	cmd := exec.CommandContext(ctx, "git", fullArgs...)
	cmd.Stdout = &stdoutBuf
	cmd.Stderr = &stderrBuf

	runErr := cmd.Run()

	stdout = strings.TrimSpace(stdoutBuf.String())
	stderr = strings.TrimSpace(stderrBuf.String())

	if runErr != nil {
		// Combine stderr (and stdout if non-empty) into the error so callers
		// get a useful diagnostic without needing to inspect a separate value.
		combined := stderr
		if stdout != "" && stderr != "" {
			combined = stdout + "\n" + stderr
		} else if stdout != "" {
			combined = stdout
		}
		if combined != "" {
			err = fmt.Errorf("%w: %s", runErr, combined)
		} else {
			err = runErr
		}
		return stdout, stderr, err
	}

	return stdout, stderr, nil
}
