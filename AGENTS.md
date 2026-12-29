# folkways: framework development

Instructions for working on the framework itself. Not shipped; team repos get
`packages/content/instructions.md`.

## Layout

A pnpm workspace ([ADR 0003](docs/adr/0003-repo-layout.md)). Each package owns its source, tests and build.

| Path | Holds |
|---|---|
| `packages/content/` | `@folkways/content` (private): the framework's skills, instructions, prompts, settings fragment, workflows and init templates. `content.go` embeds it in the `folkways` binary; the plugin distributes it too |
| `packages/content/templates/` | One-time scaffold for `init`. `dot-x` becomes `.x`; `name.tmpl` becomes `name` |
| `go.mod`, `packages/folkways/` | The Go module (repo root, `github.com/sumsolution/folkways`). `packages/folkways` is `@folkways/hooks` (private); `.release-please-manifest.json` holds the CLI's version (ADR 0013). `cmd/folkways` is the CLI (ADR 0011), with `folkways hook <name>`; `cmd/folkways-hook` is the hook binary the plugin bundles (ADR 0002) until the plugin is removed |
| `packages/folkways/contract/` | Black-box hook contract suite: fixtures, rules, and the Go runner (`*_test.go`, run by `go test`) |
| `packages/folkways/clicontract/` | Black-box CLI contract suite (Go, `go test`): fixtures pinning the Go CLI (ADR 0011) |
| `packages/claude-plugin/` | `@folkways/claude-plugin`: builds the Claude Code plugin into `dist/` from `packages/content/` and the hook binaries. The root `.claude-plugin/marketplace.json` installs it from npm |
| `packages/evals/` | `@folkways/evals` (private, never published): behavior-eval runner. Builds a team repo per arm, runs `claude -p`, grades blind |
| `docs/adr/` | Framework decisions |
| `.goreleaser.yaml`, `install.sh`, `scripts/smoke-release.sh`, `.github/workflows/release.yml` | The release: GoReleaser builds `folkways` for darwin/linux × amd64/arm64; the smoke script tests the archives; the workflow publishes them and the Homebrew formula |

## Commands

From the repo root:

| Command | Does |
|---|---|
| `pnpm install` | install dev dependencies (pnpm version pinned in `packageManager`) |
| `pnpm test` | every package's tests |
| `pnpm run check` | every package's `tsc --noEmit` |
| `pnpm run build` | build every package (the hook packages to `packages/folkways/npm/` and the plugin, needs Go) |
| `pnpm --filter @folkways/evals test` | one package only (same for `check`, `build`, `@folkways/hooks`) |
| `pnpm --filter "@folkways/claude-plugin..." run build` | build the hooks, then the Claude Code plugin into `packages/claude-plugin/dist/` (needs Go); dogfood with `claude --plugin-dir packages/claude-plugin/dist` |
| `pnpm --filter @folkways/hooks run build` | cross-compile the `@folkways/hooks-<os>-<cpu>` packages into `packages/folkways/npm/` |
| `cd packages/folkways && go build -o bin/folkways ./cmd/folkways` | build the CLI (`./cmd/folkways-hook` for the plugin's hook binary) (Go 1.26+; `bin/` is gitignored; add `-ldflags "-X main.version=x.y.z"` to set `--version`) |
| `go vet ./... && go test ./...` | Go tests (from the root, includes the `packages/content` embed) and the hook contract suite; the suite builds `./cmd/folkways` and runs `folkways hook` |
| `cd packages/folkways && FOLKWAYS_HOOK_CMD="$PWD/bin/folkways-hook" FOLKWAYS_HOOKS=git-guard go test ./contract` | the contract suite against any build (`FOLKWAYS_HOOK_CMD="$PWD/bin/folkways hook"` works too); `FOLKWAYS_HOOK_BUDGET_MS=10` adds the hook latency check |
| `pnpm --filter @folkways/hooks test` | `go vet`, `go test`, then the vitest suite for the build script |
| `cd packages/folkways && go test -count=1 ./clicontract/` | the CLI contract suite against a fresh Go build; set `FOLKWAYS_CLI_CMD` to run it against another build |
| `go run ./packages/folkways/cmd/folkways <command>` | run the CLI from source |
| `node packages/evals/src/cli.ts run packages/evals/suites/<suite> --dry-run` | plan a behavior eval; drop `--dry-run` to run it (model calls on your account; needs Go; see `packages/evals/README.md`) |
| `goreleaser release --snapshot --clean --skip=publish` | build the release archives, `checksums.txt` and the formula into `dist/` (GoReleaser v2, the version `release.yml` pins) |
| `sh scripts/smoke-release.sh dist` | install the archive for this platform from `dist/` with `install.sh` and smoke-test it, with the hook contract suite when Go is on `PATH` |

## Rules

- **No company-specific content.** Names, portals, project keys, internal URLs and paths belong in team
  repos. Examples use synthetic values (`Example Team`, `EX`, `example.com`).
- **TypeScript** (evals, content tests, the plugin and hook build scripts): Node 24+, ESM. Only erasable syntax
  (no `enum`, `namespace`, parameter properties); import relative files with `.ts` extensions; `import type` for types. `tsconfig.base.json` enforces these.
- **Dependencies:** runtime deps are fine when they earn their place; they install into team repos.
  `pnpm-workspace.yaml` blocks versions younger than 7 days, provenance downgrades, non-registry
  subdependencies and unapproved build scripts. Don't relax these to make an install pass; wait or ask.
- **Package manager:** pnpm for this repo. Team repos need no Node: the `folkways` binary on `PATH` (ADR 0012).
- **CI actions** are pinned to full commit SHAs with a version comment (the repo requires it).
- **TDD:** write a failing test first, then fix. Run `pnpm run check && pnpm test` before every commit.
- **Expected failures** return `clierr.New(...)`; the CLI prints `folkways: <message>` with no stack trace.
- **Skills:** follow [docs/skill-authoring.md](docs/skill-authoring.md) (skeleton, overlay IDs, headless
  rules, trigger eval). `packages/content/test/skills.test.ts` checks the mechanical rules.
- **Commits:** Angular conventional commits, module scope (`cli`, `content`, `templates`, `skills`, `hooks`, `evals`,
  `docs`, `test`, `build`, `research`). Squash PRs.
- **Tests live with their package:** TypeScript in `packages/<pkg>/test/`, Go as `*_test.go`
  beside the code. A package never imports another's source.
- **Versions come from commits** (release-please, ADR 0013). On `main`, `feat` and `fix` (and breaking changes) in
  PR titles decide the next `folkways` version; below 1.0 a breaking change is a minor bump. `packages/evals` is
  excluded. PR titles become the release notes, so write them for users. A paragraph in a PR body that starts with a
  type (`feat:`, `fix:` …) also becomes an entry and can raise the bump: don't start one that way unless you mean it.
- **Releasing `folkways`:** `release-please.yml` keeps a release PR open (`build: release folkways <version>`) with
  `packages/folkways/CHANGELOG.md` and `.release-please-manifest.json`. Merging it creates the `v<version>` tag and a
  draft release; `release.yml` builds, smoke-tests, and publishes into that draft after approval in the `release`
  environment. Edit the release PR to fix notes; `Release-As: <version>` in a commit body forces a version. A
  prerelease tag `v<version>-rc.<n>` is pushed by hand on `main` before the release PR merges (its notes then say
  so; `release.yml` skips the manifest check for it); a final one only if release-please fails to tag a merged
  release PR.
- **The Claude Code plugin is generated.** Its skills, instructions and `hooks.json` come from `packages/content/`
  at build time; edit them there. The binary embeds the content, so a `feat(content)` or `fix(content)` change
  reaches team repos in the next release.
- **Hook renames, removals and event changes** are major bumps of `@folkways/hooks`.
- **CI** runs only the jobs for the packages a change touches; the `ci` job is the required check. A new
  package gets a filter and jobs in `.github/workflows/ci.yml`.
- **What's next** is the [issue list](https://github.com/sumsolution/folkways/issues); see [Working an issue](#working-an-issue).
- **Design record, plans, research and status** live in the team repo, [sumsolution/folkways-command](https://github.com/sumsolution/folkways-command)
  (private): plans and research for open work in `efforts/`, closed work indexed in `state/closed-efforts.md` ([ADR 0005](docs/adr/0005-closing-efforts.md)),
  what's built in `state/framework.md`.

## Working an issue

| Label | Means |
|---|---|
| `ready` | One outcome that fits one PR, results someone can test, no open question, nothing it waits on. An agent can start it as written |
| `needs-decision` | Waits on the maintainer |
| `now`, `next` | The current batch, and the one after it |

An open PR that links the issue means it's taken. Issues follow `.github/ISSUE_TEMPLATE/work-item.md`.

1. Take only a `ready` issue. Read it, the ADRs it names and the open PRs that touch the same files.
2. Work on a branch. For a code change, write a failing test for each "Done when" row first. Leave alone what "Out of scope"
   lists.
3. **Stop and ask** when the issue leaves a choice open, needs a new dependency, contradicts an ADR, or outgrows one PR.
   Say what you found, and don't pick for the maintainer.
4. Open a **draft** PR with `Closes #<n>` in the body and a title that follows the commit rules.
5. Get a review from a fresh session or subagent that sees only the repo, branch, base and HEAD SHA. Put its verdict and
   the SHA in the PR. Fix blocking findings, and say which others you left.
6. Mark the PR ready when `ci` passes and no blocking finding is open.

Only the maintainer merges, accepts ADRs, merges the release PR and approves the `release` environment. Issues and PRs
are public: nothing from the team repo goes into them.
