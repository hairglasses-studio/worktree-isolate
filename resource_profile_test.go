package worktree

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWithResourceProfile_Deterministic(t *testing.T) {
	t.Parallel()
	a := WithResourceProfile("feat/merge-queue")
	b := WithResourceProfile("feat/merge-queue")
	if a != b {
		t.Fatalf("same branch must yield identical profile: %+v vs %+v", a, b)
	}
	if a.Port < resourcePortBase || a.Port >= resourcePortBase+resourcePortSpan {
		t.Fatalf("port %d out of window [%d,%d)", a.Port, resourcePortBase, resourcePortBase+resourcePortSpan)
	}
	if !strings.HasPrefix(a.DBName, "wti_") {
		t.Fatalf("db name %q should be prefixed", a.DBName)
	}
	if !strings.Contains(a.TmpDir, "wti-wt-") {
		t.Fatalf("tmpdir %q should be namespaced", a.TmpDir)
	}
}

func TestWithResourceProfile_DistinctBranchesDiffer(t *testing.T) {
	t.Parallel()
	a := WithResourceProfile("feat/a")
	b := WithResourceProfile("feat/b")
	// DB name and tmpdir must differ; ports usually differ but may collide.
	if a.DBName == b.DBName {
		t.Errorf("distinct branches should not share a DB name: %q", a.DBName)
	}
	if a.TmpDir == b.TmpDir {
		t.Errorf("distinct branches should not share a tmpdir: %q", a.TmpDir)
	}
}

func TestResourceProfile_Env(t *testing.T) {
	t.Parallel()
	p := WithResourceProfile("feat/x")
	env := p.Env()
	want := map[string]bool{"WTI_PORT=": false, "WTI_DB=": false, "WTI_TMPDIR=": false}
	for _, e := range env {
		for k := range want {
			if strings.HasPrefix(e, k) {
				want[k] = true
			}
		}
	}
	for k, ok := range want {
		if !ok {
			t.Errorf("env missing %q in %v", k, env)
		}
	}
}

func TestResourceProfileWithProbe_AvoidsTakenPort(t *testing.T) {
	t.Parallel()
	base := WithResourceProfile("feat/probe")
	// Mark the hashed port as taken; the probe must pick a different free port.
	taken := base.Port
	p := ResourceProfileWithProbe("feat/probe", func(port int) bool { return port != taken })
	if p.Port == taken {
		t.Fatalf("probe should have avoided the taken port %d", taken)
	}
	if p.Port < resourcePortBase || p.Port >= resourcePortBase+resourcePortSpan {
		t.Fatalf("probed port %d out of window", p.Port)
	}
}

func TestResourceProfileWithProbe_NilPredicateReturnsBase(t *testing.T) {
	t.Parallel()
	base := WithResourceProfile("feat/nilprobe")
	p := ResourceProfileWithProbe("feat/nilprobe", nil)
	if p != base {
		t.Fatalf("nil predicate must return the base profile, got %+v want %+v", p, base)
	}
}

func TestCreateShallowClone(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	repo := initTestRepo(t)
	dest := filepath.Join(t.TempDir(), "clone")

	// initTestRepo's default branch name varies; resolve it.
	out, err := exec.Command("git", "-C", repo, "rev-parse", "--abbrev-ref", "HEAD").Output()
	if err != nil {
		t.Fatalf("resolve branch: %v", err)
	}
	branch := strings.TrimSpace(string(out))

	if err := CreateShallowClone(context.Background(), repo, dest, branch, 1); err != nil {
		t.Fatalf("CreateShallowClone: %v", err)
	}
	// The clone must have its OWN object database (a .git dir, not a gitfile).
	info, err := os.Stat(filepath.Join(dest, ".git"))
	if err != nil {
		t.Fatalf("clone .git missing: %v", err)
	}
	if !info.IsDir() {
		t.Fatal("shallow clone .git should be a directory (own object store), not a worktree gitfile")
	}
	// rerere should be enabled in the clone.
	rr, _ := exec.Command("git", "-C", dest, "config", "--get", "rerere.enabled").Output()
	if strings.TrimSpace(string(rr)) != "true" {
		t.Errorf("rerere.enabled = %q, want true", strings.TrimSpace(string(rr)))
	}
}
