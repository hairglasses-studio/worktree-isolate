package worktree

// resource_profile.go — branch-hashed resource isolation for parallel agents.
// Many agents running concurrently collide on runtime ports, database
// names, and temp directories. ResourceProfile derives a deterministic,
// collision-resistant set of resources from the branch name so each agent's
// environment is isolated without any central coordinator. CreateShallowClone
// gives full .git-object-store isolation for waves larger than the safe
// shared-worktree count (worktrees share the main repo's object DB lock).

import (
	"context"
	"fmt"
	"hash/fnv"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	// resourcePortBase/resourcePortSpan define the per-branch port window
	// [Base, Base+Span). 2000 ports is ample headroom for a fleet of shared
	// worktrees; beyond that, switch to CreateShallowClone instead.
	resourcePortBase = 19000
	resourcePortSpan = 2000
)

// ResourceProfile is a deterministic, per-branch set of isolated runtime
// resources for an agent working in a worktree.
type ResourceProfile struct {
	Branch string // the source branch name
	Port   int    // WTI_PORT — runtime service port
	DBName string // WTI_DB — per-branch database/schema name
	TmpDir string // WTI_TMPDIR — per-branch temp directory
}

// branchHash returns a stable 32-bit FNV-1a hash of the branch name.
func branchHash(branch string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(branch))
	return h.Sum32()
}

// sanitizeForName reduces a branch name to a lowercase [a-z0-9_] token usable in
// database and directory names.
func sanitizeForName(branch string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(branch) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

// WithResourceProfile derives a ResourceProfile for the given branch. The same
// branch always yields the same profile (deterministic), and distinct branches
// are very unlikely to collide on port within the 2000-wide window.
func WithResourceProfile(branch string) ResourceProfile {
	h := branchHash(branch)
	token := sanitizeForName(branch)
	if token == "" {
		token = fmt.Sprintf("b%08x", h)
	}
	return ResourceProfile{
		Branch: branch,
		Port:   resourcePortBase + int(h%resourcePortSpan),
		DBName: fmt.Sprintf("wti_%s_%04x", token, h&0xffff),
		TmpDir: filepath.Join(os.TempDir(), fmt.Sprintf("wti-wt-%s-%08x", token, h)),
	}
}

// ResourceProfileWithProbe is WithResourceProfile but, for the rare case where
// the hashed port is already in use, walks forward (wrapping within the window)
// until isFree returns true. isFree is injected so callers can supply a real
// port probe and tests can supply a deterministic predicate. If no port in the
// window is free it returns the base profile unchanged.
func ResourceProfileWithProbe(branch string, isFree func(port int) bool) ResourceProfile {
	p := WithResourceProfile(branch)
	if isFree == nil || isFree(p.Port) {
		return p
	}
	start := p.Port
	for i := 1; i < resourcePortSpan; i++ {
		cand := resourcePortBase + ((start-resourcePortBase)+i)%resourcePortSpan
		if isFree(cand) {
			p.Port = cand
			return p
		}
	}
	return p
}

// Env renders the profile as KEY=VALUE strings suitable for appending to a
// subprocess environment (e.g. exec.Cmd.Env).
func (p ResourceProfile) Env() []string {
	return []string{
		"WTI_PORT=" + strconv.Itoa(p.Port),
		"WTI_DB=" + p.DBName,
		"WTI_TMPDIR=" + p.TmpDir,
	}
}

// CreateShallowClone creates a shallow clone (default depth 1) of repoPath at
// branch into dest. Unlike a worktree, a clone has its OWN .git object database,
// so it does not contend on the shared object-store lock — the isolation needed
// for waves larger than the safe shared-worktree count. rerere is enabled so
// repeated conflict resolutions replay automatically. branch must name a branch
// or tag that exists in repoPath.
func CreateShallowClone(ctx context.Context, repoPath, dest, branch string, depth int) error {
	if err := EnsureGit(); err != nil {
		return err
	}
	if depth <= 0 {
		depth = 1
	}
	args := []string{"clone", "--no-hardlinks", "--depth", strconv.Itoa(depth)}
	if strings.TrimSpace(branch) != "" {
		args = append(args, "--branch", branch)
	}
	args = append(args, "--", repoPath, dest)
	if out, err := exec.CommandContext(ctx, "git", args...).CombinedOutput(); err != nil {
		return fmt.Errorf("worktree: shallow clone of %q@%q: %w: %s", repoPath, branch, err, strings.TrimSpace(string(out)))
	}
	// Enable rerere so repeated conflict resolutions replay in the clone.
	_ = exec.CommandContext(ctx, "git", "-C", dest, "config", "rerere.enabled", "true").Run()
	return nil
}
