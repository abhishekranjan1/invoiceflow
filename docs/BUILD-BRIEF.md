# Build brief for contributors and helper agents

Read `docs/DESIGN.md` first. The task-by-task blueprint is in
`.shiva/plans/2026-12-20-invoiceflow-technical/NN-HANDOFF-*.txt` (one file per story). Each
numbered task there has `files`, `content`, `test first`, `proof` and `mutation` lines: build
exactly that, in that order, inside those files.

## Rules

1. **Go runs in a container.** Go is not installed on this machine. Use
   `scripts/go-container.sh go test ./pkg/platform/errx/...` (same for `go vet`, `gofmt`, `go build`).
   Work only on the packages you own; other helpers are writing other packages at the same time,
   so never run `./...` and never "fix" a package that is not yours.
2. **Do not edit `go.mod` or `go.sum`.** Every library is already pinned by `tools/deps.go`.
   If you need a library that is not there, stop and report it instead.
3. **Test first.** Write the failing test, see it fail for the right reason, then the code.
   Standard library `testing` only (no assertion libraries). Tests bind port 0, never a fixed port.
4. **Mutation check.** For each task's `mutation` line: copy the file aside into your OWN private
   folder made with `mktemp -d` (other helpers run at the same time; never use a shared or fixed backup
   name or the scratchpad), apply the `sed`, run the test and see it fail, then restore the file and
   confirm with `diff`. A break that changes nothing proves nothing.
5. **Tests that need Postgres, NATS or Docker** carry the build tag `integration`; they must
   compile (`go vet -tags integration <pkg>`) but are not run by you.
6. **Style.** `gofmt` clean, `go vet` clean, no hard-coded settings (read from environment through
   `pkg/platform/config`), money is whole minor units plus a currency code, errors are `errx` values
   (when `errx` exists), logs through `log/slog`. Short comments that explain why, not what.
7. **Do not commit, push or touch git.** The lead commits. Do not touch files outside your fence.
8. **Report** (short): the files you created, the exact test command and its closing `ok` lines,
   which mutations you ran, and anything you could not do or had to assume.
