package gitutil

import (
	"context"
	"fmt"
)

// secretCommitExcludes are pathspecs that CommitOnFeatBranch never stages, so a
// stray credential in an agent's worktree is never committed.
var secretCommitExcludes = []string{
	".env", ".env.*", "*.pem", "*.key", "*.p12",
	"credentials.json", "credentials.yaml", "credentials.yml",
	"credentials.toml", "credentials.xml",
	"*-secret.json", "*-secret.yaml", "*-secret.yml", "*.secret",
}

// CommitOnFeatBranch stages all changes in dir (excluding secret artifacts) and
// commits them with message on the worktree's CURRENT branch. It does NOT
// merge into any target branch — it leaves the commit on the feature branch
// for the caller (or MergeBack/MergeBackFn) to merge later.
// Returns committed=false (nil error) when there is nothing to commit, so a
// no-op agent run is not an error.
func CommitOnFeatBranch(ctx context.Context, dir, branch, message string) (committed bool, err error) {
	if dir == "" {
		return false, fmt.Errorf("gitutil: CommitOnFeatBranch requires a worktree dir")
	}
	addArgs := []string{"add", "-A", "--"}
	for _, excl := range secretCommitExcludes {
		addArgs = append(addArgs, ":(exclude)"+excl)
	}
	if _, err := RunGit(ctx, dir, addArgs...); err != nil {
		return false, fmt.Errorf("gitutil: stage in %s: %w", dir, err)
	}
	// `git diff --cached --quiet` exits 0 when nothing is staged, 1 when there
	// are staged changes. A nil error therefore means "nothing to commit".
	if _, err := RunGit(ctx, dir, "diff", "--cached", "--quiet"); err == nil {
		return false, nil
	}
	if _, err := RunGit(ctx, dir, "commit", "-m", message); err != nil {
		return false, fmt.Errorf("gitutil: commit on %q in %s: %w", branch, dir, err)
	}
	return true, nil
}
