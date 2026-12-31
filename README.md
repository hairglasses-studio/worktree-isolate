# worktree-isolate

> **Maintenance has ended.** The source and documentation remain available for existing Go imports and reference. No further releases or fixes are planned.

[![ci](https://github.com/hairglasses-studio/worktree-isolate/actions/workflows/ci.yml/badge.svg)](https://github.com/hairglasses-studio/worktree-isolate/actions/workflows/ci.yml) [![Go Reference](https://pkg.go.dev/badge/github.com/hairglasses-studio/worktree-isolate.svg)](https://pkg.go.dev/github.com/hairglasses-studio/worktree-isolate) [![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Git worktree lifecycle management for fleets of parallel agents — create,
list, and remove worktrees; merge changes back with conflict reporting and an
approval gate; and derive **deterministic ports, database names, and temp
directories per branch** so N agents running concurrently rarely fight over
the same runtime resources (ports are hashed into 2000 slots, so two branches
can collide; see Guarantees and non-goals).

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
that maps to a port/DB-name/temp-dir tuple (port from 2000 slots, so a clash
is possible) — no coordinator required,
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

## How it works

```mermaid
flowchart LR
    PF["PrecheckParallelBranchDivergence"] --> CW["CreateWorktree: git worktree add"]
    CW --> RP["WithResourceProfile: FNV-1a of branch gives port, db, tmpdir"]
    RP --> W["agent works in wt.Path"]
    W --> CM["gitutil.CommitOnFeatBranch"]
    CM --> AP{"WithPreMergeApproval"}
    AP -- "refused" --> STOP["error, repo untouched"]
    AP -- "ok" --> MB["MergeBackFn: checkout target, merge --no-commit"]
    MB -- "conflict" --> AB["merge --abort, ConflictFiles returned"]
    MB -- "clean" --> CO["commit"]
    CO --> RM["RemoveWorktree"]
```

Worktree CRUD (`worktree.go`) wraps `git worktree` through
`gitutil.RunGit`. The runtime resources come from one pure function,
`WithResourceProfile` (`resource_profile.go`): the 32-bit FNV-1a hash of the
branch name picks a port in `[19000, 21000)`, a database name
`wti_<branch>_<4 hex>` and a temp directory under `os.TempDir()`. The same
branch always maps to the same profile, with no coordinator and no shared
state. Because there are only 2000 ports, two branches can hash to the same
one; `ResourceProfileWithProbe` takes a caller-supplied `isFree` predicate
and walks forward to the next free port.

`MergeBackFn` (`mergeback.go`) runs in a fixed order. It reads the worktree
branch, returns early with only a conflict check if `WithDryRun` is set,
then calls the `WithPreMergeApproval` hook before any repository change, so a
refusal returns an error with the repository untouched. Next it checks out
the target branch in the main repository (`wt.RepoPath`) and runs
`git merge --no-commit --no-ff`, or `--squash` with `WithSquash`. If git
reports conflicts, it runs `git merge --abort` and returns
`Success == false` with `ConflictFiles`; any other failure is an error. A
clean merge is committed. Note that this switches the main checkout to the
target branch.

`PrecheckParallelBranchDivergence` (`preflight.go`) runs before a wave of
work: it blocks a branch that has diverged from its upstream, optionally one
that is behind, and allows one that is only ahead or has no remote. The git
calls go through an injectable `BranchDivergenceRunner`.

## Install

```sh
go get github.com/hairglasses-studio/worktree-isolate
```

Requires Go 1.26+ and a `git` binary on `$PATH`.

## Quick start

From a fresh clone, with Go and git installed:

```sh
git clone https://github.com/hairglasses-studio/worktree-isolate
cd worktree-isolate
go run ./example
```

[`example/main.go`](example/main.go) builds a scratch repository under the
system temp directory, creates a worktree, derives its resource profile,
commits a change, squash-merges it back through an approval gate, and cleans
up. Output from a real run (temp paths and the default branch name differ per
machine):

```text
base repo: /tmp/worktree-isolate-example-3948333068/repo (branch "master")
worktree:  /tmp/worktree-isolate-example-3948333068/repo-feature/hello (branch "feature/hello", base "master")
resources: port=20942 db=wti_feature_hello_ca26 tmpdir=/tmp/wti-wt-feature_hello-61d7ca26
env:       [WTI_PORT=20942 WTI_DB=wti_feature_hello_ca26 WTI_TMPDIR=/tmp/wti-wt-feature_hello-61d7ca26]
committed: true
approval requested: merge branch "feature/hello" into "master" -> approved
merge:     success=true merged=[hello.txt] conflicts=[]
worktree removed
```

The snippet below shows the same calls in your own code.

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

## Guarantees and non-goals

Each guarantee names the test that proves it.

- The same branch always gets the same port, database name and temp
  directory, and different branches get different profiles:
  `TestWithResourceProfile_Deterministic`,
  `TestWithResourceProfile_DistinctBranchesDiffer` (`resource_profile_test.go`).
- A taken port is skipped when a probe is given, and a nil probe returns the
  hashed profile: `TestResourceProfileWithProbe_AvoidsTakenPort`,
  `TestResourceProfileWithProbe_NilPredicateReturnsBase`.
- A refused pre-merge approval returns the refusal and leaves the target
  branch without the change: `TestMergeBackFnPreMergeApprovalRefused`
  (`mergeback_test.go`).
- A conflicting merge returns the conflicting files and leaves no merge in
  progress: `TestMergeBackFnConflictDetection`. A dry run reports conflicts
  without merging: `TestMergeBackFnWithDryRun`, `TestMergeBackFnDryRunWithConflicts`.
- Clean and squash merges succeed: `TestMergeBackFnCleanMerge`,
  `TestMergeBackFnWithSquash`.
- A diverged branch is blocked, a behind branch is blocked when requested,
  and an ahead-only branch is allowed:
  `TestPrecheckParallelBranchDivergenceBlocksDivergedBranch`,
  `TestPrecheckParallelBranchDivergenceBlocksBehindWhenRequested`,
  `TestPrecheckParallelBranchDivergenceAllowsAheadOnly` (`preflight_test.go`).
- Worktrees can be created, listed and removed through the package:
  `TestCreateWorktreeListRemoveLifecycle` (`worktree_test.go`).
- Non-goal: ports are hashed, not reserved. The port is `19000 + hash % 2000`,
  so there are 2000 slots, and two branches can get the same one. A clash is
  not detected: `WithResourceProfile` neither checks that a port is free nor
  looks at other branches, and the two agents will both try to bind it. With
  2000 slots a clash among about 50 concurrent branches is as likely as not.
  The only mitigation is `ResourceProfileWithProbe` with a probe you supply,
  which skips a port the probe reports taken; it cannot see a port another
  agent has chosen but not yet bound. The database name (sanitized branch name
  plus 16 bits of the hash) and the temp directory (sanitized branch name plus
  the full 32-bit hash) can clash far less often, but they are hashes too and
  are not checked either.
- Non-goal: no locking between agents and no protection of the shared object
  database; past a handful of worktrees use `CreateShallowClone`.

Behaviour without a dedicated test (read from the code, not proven by a test):

- A conflicting merge with `WithSquash`: the code runs `git merge --abort`
  afterwards, and a squash merge may leave no merge state for that to undo.
  Check the target branch after a conflicting squash.
- `CreateShallowClone` giving each clone its own object store and rerere
  state: its test only creates the clone.
- The `gitutil` helpers beyond what the merge-back and preflight tests use.

## Where this fits

Parallel coding agents need their own working copies, their own ports and
databases, and a controlled path back into the main branch. This package
gives each agent a worktree and a deterministic resource profile, and puts a
conflict report and an approval hook in front of the merge. It pairs with
[leasequeue](https://github.com/hairglasses-studio/leasequeue) (who may work
on which item),
[agent-consensus](https://github.com/hairglasses-studio/agent-consensus)
(quorum before a merge) and
[durable-recovery](https://github.com/hairglasses-studio/durable-recovery)
(resuming an agent in its worktree after a crash).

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
