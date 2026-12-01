# worktree-isolate

[![ci](https://github.com/hairglasses-studio/worktree-isolate/actions/workflows/ci.yml/badge.svg)](https://github.com/hairglasses-studio/worktree-isolate/actions/workflows/ci.yml) [![Go Reference](https://pkg.go.dev/badge/github.com/hairglasses-studio/worktree-isolate.svg)](https://pkg.go.dev/github.com/hairglasses-studio/worktree-isolate) [![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Git worktree lifecycle management for fleets of parallel agents — create,
list, and remove worktrees; merge changes back with conflict reporting and an
approval gate; and derive **collision-free ports, database names, and temp
directories per branch** so N agents running concurrently never fight over the
same runtime resources.

```go
import "github.com/hairglasses-studio/worktree-isolate"
```

## Why

Running many autonomous agents (or CI jobs, or test shards) against the same
repository in parallel hits two recurring problems:

1. **Git-level**: each agent needs its own checkout, but full clones are slow
   and worktrees share one object database — so cleanup, merge-back, and
   branch-divergence checks need to be done carefully to avoid corrupting the
   shared repo.
2. **Runtime-level**: even with separate checkouts, agents still collide on
   ports, database names, and temp paths if those are hardcoded or randomly
   assigned — random assignment risks collisions, and a central coordinator is
   another moving part to keep alive.

`worktree-isolate` solves both with a small, dependency-free API: worktree
CRUD backed by the `git` CLI, and a deterministic FNV-hash of the branch name
that maps to a unique port/DB-name/temp-dir tuple — no coordinator required,
and the same branch always gets the same resources (useful for resuming a
crashed run).

## Features

- **Worktree lifecycle** — `CreateWorktree`, `ListWorktrees`, `RemoveWorktree`,
  `Checkout`, `Status`, plus lower-level `Create`/`CreateFromRef`/`List`/`Remove`/`Prune`
  functions for callers that want direct control.
- **Resource isolation** (`resource_profile.go`) — `WithResourceProfile(branch)`
  deterministically derives a port (from a configurable window), a DB name, and
  a temp directory from the branch name via FNV-1a hashing. `ResourceProfileWithProbe`
  walks forward past already-taken ports. `CreateShallowClone` is the escape
  hatch past the safe shared-worktree count: a real clone with its own object
  database (no shared-lock contention), with `rerere` enabled so repeated
  conflict resolutions replay automatically.
- **Mergeback with conflict reporting** (`mergeback.go`) — `MergeBackFn` merges
  (optionally squashed) a worktree's branch into a target branch, aborting
  cleanly and returning the list of conflicting files instead of leaving the
  repo in a half-merged state. `WithPreMergeApproval` lets a caller inject a
  human-in-the-loop (or any policy) gate that runs immediately before the
  irreversible merge step, with the repo left untouched on refusal.
- **Branch-divergence preflight** (`preflight.go`) — `PrecheckParallelBranchDivergence`
  checks a branch against its target/upstream before a wave of parallel work
  starts, so agents don't fan out onto branches that are already behind or
  mid-rebase. The git command surface is injectable via `BranchDivergenceRunner`
  for testing or for wrapping your own git client.
- **`gitutil` subpackage** — the shared low-level git helpers used above,
  usable standalone: `RunGit`/`RunGitSplit` (git CLI wrapper with combined
  error output), `ValidateRef` (rejects flag-injection and malformed refs),
  `DiffBetween`/`ParseDiffStat` (structured diffstat parsing), `CreateTag`,
  `CommitOnFeatBranch` (stages and commits while excluding common secret
  file patterns like `.env`/`*.pem`), and `CleanupStaleWorktrees` (removes
  worktree directories older than a threshold, skipping locked or dirty ones).
- **Listing cache** (`list_cache.go`) — a small generic TTL cache
  (`ListCache[T]`) for expensive listing calls (`git worktree list --porcelain`
  gets slow with hundreds of worktrees and is often called every loop
  iteration across many agents).

## Install

```sh
go get github.com/hairglasses-studio/worktree-isolate
```

Requires Go 1.26+ and a `git` binary on `$PATH`.

## Quick start

See [`example/main.go`](example/main.go) for a complete, runnable walkthrough
(`go run ./example`): create a worktree, derive its resource profile, make and
commit a change, squash-merge it back through an approval gate, and clean up.

```go
ctx := context.Background()

wt, err := worktree.CreateWorktree(ctx, repoPath, "feature/x",
	worktree.WithBaseBranch("main"))
// CreateWorktree doesn't assume a fixed repo layout, so set RepoPath
// explicitly before using MergeBackFn:
wt.RepoPath = repoPath

profile := worktree.WithResourceProfile(wt.Branch)
cmd.Env = append(os.Environ(), profile.Env()...) // WTI_PORT, WTI_DB, WTI_TMPDIR

// ... do work in wt.Path, then commit it ...
committed, err := gitutil.CommitOnFeatBranch(ctx, wt.Path, wt.Branch, "message")

result, err := worktree.MergeBackFn(ctx, wt, "main",
	worktree.WithSquash(),
	worktree.WithPreMergeApproval(func(ctx context.Context, op string) error {
		return approveOrBlock(op) // your HITL/policy gate
	}),
)
if !result.Success {
	// result.ConflictFiles lists what needs manual resolution
}

err = worktree.RemoveWorktree(ctx, repoPath, wt)
```

## Scaling past shared worktrees

Worktrees share the main repository's `.git` object database, which means a
lock on it is contended as the number of concurrent worktrees grows. Past a
handful of simultaneous agents, switch to `CreateShallowClone`, which gives
each agent a real clone with its own object store (no shared-lock contention)
at the cost of disk space and a slightly slower checkout.

## Testing

```sh
go build ./...
go vet ./...
go test -race ./...
```

Tests shell out to a real `git` binary and create real repositories under
`t.TempDir()`; no network access or external services are required.

## Status

No tagged releases yet. The API may change before v1.0.

## Related

Part of a set of small Go packages for running fleets of coding agents:

- [mcp-gateway](https://github.com/hairglasses-studio/mcp-gateway): JSON-RPC reverse proxy for MCP servers
- [hook-runner](https://github.com/hairglasses-studio/hook-runner): governed hook execution for agent tool use
- [agent-patterns](https://github.com/hairglasses-studio/agent-patterns): multi-agent coordination primitives
- [durable-recovery](https://github.com/hairglasses-studio/durable-recovery): crash recovery and resume for agent sessions
- [leasequeue](https://github.com/hairglasses-studio/leasequeue): crash-safe work leases with fencing tokens
- [agentloop](https://github.com/hairglasses-studio/agentloop): guarded control loop with budget enforcement
- [agent-consensus](https://github.com/hairglasses-studio/agent-consensus): quorum before an agent acts
- [provider-quota](https://github.com/hairglasses-studio/provider-quota): LLM rate-limit headroom signal
- [provider-shim](https://github.com/hairglasses-studio/provider-shim): one interface over the Claude, Codex and Gemini CLIs
- [browserctl](https://github.com/hairglasses-studio/browserctl): Chrome DevTools Protocol reliability facade
- [syspressure](https://github.com/hairglasses-studio/syspressure): system pressure classifier

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md). Report security issues as described in [SECURITY.md](SECURITY.md).

## License

MIT — see [LICENSE](LICENSE).
