package gitutil

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// DefaultMaxAge is the default threshold for considering a worktree stale.
const DefaultMaxAge = 24 * time.Hour

// ScanPattern defines a scan location relative to repoPath and the glob
// pattern used to match candidate directories within it.
type ScanPattern struct {
	Subdir  string // e.g. "worktrees", relative to repoPath
	Pattern string // e.g. "agent-*"
}

// DefaultScanPatterns is the scan location used by CleanupStaleWorktrees when
// no patterns are supplied: repoPath/worktrees/*.
var DefaultScanPatterns = []ScanPattern{
	{Subdir: "worktrees", Pattern: "*"},
}

// CleanupStaleWorktrees removes worktree directories under repoPath that are
// older than maxAge. It scans the given patterns (subdir + glob, relative to
// repoPath); when no patterns are supplied it falls back to
// DefaultScanPatterns. Callers with their own directory conventions (e.g.
// ".myagent/worktrees/agent-*") should pass explicit ScanPattern values.
//
// A directory is skipped when:
//   - It contains a .lock file (currently in use).
//   - git status --porcelain reports uncommitted changes.
//
// Removal is attempted first via "git worktree remove --force"; if that fails
// we fall back to os.RemoveAll.
//
// Returns the count of removed directories. Errors during individual directory
// removal are silently skipped; only a scan-level error (e.g. repoPath does
// not exist) is returned.
func CleanupStaleWorktrees(repoPath string, maxAge time.Duration, patterns ...ScanPattern) (removed int, err error) {
	if len(patterns) == 0 {
		patterns = DefaultScanPatterns
	}
	cutoff := time.Now().Add(-maxAge)

	for _, wp := range patterns {
		scanDir := filepath.Join(repoPath, wp.Subdir)
		entries, readErr := os.ReadDir(scanDir)
		if readErr != nil {
			// Directory may not exist — that is fine, not an error.
			if os.IsNotExist(readErr) {
				continue
			}
			return removed, readErr
		}

		for _, entry := range entries {
			if !entry.IsDir() {
				continue
			}

			name := entry.Name()

			// Apply glob pattern filter.
			if matched, _ := filepath.Match(wp.Pattern, name); !matched {
				continue
			}

			dirPath := filepath.Join(scanDir, name)

			// Skip directories with a .lock file (in use).
			if _, lockErr := os.Stat(filepath.Join(dirPath, ".lock")); lockErr == nil {
				continue
			}

			// Skip directories younger than maxAge.
			info, infoErr := entry.Info()
			if infoErr != nil {
				continue
			}
			if info.ModTime().After(cutoff) {
				continue
			}

			// Skip directories with uncommitted changes.
			if hasUncommitted(dirPath) {
				continue
			}

			// Try git worktree remove first; fall back to os.RemoveAll.
			if !removeWorktree(repoPath, dirPath) {
				if rmErr := os.RemoveAll(dirPath); rmErr != nil {
					continue
				}
			}
			removed++
		}
	}

	return removed, nil
}

// hasUncommitted returns true if the directory appears to be a git worktree
// with uncommitted changes.
func hasUncommitted(dir string) bool {
	out, err := RunGit(context.Background(), dir, "status", "--porcelain")
	if err != nil {
		// If git fails (not a git dir, etc.), treat as no uncommitted changes
		// so we can still clean up the directory.
		return false
	}
	return strings.TrimSpace(out) != ""
}

// removeWorktree attempts "git worktree remove --force <dir>" from the parent
// repo. Returns true if successful.
func removeWorktree(repoPath, dir string) bool {
	_, err := RunGit(context.Background(), repoPath, "worktree", "remove", "--force", dir)
	return err == nil
}

// CleanupOrphanedBranches runs "git worktree prune" in the given repo to
// clean up stale worktree references from .git/worktrees. The returned count
// is informational only (git worktree prune does not report a count, so it
// is always 0).
func CleanupOrphanedBranches(repoPath string) (int, error) {
	if _, err := RunGit(context.Background(), repoPath, "worktree", "prune"); err != nil {
		return 0, err
	}
	return 0, nil
}
