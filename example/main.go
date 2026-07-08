// Command example demonstrates a full worktree-isolate lifecycle:
//
//  1. Set up a scratch git repo (stand-in for "your real repo").
//  2. Create an isolated worktree on a new branch.
//  3. Derive a collision-free ResourceProfile (port/DB name/temp dir) for that
//     branch, so N of these could run in parallel without stepping on each
//     other's runtime resources.
//  4. Make a change in the worktree and commit it (secrets excluded from the
//     commit automatically).
//  5. Squash-merge the change back into the base branch, with a pre-merge
//     approval hook standing in for a human-in-the-loop gate.
//  6. Remove the worktree.
//
// Run it with: go run ./example
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/hairglasses-studio/worktree-isolate"
	"github.com/hairglasses-studio/worktree-isolate/gitutil"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	ctx := context.Background()

	// 1. Scratch repo with one commit on its default branch.
	root, err := os.MkdirTemp("", "worktree-isolate-example-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(root)

	repo := filepath.Join(root, "repo")
	if err := initRepo(repo); err != nil {
		return fmt.Errorf("init repo: %w", err)
	}
	baseBranch, err := gitutil.RunGit(ctx, repo, "rev-parse", "--abbrev-ref", "HEAD")
	if err != nil {
		return err
	}
	fmt.Printf("base repo: %s (branch %q)\n", repo, baseBranch)

	// 2. Create an isolated worktree on a new feature branch.
	branch := "feature/hello"
	wt, err := worktree.CreateWorktree(ctx, repo, branch, worktree.WithBaseBranch(baseBranch))
	if err != nil {
		return fmt.Errorf("create worktree: %w", err)
	}
	// CreateWorktree does not assume any particular repo layout, so the
	// caller wires RepoPath (the main repo) onto the returned Worktree
	// before passing it to MergeBackFn.
	wt.RepoPath = repo
	fmt.Printf("worktree:  %s (branch %q, base %q)\n", wt.Path, wt.Branch, wt.BaseBranch)

	// 3. Deterministic, collision-free resources for this branch. Running
	// this same call from N parallel agents on N different branches yields
	// N non-overlapping ports/DB names/temp dirs with no coordinator.
	profile := worktree.WithResourceProfile(branch)
	fmt.Printf("resources: port=%d db=%s tmpdir=%s\n", profile.Port, profile.DBName, profile.TmpDir)
	fmt.Printf("env:       %v\n", profile.Env())

	// 4. Make a change and commit it (secrets like .env/*.pem are excluded
	// from the commit automatically by gitutil.CommitOnFeatBranch).
	if err := os.WriteFile(filepath.Join(wt.Path, "hello.txt"), []byte("hello from "+branch+"\n"), 0o644); err != nil {
		return err
	}
	committed, err := gitutil.CommitOnFeatBranch(ctx, wt.Path, branch, "add hello.txt")
	if err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	fmt.Printf("committed: %v\n", committed)

	// 5. Squash-merge back into the base branch, gated by an approval hook.
	result, err := worktree.MergeBackFn(ctx, wt, baseBranch,
		worktree.WithSquash(),
		worktree.WithMessage("merge "+branch),
		worktree.WithPreMergeApproval(func(_ context.Context, op string) error {
			fmt.Printf("approval requested: %s -> approved\n", op)
			return nil // return an error here to block the merge
		}),
	)
	if err != nil {
		return fmt.Errorf("merge back: %w", err)
	}
	fmt.Printf("merge:     success=%v merged=%v conflicts=%v\n", result.Success, result.MergedFiles, result.ConflictFiles)

	// 6. Clean up the worktree.
	if err := worktree.RemoveWorktree(ctx, repo, wt); err != nil {
		return fmt.Errorf("remove worktree: %w", err)
	}
	fmt.Println("worktree removed")

	return nil
}

// initRepo creates a minimal git repository with one commit so worktree
// operations have a starting point.
func initRepo(dir string) error {
	steps := [][]string{
		{"init", dir},
		{"-C", dir, "config", "user.email", "example@example.com"},
		{"-C", dir, "config", "user.name", "Example"},
	}
	for _, args := range steps {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("git %v: %w: %s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# example\n"), 0o644); err != nil {
		return err
	}
	if out, err := exec.Command("git", "-C", dir, "add", "-A").CombinedOutput(); err != nil {
		return fmt.Errorf("git add: %w: %s", err, out)
	}
	if out, err := exec.Command("git", "-C", dir, "commit", "-m", "initial commit").CombinedOutput(); err != nil {
		return fmt.Errorf("git commit: %w: %s", err, out)
	}
	return nil
}
