package worktree

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

type fakeBranchDivergenceRunner struct {
	responses map[string]string
	errs      map[string]error
	calls     []string
}

func (f *fakeBranchDivergenceRunner) RunGit(_ context.Context, _ string, args ...string) (string, error) {
	key := strings.Join(args, "\x00")
	f.calls = append(f.calls, strings.Join(args, " "))
	if strings.HasPrefix(strings.Join(args, " "), "rev-parse --git-path ") {
		return ".git/" + args[len(args)-1], nil
	}
	if err := f.errs[key]; err != nil {
		return "", err
	}
	out, ok := f.responses[key]
	if !ok {
		return "", fmt.Errorf("unexpected git command: %s", strings.Join(args, " "))
	}
	return out, nil
}

func newPreflightFake(aheadBehind string) *fakeBranchDivergenceRunner {
	return &fakeBranchDivergenceRunner{
		responses: map[string]string{
			"rev-parse\x00--is-inside-work-tree":                        "true\n",
			"remote":                                                    "origin\n",
			"fetch\x00origin\x00--prune":                                "",
			"rev-parse\x00--abbrev-ref\x00HEAD":                         "main\n",
			"rev-parse\x00--verify\x00--quiet\x00refs/heads/main":       "abc123\n",
			"rev-parse\x00--verify\x00--quiet\x00origin/main":           "def456\n",
			"status\x00--porcelain=v1":                                  "",
			"rev-list\x00--left-right\x00--count\x00main...origin/main": aheadBehind,
		},
		errs: map[string]error{},
	}
}

func TestPrecheckParallelBranchDivergenceBlocksBehindWhenRequested(t *testing.T) {
	fake := newPreflightFake("0\t2\n")

	got, err := PrecheckParallelBranchDivergenceWithRunner(t.Context(), fake, "/repo", ParallelBranchDivergenceOptions{
		TargetBranch:  "main",
		WorkItemCount: 2,
		Fetch:         true,
		BlockBehind:   true,
	})
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if !got.Blocked {
		t.Fatalf("blocked = false, want true: %#v", got)
	}
	if !strings.Contains(got.Reason, "behind origin/main by 2") {
		t.Fatalf("reason = %q, want behind detail", got.Reason)
	}
	if !got.Fetched {
		t.Fatal("Fetched = false, want true")
	}
}

func TestPrecheckParallelBranchDivergenceBlocksDivergedBranch(t *testing.T) {
	fake := newPreflightFake("2 1\n")

	got, err := PrecheckParallelBranchDivergenceWithRunner(t.Context(), fake, "/repo", ParallelBranchDivergenceOptions{
		TargetBranch:  "main",
		WorkItemCount: 1,
	})
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if !got.Blocked {
		t.Fatalf("blocked = false, want true: %#v", got)
	}
	if !strings.Contains(got.Reason, "diverged from origin/main") {
		t.Fatalf("reason = %q, want divergence detail", got.Reason)
	}
}

func TestPrecheckParallelBranchDivergenceAllowsAheadOnly(t *testing.T) {
	fake := newPreflightFake("3 0\n")

	got, err := PrecheckParallelBranchDivergenceWithRunner(t.Context(), fake, "/repo", ParallelBranchDivergenceOptions{
		TargetBranch:  "main",
		WorkItemCount: 2,
		Fetch:         true,
		BlockBehind:   true,
	})
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if got.Blocked {
		t.Fatalf("blocked = true, want false: %s", got.Reason)
	}
	if got.AheadBy != 3 || got.BehindBy != 0 {
		t.Fatalf("ahead/behind = %d/%d, want 3/0", got.AheadBy, got.BehindBy)
	}
}

func TestPrecheckParallelBranchDivergenceAllowsNoRemote(t *testing.T) {
	fake := &fakeBranchDivergenceRunner{
		responses: map[string]string{
			"rev-parse\x00--is-inside-work-tree": "true\n",
			"remote":                             "\n",
		},
		errs: map[string]error{},
	}

	got, err := PrecheckParallelBranchDivergenceWithRunner(t.Context(), fake, "/repo", ParallelBranchDivergenceOptions{
		WorkItemCount: 2,
		Fetch:         true,
		BlockBehind:   true,
	})
	if err != nil {
		t.Fatalf("preflight: %v", err)
	}
	if got.Blocked {
		t.Fatalf("blocked = true, want false: %s", got.Reason)
	}
	if got.HasRemote {
		t.Fatal("HasRemote = true, want false")
	}
	if len(got.Warnings) == 0 {
		t.Fatal("expected no-remote warning")
	}
}
