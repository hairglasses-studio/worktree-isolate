package worktree

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// BranchDivergenceRunner is the git command surface used by
// PrecheckParallelBranchDivergence. Tests and callers with existing git
// wrappers can inject their own runner.
type BranchDivergenceRunner interface {
	RunGit(ctx context.Context, dir string, args ...string) (string, error)
}

// ExecBranchDivergenceRunner runs git through os/exec.
type ExecBranchDivergenceRunner struct{}

func (ExecBranchDivergenceRunner) RunGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return string(out), nil
}

// ParallelBranchDivergenceOptions configures a launch-time branch divergence
// preflight before parallel worktree fan-out.
type ParallelBranchDivergenceOptions struct {
	// TargetBranch is the integration branch to compare against origin. When
	// empty, the current branch and its upstream are used.
	TargetBranch string

	// WorkItemCount is the number of parallel work items about to launch.
	WorkItemCount int

	// Remote defaults to origin.
	Remote string

	// Fetch updates remote-tracking refs before computing divergence.
	Fetch bool

	// BlockBehind blocks behind-only checkouts when WorkItemCount > 1.
	BlockBehind bool

	// Timeout applies per git command. Zero uses a small default.
	Timeout time.Duration
}

// ParallelBranchDivergenceResult captures the preflight verdict.
type ParallelBranchDivergenceResult struct {
	RepoPath      string   `json:"repo_path"`
	TargetBranch  string   `json:"target_branch,omitempty"`
	LocalRef      string   `json:"local_ref,omitempty"`
	RemoteRef     string   `json:"remote_ref,omitempty"`
	Remote        string   `json:"remote,omitempty"`
	WorkItemCount int      `json:"work_item_count"`
	HasRemote     bool     `json:"has_remote"`
	Fetched       bool     `json:"fetched"`
	AheadBy       int      `json:"ahead_by"`
	BehindBy      int      `json:"behind_by"`
	DirtyFiles    int      `json:"dirty_files"`
	InProgress    bool     `json:"in_progress"`
	Blocked       bool     `json:"blocked"`
	Reason        string   `json:"reason,omitempty"`
	Warnings      []string `json:"warnings,omitempty"`
}

// PrecheckParallelBranchDivergence checks whether a repo is safe to use as the
// base for parallel work. It blocks true local/remote divergence, and can block
// stale behind-only checkouts for multi-worker fan-out.
func PrecheckParallelBranchDivergence(ctx context.Context, repoPath string, opts ParallelBranchDivergenceOptions) (ParallelBranchDivergenceResult, error) {
	return PrecheckParallelBranchDivergenceWithRunner(ctx, ExecBranchDivergenceRunner{}, repoPath, opts)
}

// PrecheckParallelBranchDivergenceWithRunner is the injectable implementation
// behind PrecheckParallelBranchDivergence.
func PrecheckParallelBranchDivergenceWithRunner(ctx context.Context, runner BranchDivergenceRunner, repoPath string, opts ParallelBranchDivergenceOptions) (ParallelBranchDivergenceResult, error) {
	if runner == nil {
		runner = ExecBranchDivergenceRunner{}
	}
	repoPath = strings.TrimSpace(repoPath)
	if repoPath == "" {
		return ParallelBranchDivergenceResult{}, fmt.Errorf("repo path is required")
	}
	if opts.WorkItemCount <= 0 {
		opts.WorkItemCount = 1
	}
	if opts.Remote == "" {
		opts.Remote = "origin"
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Second
	}

	result := ParallelBranchDivergenceResult{
		RepoPath:      repoPath,
		TargetBranch:  strings.TrimSpace(opts.TargetBranch),
		Remote:        opts.Remote,
		WorkItemCount: opts.WorkItemCount,
	}

	if out, err := runBranchGit(ctx, runner, repoPath, opts.Timeout, "rev-parse", "--is-inside-work-tree"); err != nil {
		return result, fmt.Errorf("validate git worktree: %w", err)
	} else if strings.TrimSpace(out) != "true" {
		return result, fmt.Errorf("validate git worktree: git returned %q", strings.TrimSpace(out))
	}

	remotesOut, err := runBranchGit(ctx, runner, repoPath, opts.Timeout, "remote")
	if err != nil {
		return result, fmt.Errorf("list git remotes: %w", err)
	}
	if !hasLine(remotesOut, opts.Remote) {
		result.Warnings = append(result.Warnings, fmt.Sprintf("remote %q is not configured; divergence preflight skipped", opts.Remote))
		return result, nil
	}
	result.HasRemote = true

	if opts.Fetch {
		if _, err := runBranchGit(ctx, runner, repoPath, opts.Timeout, "fetch", opts.Remote, "--prune"); err != nil {
			return result, fmt.Errorf("fetch %s: %w", opts.Remote, err)
		}
		result.Fetched = true
	}

	currentBranch := strings.TrimSpace(mustRunBranchGit(ctx, runner, repoPath, opts.Timeout, "rev-parse", "--abbrev-ref", "HEAD"))
	localRef, remoteRef, targetBranch, ok := resolvePreflightRefs(ctx, runner, repoPath, opts, currentBranch, &result)
	result.LocalRef = localRef
	result.RemoteRef = remoteRef
	result.TargetBranch = targetBranch
	if !ok {
		return result, nil
	}

	statusOut, statusErr := runBranchGit(ctx, runner, repoPath, opts.Timeout, "status", "--porcelain=v1")
	if statusErr != nil {
		return result, fmt.Errorf("git status: %w", statusErr)
	}
	result.DirtyFiles = countPorcelainLines(statusOut)
	result.InProgress = repoHasInProgressGitOp(ctx, runner, repoPath, opts.Timeout)
	if result.InProgress {
		result.Blocked = true
		result.Reason = "repo has an in-progress merge/rebase/cherry-pick; resolve before parallel work"
		return result, nil
	}

	out, err := runBranchGit(ctx, runner, repoPath, opts.Timeout, "rev-list", "--left-right", "--count", fmt.Sprintf("%s...%s", localRef, remoteRef))
	if err != nil {
		return result, fmt.Errorf("compute branch divergence %s...%s: %w", localRef, remoteRef, err)
	}
	ahead, behind, err := parseAheadBehind(out)
	if err != nil {
		return result, err
	}
	result.AheadBy = ahead
	result.BehindBy = behind

	switch {
	case ahead > 0 && behind > 0:
		result.Blocked = true
		result.Reason = fmt.Sprintf("%s diverged from %s (ahead %d, behind %d); rebase or merge before parallel work", localRef, remoteRef, ahead, behind)
	case opts.BlockBehind && opts.WorkItemCount > 1 && behind > 0:
		result.Blocked = true
		result.Reason = fmt.Sprintf("%s is behind %s by %d commit(s); update before parallel work", localRef, remoteRef, behind)
	}
	return result, nil
}

func resolvePreflightRefs(ctx context.Context, runner BranchDivergenceRunner, repoPath string, opts ParallelBranchDivergenceOptions, currentBranch string, result *ParallelBranchDivergenceResult) (localRef, remoteRef, targetBranch string, ok bool) {
	targetBranch = strings.TrimSpace(opts.TargetBranch)
	if targetBranch == "" {
		if upstream, err := runBranchGit(ctx, runner, repoPath, opts.Timeout, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}"); err == nil {
			remoteRef = strings.TrimSpace(upstream)
			targetBranch = branchNameFromRemoteRef(opts.Remote, remoteRef)
		} else if currentBranch != "" && currentBranch != "HEAD" {
			targetBranch = currentBranch
			remoteRef = opts.Remote + "/" + targetBranch
		}
		localRef = "HEAD"
	} else {
		remoteRef, targetBranch = remoteRefForTarget(opts.Remote, targetBranch)
		localRef = targetBranch
		if _, err := runBranchGit(ctx, runner, repoPath, opts.Timeout, "rev-parse", "--verify", "--quiet", "refs/heads/"+targetBranch); err != nil {
			result.Warnings = append(result.Warnings, fmt.Sprintf("local branch %q is not available; divergence preflight skipped", targetBranch))
			return "", remoteRef, targetBranch, false
		}
	}

	if remoteRef == "" {
		result.Warnings = append(result.Warnings, "no upstream branch found; divergence preflight skipped")
		return localRef, remoteRef, targetBranch, false
	}
	if _, err := runBranchGit(ctx, runner, repoPath, opts.Timeout, "rev-parse", "--verify", "--quiet", remoteRef); err != nil {
		result.Warnings = append(result.Warnings, fmt.Sprintf("remote tracking branch %q is not available; divergence preflight skipped", remoteRef))
		return localRef, remoteRef, targetBranch, false
	}
	return localRef, remoteRef, targetBranch, true
}

func runBranchGit(ctx context.Context, runner BranchDivergenceRunner, dir string, timeout time.Duration, args ...string) (string, error) {
	if timeout <= 0 {
		return runner.RunGit(ctx, dir, args...)
	}
	cmdCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	out, err := runner.RunGit(cmdCtx, dir, args...)
	if cmdCtx.Err() != nil {
		return out, cmdCtx.Err()
	}
	return out, err
}

func mustRunBranchGit(ctx context.Context, runner BranchDivergenceRunner, dir string, timeout time.Duration, args ...string) string {
	out, _ := runBranchGit(ctx, runner, dir, timeout, args...)
	return out
}

func hasLine(out, want string) bool {
	want = strings.TrimSpace(want)
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) == want {
			return true
		}
	}
	return false
}

func remoteRefForTarget(remote, target string) (remoteRef, branch string) {
	target = strings.TrimSpace(target)
	switch {
	case strings.HasPrefix(target, "refs/remotes/"):
		branch = branchNameFromRemoteRef(remote, target)
		return target, branch
	case strings.HasPrefix(target, remote+"/"):
		branch = strings.TrimPrefix(target, remote+"/")
		return target, branch
	case strings.HasPrefix(target, "refs/heads/"):
		branch = strings.TrimPrefix(target, "refs/heads/")
		return remote + "/" + branch, branch
	default:
		return remote + "/" + target, target
	}
}

func branchNameFromRemoteRef(remote, ref string) string {
	ref = strings.TrimSpace(ref)
	ref = strings.TrimPrefix(ref, "refs/remotes/")
	ref = strings.TrimPrefix(ref, remote+"/")
	return ref
}

func countPorcelainLines(out string) int {
	count := 0
	for _, line := range strings.Split(out, "\n") {
		if strings.TrimSpace(line) != "" {
			count++
		}
	}
	return count
}

func parseAheadBehind(out string) (ahead, behind int, err error) {
	parts := strings.Fields(strings.TrimSpace(out))
	if len(parts) != 2 {
		return 0, 0, fmt.Errorf("unexpected rev-list output: %q", strings.TrimSpace(out))
	}
	ahead, err = strconv.Atoi(parts[0])
	if err != nil {
		return 0, 0, fmt.Errorf("parse ahead count %q: %w", parts[0], err)
	}
	behind, err = strconv.Atoi(parts[1])
	if err != nil {
		return 0, 0, fmt.Errorf("parse behind count %q: %w", parts[1], err)
	}
	return ahead, behind, nil
}

func repoHasInProgressGitOp(ctx context.Context, runner BranchDivergenceRunner, repoPath string, timeout time.Duration) bool {
	for _, marker := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply"} {
		out, err := runBranchGit(ctx, runner, repoPath, timeout, "rev-parse", "--git-path", marker)
		if err != nil {
			continue
		}
		path := strings.TrimSpace(out)
		if path == "" {
			continue
		}
		if !filepath.IsAbs(path) {
			path = filepath.Join(repoPath, path)
		}
		if _, statErr := os.Stat(path); statErr == nil {
			return true
		}
	}
	return false
}
