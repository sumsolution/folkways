# 0016. Each repo declares its kind; sync gives an app repo its team's rules and tells it which team repo is its own

| | |
|---|---|
| Status | accepted (Summer Jordan, 2026-12-29) |
| Date | 2026-10-30 |
| Owner | Summer Jordan |
| Reviewers | Summer Jordan (one-person team, `adr.reviewers.min: 0`) |
| Review window | until Summer's review of the PR that adds this record, done 2026-12-29 |

Absorbs the "sessions start in either repo" ADR (team repo `efforts/app-repo-first`, Direction row 1) and the
content half of draft 0009 ([app-repo-first 22](https://github.com/sumsolution/folkways-command/blob/ceb6cda/efforts/app-repo-first/22-adr-outbound-sync.md)).

Code links are folkways `origin/main` @ `2bd8838` (0.5.0).

## Issue

Sessions can start in an app repo or in the team repo (app-repo-first Direction row 1), and single-repo efforts
and reviews now live in the app repo ([0015][adr-0015]). The code has no idea which kind of repo it is in. It
calls whatever directory the session started in "the team repo" ([team.go:51-70][team-load]), and git-guard's
"brain" means "same git common dir as that directory" ([push.go:130-135][isbrain]). Two bugs follow:

- [folkways#86][i86]: in a session started in an app repo, a push skips the review gate. With no `folkways.yaml`
  there, no hook but session-start runs at all ([hookrun.go:46-49][hookrun]). With one, git-guard treats the app
  repo as the brain, skips the gate ([guard.go:182-184][checkpush]) and applies `push.brain: never`. Either way an
  unreviewed push reaches `main` with no prompt (probed, [app-repo-first 27](https://github.com/sumsolution/folkways-command/blob/ceb6cda/efforts/app-repo-first/27-finding-gate-in-app-repo-sessions.md)).
- [folkways#81][i81]: `folkways sync` run in an app repo writes brain files there, because it accepts any git
  toplevel ([main.go:203-214][teamroot]).

An app repo also can't see the person's `.local/me.yaml` or the team's rules: both live in the team repo
([lifecycle-skills 06](https://github.com/sumsolution/folkways-command/blob/ceb6cda/efforts/lifecycle-skills/06-research-config.md) findings 6, 7). The path resolver, `efforts.root` and per-repo packs
all need the same answer, so it comes first (team repo `efforts/lifecycle-skills/00-STATUS.md`, Next, order agreed 2026-10-29).

How does a repo declare its kind, what does sync write into an app repo, and how does an app-repo session find the
team repo?

## Relevant context

- Summer chose an explicit `kind` over inferring it from "has `folkways.yaml` with `members`" (2026-10-29,
  team repo `efforts/lifecycle-skills/00-STATUS.md`, Decisions).
- `folkways.yaml` is parsed leniently: unknown keys are ignored ([team.go:72-77][team-load]; 06 finding 4), so a
  new `kind` key is backward compatible.
- `sync` writes `.claude/skills/`, `.claude/settings.json`, `.folkways/instructions.md`, `.folkways/prompts/` and
  the manifest, and refuses to run over edited framework files ([teamsync.go:71-96, 142-181][teamsync]).
  `.folkways/` is framework-owned ([0015][adr-0015] context).
- Every repo, brain or app, commits its skills and hook entries ([0012][adr-0012]). Hooks run wherever those
  entries are committed, so git-guard runs in app-repo sessions.
- Overlays live in the team repo's `overlays/` and are compiled by `sync`. An app repo can only get the team's
  compiled skills from a sync that reads the team repo.
- The main-clone guard skips the session's project dir: "the folkways repo itself is never guarded"
  ([guard.go:206-226][mainclone]). In an app-repo session that exempts the app repo's main clone (inferred, not
  run; 27).
- Session start offers brain setup in any repo without `folkways.yaml` ([sessionstart.go:21-26][ss]), so an
  app-repo session is told folkways isn't set up.
- Worktrees follow `<projects_dir>/.worktrees/<repo>/<branch>` and main clones `<projects_dir>/<repo>`
  (`.folkways/instructions.md`, "Project repos"). From any checkout, `git rev-parse --git-common-dir` gives the
  main clone's `.git`, so `projects_dir` is two levels up from it.
- The brain does not list itself in `repos[]`; app repos are listed there.
- Cloud agents and outside contributors work in an app repo with no team-repo clone. The gate must still hold
  there, wherever hooks run (not in GitHub's agents, [0012][adr-0012]).
- A new app repo has no folkways files, so nothing in it names its team repo.
- App repos can be public; folkways itself is. `folkways.yaml` holds member names and GitHub handles, tracker and
  docs URLs, and the names and URLs of the team's other repos
  ([template](../../packages/content/templates/folkways.yaml)).
- The hooks read only `mode`, `git`, `hooks`, `review`, `push` and `handoff` from it ([team.go:18-32][team-yaml]).

## Decision

Option 3: sync writes a repo file (Summer chose it over 3a, 2026-10-30). We will:

1. **Declare kind.** `folkways.yaml` gets `kind: brain`; a file without `kind` is a brain (current repos keep
   working). An app repo carries `.folkways/repo.yaml` with `kind: app`. A repo with neither has kind `none`. When
   both exist, `repo.yaml` wins, so a stray `folkways.yaml` can't turn the gate off; session start and `doctor`
   report it, and a first sync refuses a repo that has one. `brain` is the only valid `kind` in `folkways.yaml`:
   sync and `doctor` report any other value, and hooks never read it as a brain. A repo that the team repo in use
   lists in `repos[]` is gated as `app` even before its first sync, whatever files it has.
2. **Run sync in the app repo.** `folkways sync` run in an app repo finds the team repo (rule 4) and writes the
   same files as today plus `.folkways/repo.yaml`; the team's overlays go in only if the repo is marked private
   (rule 3). The first sync names the team repo:
   `folkways sync --team-repo <path>`. `repo.yaml` then records the team repo's `origin` URL and its name (the last
   part of that URL, without `.git`), so on the standard layout later syncs need no flag.
   - **The check:** whichever way the team repo was found, it has to list the app repo's `origin` URL in `repos[]`.
   - **Refusals:** not listed, no team repo found, or a team repo whose `origin` is missing or a local path: exit 1,
     write nothing, and say what to do (add the repo to `repos[]`, pass `--team-repo`, push the team repo to a
     remote, or create one with `folkways init`). A plain `folkways sync` in a repo with neither file and no
     `FOLKWAYS_BRAIN` therefore writes nothing, which is the fix for [#81][i81].
   - **`folkways upgrade`** outside a team repo follows the same rules. Today it needs only a manifest, and would
     sync a private app repo without the team's overlays, and any app repo without `repo.yaml`. At the version
     already synced it still does nothing; `sync` picks up rule changes.
3. **Copy the team's config into `repo.yaml`, and the team's overlays only into private repos.** The file is in the
   manifest, so local edits stop the next sync; changes go in the team repo. It adds `kind`, `team_repo` and, in a
   public copy, `left_out`; every other key keeps its name and shape from `folkways.yaml`. A public copy looks like
   this:

   ```yaml
   kind: app
   team_repo: { name: example-team, url: git@github.com:example/example-team.git }
   efforts: { root: efforts }
   left_out: [team, members, tracker, docs, repos, research, adr, notifications, knowledge_audit]
   review: { trigger: pre-push }
   tracker: { type: jira }
   repos:
     - { name: web-app, url: git@github.com:example/web-app.git, default_branch: main }
   # and the other keys listed below
   ```

   One setting in the team's `folkways.yaml` decides how much an app repo gets, `private: true` in its `repos[]`
   entry:
   - **`private: true`: the full copy.** `repo.yaml` holds all of `folkways.yaml`, and the skills are compiled with the
     team's overlays, as in the team repo. Skills read what their `## Config` section names, and the app-repo skills
     together name nearly every key (all but `team` and `hooks` at `2bd8838`).
   - **Anything else: a public copy.** Sync works offline and can't see whether a repo is public, so a repo counts as
     public unless the value is exactly `true`. Its skills are the framework's own, without overlays, and its
     manifest lists none. Its `repo.yaml` holds only the keys in this list:
     - `mode`, `efforts.root`, `handoff.bands`, `qa.allowed_envs`, `tracker.type`, `docs.type`
     - `git`: `commit_convention`, `commit_pattern`, `scopes`, `branch_pattern`, `merge`
     - `review`: `trigger`, `skip_paths`; `push`: `brain`, `app`, `knowledge`
     - `hooks`: the known hook names; `models`: `cheap` and `strong` per tool
     - `adr`: `targets`, `repo_path`, `reviewers.min`, `reviewers.outside_team`
     - `repos[]`: `name`, `url` and `default_branch` of the app repo's own entry

     Member names, GitHub handles, tracker and docs links, chat channels and the team's other repos stay out of
     `repo.yaml`. So does any key added later, until someone adds it to this list.

   Either copy holds values, not comments, and HTTPS URLs lose any user name, password or token. `left_out` names
   the known top-level keys that a public copy dropped or cut down; a full copy has no such key. Sync prints those
   keys and the overlays it left out, with the setting for private repos (`private: true`). The gate loses nothing,
   because every key the hooks read is on the list. A skill that needs a left-out key takes it from the team repo
   when that is found; otherwise it does what it does for an unset key, and doesn't report it as missing.

   A changed setting takes effect at the next sync, which replaces the repo's framework files as a set:
   - **Private to public** (`private` removed): the skills are rewritten without overlays, the overlay entries leave
     the manifest, and `repo.yaml` is cut to the list.
   - **Public to private** (`private: true` added): the skills are compiled with the overlays, and `repo.yaml` gets the
     full copy.

   Neither needs `--force`, because the files still match the last sync. Until that sync the repo keeps what it had;
   `doctor` reports the mismatch when the team repo is found.
4. **Find the team repo.** A repo of kind `brain` is its own team repo and skips this rule, unless the session's team
   repo or `FOLKWAYS_BRAIN` is a different repo that lists it in `repos[]`; then it counts as an app repo with no
   `repo.yaml` (rule 1). Anywhere else, use the first of these that applies:
   1. `--team-repo <path>` (sync and upgrade), or the team repo the session started in, if it passes the check below
      (hooks).
   2. `FOLKWAYS_BRAIN`.
   3. `<projects_dir>/<brain name>`, with the name from `repo.yaml` and `projects_dir` derived from the checkout
      layout.

   Accept it only if its `folkways.yaml` is `kind: brain` (or has no `kind`, rule 1) and:
   - **`repo.yaml` exists:** its `origin` URL matches the one in `repo.yaml`. `sync --team-repo <path> --force`
     skips this match and records the new URL, for a team repo that moved or an app repo that changed teams.
     `--force` keeps its current meaning too, and never skips the `repos[]` check.
   - **No `repo.yaml` yet, in a first sync:** there is no URL to match, so the person names the team repo, by flag or
     variable, and its `repos[]` entry for this app repo (rule 2) confirms the pair.
   - **No `repo.yaml`, in a hook** (a `none` repo): in a session started in a team repo, that one applies, as today.
     A worktree of the session's own repo (same git common dir) uses the session's kind and rules, so a branch older
     than the first sync is still gated. Otherwise the team repo that the session found, or `FOLKWAYS_BRAIN`,
     applies only if its `repos[]` lists this repo, so unrelated clones aren't gated.

   URLs match on host and path, ignoring the user, a trailing `.git` or `/`, and the host's case, so the SSH and
   HTTPS forms of one repo are equal. When the flag or variable points to the wrong place, the next route isn't
   tried: sync exits 1 and names it; hooks count the team repo as not found, and session start names the variable.
   Found: read the rules there, and `.local/me.yaml` for the handle, `projects_dir` and personal overrides. Not
   found: run on `repo.yaml` alone (06's option (c), with (a) as override).
5. **Load the rules by rule 4, then key git-guard on the pushing repo's kind**, not on the session dir. Every hook
   but session-start stops today where there is no `folkways.yaml` ([hookrun.go:46-49][hookrun]), so the hook runner
   has to find the rules first; then all hooks run in app repos. Kind `brain`: today's brain rules. Kind `app` or
   `none`: the review gate, `push.app`, and reviews looked up in the pushing repo's `efforts.root`
   ([0015][adr-0015]), in the personal root (rule 6), and in the team repo's checkouts when it is found. Rules come
   from the team repo when found, else from `repo.yaml`; a `none` repo that rule 4 gives neither has no rules. The
   main-clone guard exempts only kind `brain`. That is the fix for [#86][i86].
6. **Session start in an app repo** prints what it prints today (personal root, review trigger, push approval,
   `folkways.yaml`, `.local/me.yaml`), read from the team repo, and the team repo's path. The personal root is an
   absolute path in the team repo, so notes don't land in the app repo. When no team repo is found it prints
   `repo.yaml` instead of both files, with the clone command from its URL (on a local machine) or a note that it runs
   without one. The personal root is then the app repo's `.local/` ([0015][adr-0015]), whatever `mode` says;
   whatever creates that folder puts a `.gitignore` holding `*` in it, so notes are never committed. It no longer
   offers brain setup.

Why: the gate has to hold with no team repo on the machine, so the rules must be in the app repo; rendering them
from the team repo keeps one place to edit them. The file is under `.folkways/`, which sync already owns and
checks for edits, so it adds no new ownership rule. Naming the team repo once, on the first sync, is explicit and
works with any folder layout; after that, finding it next to the app repo needs no setup step on most machines, and
the env var covers the rest. A forgotten `private` key costs an app repo its overlays and some context, where the
opposite default would publish people's names and the team's own text. (Summer chose the first-sync flag; leaving
names, handles and doc links out of public app repos from the start; and one setting that marks a repo private,
without which overlays stay out too, 2026-12-29.)

Non-goals: how sync reaches app repos without a person running it (draft 0009, narrowed to delivery and
parked); syncing app repos from the team repo, until many need updating at once; the resolver's command and
fields; pack membership (06's catalog question); `efforts.root` per repo.

Size: about 450 Go lines plus about 30 fixtures: `team` kind and `repo.yaml` parse about 50, team-repo discovery
about 60, sync in an app repo (flag, registry check, render, public copy, error paths) about 200, `upgrade` and
`doctor` about 50, git-guard re-keyed about 40, session start about 20, plus skill text. (unconfirmed:
estimated from 06 "Size" and 0015's git-guard figure, not drafted)

## Options considered

Deep analysis: [06](https://github.com/sumsolution/folkways-command/blob/ceb6cda/efforts/lifecycle-skills/06-research-config.md) ("How an app repo finds the brain", "Failure modes"), [08](https://github.com/sumsolution/folkways-command/blob/ceb6cda/efforts/lifecycle-skills/08-research-cli-steps.md)
(Risks 1), app-repo-first [27](https://github.com/sumsolution/folkways-command/blob/ceb6cda/efforts/app-repo-first/27-finding-gate-in-app-repo-sessions.md).

Kind and app-repo config:

| # | Option | Pros | Cons | Trade-off |
|---|---|---|---|---|
| 1 | Infer kind: brain if `folkways.yaml` has `members` (or solo) | No new key or file | A team adopting a repo can't say what it is; a missing field silently flips the kind and the gate; Summer ruled it out | Cheapest, but the gate depends on a guess |
| 2 | App repo commits its own `folkways.yaml` with `kind: app` | One file name everywhere; the app team can edit it | Two places set the rules, so they drift; today's code and #81's acceptance criteria read `folkways.yaml` as "brain or adopting" | Gives app repos control, at the cost of a second source of truth |
| 3 | Sync writes `.folkways/repo.yaml` with kind, team repo and rendered rules (chosen) | Gate works with no team repo; one place to edit rules; edit check already exists | The copy lags until the next sync, which matters where the team repo isn't found; app teams can't tune a rule locally | Keeps app repos self-sufficient, but sessions without the team repo can run on old rules |
| 3a | …`repo.yaml` holds only kind and team repo; rules read from the team repo at run time | Rules always current; smallest file | Contributors, and cloud agents that run hooks, get no gate without the team repo, which is #86 again | Simple, but fails open exactly where the gate matters most |
| 4 | No repo file; env var or a pointer file in `~/.config/folkways/` only | No sync change | Nothing in the clone says it is an app repo; cloud agents have neither | Fixes local sessions, leaves the rest unguarded |

Finding the team repo after the first sync (rule 4):

| # | Option | Pros | Cons | Trade-off |
|---|---|---|---|---|
| a | `FOLKWAYS_BRAIN` env var only | Explicit; trivial | Every person sets it per shell and tool; unset means silent fallback | Precise, but easy to forget |
| b | Pointer file written by `onboard` (precedent: `offered` file, [sessionstart.go:91-125][ss]) | Set once per machine | One brain per machine; another setup step; stale when the clone moves | Works for one team per laptop |
| c | Name from `repo.yaml`, resolved next to the app repo; `FOLKWAYS_BRAIN` overrides (chosen) | No setup on a standard layout; verified by `kind` and URL | Fails on a non-standard layout without the override | Uses the layout folkways already prescribes, with an escape hatch |

First sync of a new app repo (rules 2 and 4):

| # | Option | Pros | Cons | Trade-off |
|---|---|---|---|---|
| i | Path on the command, `folkways sync --team-repo <path>` (chosen) | Explicit; any folder layout; the diff appears in the repo you are in | One new flag; people learn of it from the error message | One more thing to type, once per app repo |
| ii | `FOLKWAYS_BRAIN` env var only | Already in rule 4, so nearly free | Easy to forget; apps opened from the Dock may not see it (inferred, not tested); names the wrong team if you work with two | Costs nothing to build, but fails for reasons a person can't see (kept as the override) |
| iii | Run from the team repo, which lists its app repos | No path to type; could sync every app repo at once | Writes into a repo you aren't in, possibly the main clone the guard protects; needs each app repo's location | Best for many repos, more than one new repo needs (left for later) |

What a public app repo gets (rule 3):

| # | Option | Pros | Cons | Trade-off |
|---|---|---|---|---|
| p | Copy everything unless `public: true` is set | No change for private repos | Forgetting the key publishes names, links and overlay text, and git history keeps them | Convenient until the one time it isn't set |
| q | Public copy with no overlays unless `private: true` is set (chosen) | Works offline and on any host; one setting for config and overlays; forgetting it publishes no member names, handles, doc links or overlay text | Private repos need one line for everything; agents in public repos use the framework's default skills; the key list needs upkeep | A missing key costs some context instead of someone's privacy |
| r | Ask the host whether the repo is public | Nothing to set | Sync needs network access and a login; per-host code; the answer can change after the sync | Accurate when it works, but still needs a default for when it can't |
| s | Public copy for every app repo | One format; no setting | Private repos lose the team's overlays, and reviewers, tracker and docs settings when no team repo is at hand, for no gain | Simplest, but private teams pay for a risk they don't have |
| t | Option q, plus a separate setting or `sync` flag for overlays | A public repo could take overlays that are safe to publish | Two settings to keep in step; a flag has to be remembered on every sync, and forgetting it once strips the overlays | More control than anyone has asked for yet |

## Consequences

- Easier: an app-repo session gets the gate, `push.app`, its effort root and the person's overrides without
  being in the team repo. The resolver can read `kind` instead of guessing (lifecycle-skills 08, Risks 1).
- Harder: where the team repo isn't found (cloud agents, contributors), a rule change reaches an app repo only when
  someone syncs it. With manual sync (the dogfood repo) that can lag; draft 0009's delivery closes it. Where the
  team repo is found, the gate and session start use that clone's rules, with no sync. Compiled skills always wait
  for a sync.
- A person's stricter `review.trigger` and `push.app` overrides apply only when the team repo is found.
- Copying rules means the gate can differ for a while between a session that finds the team repo and one that
  doesn't. `session-start` could warn when the found team repo's rules differ from `repo.yaml` (not decided).
- The path given to `--team-repo` isn't stored: `repo.yaml` is committed, and a path belongs to one machine. On a
  non-standard layout, each person sets `FOLKWAYS_BRAIN` or passes the flag again.
- A private app repo carries `members` (names, GitHub handles), `repos` and the tracker and docs URLs. Before it is
  made public, remove `private: true`, sync and merge that; git history still holds the old copy and overlay text.
- A public app repo still names its team repo and that repo's URL, since rule 4 and the clone command need them. The
  URL gives no access to a private team repo, but it does show that one exists.
- With no team repo on the machine, skills in a public app repo can't suggest reviewers, link tickets or search the
  team's docs and other repos.
- Agents in public app repos, folkways included, use the framework's default skills, even when the team repo is on
  the machine, because skills are compiled at sync. Rules that must hold there belong in `folkways.yaml`, not in an
  overlay ([0001][adr-0001]).
- An overlay's data files stay in the team repo. In a private app repo the compiled skill can name such a file, and
  a session can read it only when the team repo is found.
- `FOLKWAYS_BRAIN` names one team repo. For someone on two teams, a session started in the other team's app repo
  runs on `repo.yaml` until it is unset; a session in either team repo is not affected.
- An app repo not in `repos[]` can't be synced. The team adds it first, which makes `repos[]` the registry 0009
  assumed.
- Brain-only skills (`onboard`, `setup`, `knowledge-audit`) are still written into app repos until packs exist.
- #86 stays open until the git-guard change ships. The interim from 27 (ask instead of allow when the session dir
  has no `folkways.yaml`) is separate and small, but belongs in the hook runner, before it stops for that reason.
- Follow-on work, build step 5 in the team repo's lifecycle-skills effort: `kind` and `repo.yaml` in `team`; sync in
  app repos (#81), with `--team-repo`, the public copy, and overlays by `private`; `upgrade` and `doctor` in app
  repos; git-guard re-keyed (#86) together with 0015's effort-root lookup and `skip_paths` default (ticket to draft);
  session start. The template gets `kind` and `repos[].private`. `instructions.md` and the skills accept `repo.yaml`
  in place of `folkways.yaml` and run without `.local/me.yaml` when there is no team repo; today `start` stops in
  both cases. Then the resolver reads `kind` (step 6).
- Revisit if app teams need to tune rules locally (option 2), if non-standard layouts make the override common, or if
  enough app repos need syncing at once to build it from the team repo.

## Related decisions

- [0012][adr-0012]: every repo commits its skills and hooks. This decides what else an app repo carries.
- [0014][adr-0014]: `push.brain` and `push.app`. This decides which one applies.
- [0015][adr-0015]: effort homes. Its git-guard lookup needs the kind; its `efforts.root` is rendered here.
- [0006][adr-0006] (proposed): Claude-format files only. `repo.yaml` is folkways config, not tool config.
- Draft 0008 (folkways#43): sync writes only folkways-owned paths. `.folkways/repo.yaml` is one.
- Draft 0009 ([22](https://github.com/sumsolution/folkways-command/blob/ceb6cda/efforts/app-repo-first/22-adr-outbound-sync.md)): narrowed to delivery; this takes its content half.

## Interested parties

- Beta team (when it is set up).

[adr-0001]: 0001-overlay-enforcement.md
[adr-0006]: 0006-app-repo-files.md
[adr-0012]: 0012-cli-only.md
[adr-0014]: 0014-brain-pushes-without-asking.md
[adr-0015]: 0015-effort-homes.md
[i81]: https://github.com/sumsolution/folkways/issues/81
[i86]: https://github.com/sumsolution/folkways/issues/86
[team-load]: https://github.com/sumsolution/folkways/blob/2bd8838/packages/folkways/internal/team/team.go#L51-L77
[team-yaml]: https://github.com/sumsolution/folkways/blob/2bd8838/packages/folkways/internal/team/team.go#L18-L32
[hookrun]: https://github.com/sumsolution/folkways/blob/2bd8838/packages/folkways/internal/hookrun/hookrun.go#L46-L49
[isbrain]: https://github.com/sumsolution/folkways/blob/2bd8838/packages/folkways/internal/gitguard/push.go#L130-L135
[checkpush]: https://github.com/sumsolution/folkways/blob/2bd8838/packages/folkways/internal/gitguard/guard.go#L178-L184
[mainclone]: https://github.com/sumsolution/folkways/blob/2bd8838/packages/folkways/internal/gitguard/guard.go#L206-L226
[teamroot]: https://github.com/sumsolution/folkways/blob/2bd8838/packages/folkways/cmd/folkways/main.go#L203-L214
[teamsync]: https://github.com/sumsolution/folkways/blob/2bd8838/packages/folkways/internal/teamsync/teamsync.go#L71-L181
[ss]: https://github.com/sumsolution/folkways/blob/2bd8838/packages/folkways/internal/sessionstart/sessionstart.go#L21-L125
