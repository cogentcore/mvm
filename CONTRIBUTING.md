# Contributing

## Branches of this fork

This repository, github.com/cogentcore/mvm, is a fork of
[mvm-sh/mvm](https://github.com/mvm-sh/mvm). Its branches:

- `main` mirrors upstream mvm-sh/mvm and carries no fork changes. Update
  it only by fast-forwarding to `upstream/main`.
- Feature and fix branches (for example `goscript`) start from `main` and
  keep the upstream module path, `github.com/mvm-sh/mvm`. That way any of
  them can be offered upstream as a pull request, and they merge cleanly
  with upstream changes.
- `christmas-island` holds what we take from the
  [christmas-island/mvm](https://github.com/christmas-island/mvm) fork,
  another downstream fork of mvm-sh/mvm. Like a feature branch it starts
  from `main` and keeps the upstream module path. It is persistent: every
  later sync from that fork lands here too, as commits cherry-picked with
  `git cherry-pick -x` (so each records the original commit), and the
  branch is merged into `cogentcore` after each sync. Fork-specific fixes
  needed to make their commits work with ours (the goscript backend, for
  example) go in that merge or in a follow-up commit on `cogentcore`, not
  on `christmas-island`.
- `cogentcore` is the branch that Cogent Core projects (core, lab, ...)
  depend on. It renames the module and every import to
  `github.com/cogentcore/mvm`, and it is built only by merging the feature
  branches in. Do not develop features or fixes here: its own commits are
  only renames and the fixups that make merged branches work together
  (and fork-only docs like this one). When a merge brings in code with
  the old import path, fix it in a separate
  `rename: github.com/cogentcore/mvm` commit.

To work on a fix: branch from `main` (or add to an existing feature
branch), commit and test there, then merge that branch into `cogentcore`
and apply the rename to any new imports. Upstream changes come in by
fast-forwarding `main` and merging it into the feature branches. Changes
from another fork go onto a feature branch of their own (`christmas-island`
for that fork). Neither goes straight onto `cogentcore`.

To sync from christmas-island/mvm (remote `christmas`):

```
git remote add christmas https://github.com/christmas-island/mvm.git  # once
git fetch christmas upstream
git switch christmas-island
git cherry -v christmas-island christmas/main   # "+" = not taken yet
git cherry-pick -x <commit>...                  # the ones we want
```

`git cherry` compares patches, so commits we already took (or that
reached us through upstream) show as `-`. Their other branches can hold
commits not yet on their `main`; list those with
`git log --no-merges christmas/<branch> ^christmas/main ^christmas-island`.
Not every commit is taken: their interrupt, callback-panic and context
series (late 2026-11) conflicts with the goscript runLoop tiers and is
left out for now.

A go.work that lists a local mvm checkout replaces
`github.com/cogentcore/mvm` only while that checkout is on `cogentcore`.
A feature branch declares the module `github.com/mvm-sh/mvm`, so with one
checked out, projects that require `github.com/cogentcore/mvm` silently
build against the version in their go.mod instead.

## Getting involved

Mvm is a free and open-source project, and your feedback and
contributions are needed and always welcome.

[Issues](https://github.com/cogentcore/mvm/issues) and
[pull requests](https://github.com/cogentcore/mvm/pulls) are opened at
<https://github.com/cogentcore/mvm>.

If you are not sure something is a bug, or want to discuss a possible
new feature before filing an issue, start a thread in
[GitHub Discussions](https://github.com/cogentcore/mvm/discussions).
That is the preferred venue for mvm-related questions and for shaping a
change before any code is written.

To try the interpreter without a local checkout, the
[mvm playground](https://mvm.sh/playground) runs it in the browser.

## Building and testing

```
make test    # tests with race detector and coverage
make lint    # golangci-lint (gofumpt + the linters in .golangci.yaml)
```

Single-package and single-test forms used while iterating:

```
go test -v ./interp
go test -run TestExpr ./interp
go test -run "TestExpr/#05" ./interp
go test -bench Fib ./interp
```

Running the interpreter directly while debugging a change:

```
go run . run -e "fmt.Println(1+2)"   # evaluate one expression
go run . _samples/fib.go             # run a sample program
go run . test ./pkg                  # run Test* funcs in a local package dir
go run . test github.com/google/uuid # fetch a remote module and run its tests
```

When a program misbehaves, the `-x` flag (and the `MVM_TRACE`
environment variable) turn on a per-instruction trace: bare `-x` /
`MVM_TRACE=line` for source-line tracing, `-x=op` / `MVM_TRACE=op` for
bytecode tracing, `-x=all` for both. `MVM_DEBUG=1` dumps the compiled
data and code segments. Dropping a `trap()` call into the program (or
into a `_samples/*.go` repro) opens an interactive `debug>` prompt where
you can dump the call stack and memory. See
[docs/usage.md](docs/usage.md) for the full surface, and
[docs/architecture.md](docs/architecture.md) for how tracing and the
debugger are wired.

## Adding a regression test

Most language- and stdlib-level bugs are reproduced by adding a small
program under `_samples/` and asserting its output against `go run`'s.
The interpreter test in `interp/interpreter_test.go` walks `_samples/`
and runs each file; it also has an `etest` table for cases that are
awkward as standalone files.

- A `_samples/*.go` file is expected to compile and run, and to print
  exactly its trailing `// Output:` block.
- To skip a known-broken sample without removing it, add a top-level
  comment `// skip: reason here`. The runner leaves it in place but
  does not execute it. **Do not delete a failing sample.** Keeping it
  visible is how we track outstanding bugs -- a newly found bug should
  land as a skipped sample (or a skipped `etest` entry) in the same PR
  that discovers it, even if the fix comes later.
- For tests defined directly in `interp/interpreter_test.go` (the
  `etest` table), set `skip: true` on the entry rather than commenting
  it out.

## Updating generated files and bundled components

Several parts of the tree are generated; never hand-edit them. They
fall into four groups, all refreshed by `make generate`:

1. **Stringer files** -- `lang/token_string.go`, `vm/op_string.go`,
   `symbol/kind_string.go`. Regenerate after changing the `Token`,
   `Op`, or `Kind` enums. Requires `stringer`
   (`go install golang.org/x/tools/cmd/stringer@latest`).
2. **Stdlib bindings** -- one file per import path under `stdlib/core/`
   and `stdlib/ext/`, each headed `// Code generated by cmd/extract`.
   They are produced by `cmd/extract` from the
   `//go:generate go run ../cmd/extract` directives in `stdlib/gen.go`,
   reflecting over the packages in your active Go toolchain (`$GOROOT/src/...`).
   The `core` vs. `ext` split (link-footprint control) is defined by the
   `Core` map in `cmd/extract/categories.go`.
   To expose a new stdlib package: add a
   `//go:generate go run ../cmd/extract -stdlib <path> $GOROOT/src/<path>`
   line to `stdlib/gen.go` (and add it to `Core` if it is pure-compute
   and browser-safe), then `make generate`.
   See [docs/modules/extract.md](docs/modules/extract.md) and
   [docs/modules/stdlib.md](docs/modules/stdlib.md).
3. **Platform syscall bindings** -- `stdlib/ext/syscall_<os>_<arch>.go`,
   one per `go tool dist list` target.
   The `Makefile` `generate` target loops over all platforms;
   you do not invoke `extract` for these by hand.
4. **The embedded std module** -- `stdlib/src.zip`, a
   Go-module-proxy-format zip of the synthetic `github.com/mvm-sh/std`
   module, committed to the repo (it is `//go:embed`-ed by
   `stdlib/srcfs.go`, so the tree builds without a regeneration step).
   That module holds the interpreted-Go sources for packages mvm runs as
   source rather than native bridges, plus stdlib patches under its
   `patches/` directory. Native bridges and shadow packages live here in
   `mvm` instead (`stdlib/bridges.go`, `stdlib/patcher.go`,
   `stdlib/jsonx`, `stdlib/errorsx`); see ADR-012, ADR-013, ADR-017.
   Rebuild it (and commit the result) only when editing the std module:
   `make generate` repacks it from a clone of
   <https://github.com/mvm-sh/std> at `../std` (override with
   `MVMSTD_SRC=/path/to/clone`).

So a fresh clone builds and tests as-is.
Running `make generate` (only needed after a Go-toolchain bump or a std-module edit)
additionally requires `stringer` installed, a working Go toolchain (for `$GOROOT`),
and for the embedded zip, a sibling `mvm-sh/std` clone.

The `verify-generated` CI workflow rebuilds everything and fails on any
diff, so commit the regenerated files in the same PR. Its weekly cron
also catches drift introduced by new Go toolchain or `mvm-sh/std`
releases.

## Style

- Code is formatted with `gofumpt` (a stricter superset of `gofmt`),
  enforced by golangci-lint. Run `make lint` after every change.
- Keep source files ASCII-only unless a non-ASCII character is truly
  unavoidable.
- Keep comments concise, or omit them.
  The code should be self-explanatory and the design lives in `docs/`.
  Non-exported funcs usually need no doc comment; reserve inline comments
  for non-obvious *why* (a subtle invariant, a workaround, a footgun).
- In Markdown sources (`*.md` -- docs, ADRs, this file) and in code
  comments (block, doc, and multi-line `//` runs), start each sentence
  on its own line (wrapping long ones as needed).
  A single-sentence comment stays one line.
  It keeps diffs sentence-scoped and lets you edit a sentence without
  reflowing its neighbours.
  Older docs and comments still use fixed-column wrapping; convert one to
  this style when you are substantially editing it, not as a standalone
  reformat.
- Generated files (see above) are produced by `make generate` -- don't
  edit them by hand.

## Documentation

- [docs/index.md](docs/index.md): documentation entry point
- [docs/usage.md](docs/usage.md): CLI reference, tracing, the trap() debugger, remote imports
- [docs/architecture.md](docs/architecture.md): pipeline, memory model, key design decisions
- [docs/modules/](docs/modules/): per-package reference
- [docs/decisions/](docs/decisions/): architecture decision records (ADRs)

If you change behavior covered by an ADR, please update the ADR (or
add a new one) in the same PR.
