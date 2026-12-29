package gitguard

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sumsolution/folkways/packages/folkways/internal/team"
)

// pushRepos is a brain repo cloned from a bare origin, with a session worktree, and an app repo.
type pushRepos struct {
	brain, worktree, app string
}

func commitFile(t *testing.T, dir, rel, body string) {
	t.Helper()
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", "docs: "+rel)
}

func clonedRepo(t *testing.T, root, name string) string {
	t.Helper()
	origin := filepath.Join(root, name+".git")
	seed := filepath.Join(root, name+"-seed")
	gitIn(t, root, "init", "-q", "--bare", "-b", "main", origin)
	gitIn(t, root, "init", "-q", "-b", "main", seed)
	commitFile(t, seed, "README.md", name+"\n")
	gitIn(t, seed, "push", "-q", origin, "main")
	clone := filepath.Join(root, name)
	gitIn(t, root, "clone", "-q", origin, clone)
	return clone
}

func newPushRepos(t *testing.T) pushRepos {
	t.Helper()
	root := t.TempDir()
	r := pushRepos{brain: clonedRepo(t, root, "brain"), app: clonedRepo(t, root, "app")}
	r.worktree = filepath.Join(root, "worktrees", "brain", "session-x")
	gitIn(t, r.brain, "worktree", "add", "-q", "-b", "session-x", r.worktree, "origin/main")
	return r
}

func (r pushRepos) cfg() team.Config { return team.Config{Dir: r.brain} }

func TestBrainPushesWithoutAskingByDefault(t *testing.T) {
	r := newPushRepos(t)
	commitFile(t, r.worktree, "efforts/x/00-STATUS.md", "status\n")
	for _, cmd := range []string{"git push origin HEAD:main", "git push origin HEAD:refs/heads/main", "git push -u origin session-x"} {
		if got := evaluate(cmd, r.worktree, r.cfg()); got != (verdict{}) {
			t.Errorf("%s: got %+v, want nothing", cmd, got)
		}
	}
	if got := evaluate("git push", r.brain, r.cfg()); got != (verdict{}) {
		t.Errorf("push from the main clone: got %+v, want nothing", got)
	}
}

func TestBrainPushOfKnowledgeToMainIsDenied(t *testing.T) {
	r := newPushRepos(t)
	commitFile(t, r.worktree, "knowledge/fact.md", "fact\n")
	for _, cmd := range []string{"git push origin HEAD:main", "git push origin +HEAD:main", "git push origin HEAD:heads/main", "git push --force-with-lease origin session-x:main"} {
		if got := evaluate(cmd, r.worktree, r.cfg()); !strings.Contains(got.deny, "knowledge/") {
			t.Errorf("%s: got %+v, want a knowledge/ deny", cmd, got)
		}
	}
	if got := evaluate("git push -u origin HEAD:docs/fact", r.worktree, r.cfg()); got.deny != "" {
		t.Errorf("knowledge/ on a PR branch must pass, got %+v", got)
	}
	commitFile(t, r.brain, "knowledge/other.md", "other\n") // the main clone tracks origin/main
	if got := evaluate("git push", r.brain, r.cfg()); !strings.Contains(got.deny, "knowledge/") {
		t.Errorf("plain push from main: got %+v, want a knowledge/ deny", got)
	}
}

func TestBrainPushApprovalFromConfig(t *testing.T) {
	r := newPushRepos(t)
	commitFile(t, r.worktree, "state/now.md", "now\n")
	cfg := r.cfg()
	cfg.Team.Push = map[string]string{"brain": "always"}
	if got := evaluate("git push origin HEAD:session-x", r.worktree, cfg); got.ask == "" || got.deny != "" {
		t.Errorf("always: got %+v, want ask", got)
	}
	cfg.Team.Push = map[string]string{"brain": "default-branch"}
	if got := evaluate("git push origin HEAD:main", r.worktree, cfg); got.ask == "" {
		t.Errorf("default-branch, push to main: got %+v, want ask", got)
	}
	if got := evaluate("git push origin HEAD:session-x", r.worktree, cfg); got != (verdict{}) {
		t.Errorf("default-branch, push to a branch: got %+v, want nothing", got)
	}
}

func TestBrainWorktreeSkipsTheReviewGate(t *testing.T) {
	r := newPushRepos(t)
	commitFile(t, r.worktree, "state/now.md", "now\n")
	cfg := r.cfg()
	cfg.Team.Review.Trigger = "pre-push"
	if got := evaluate("git push origin HEAD:main", r.worktree, cfg); got.deny != "" {
		t.Errorf("a brain worktree is the brain repo: got %+v", got)
	}
}

func TestAppPushAsksByDefault(t *testing.T) {
	r := newPushRepos(t)
	commitFile(t, r.app, "main.go", "package main\n")
	if got := evaluate("git push", r.app, r.cfg()); got.ask == "" || got.deny != "" {
		t.Errorf("app push: got %+v, want ask", got)
	}
	cfg := r.cfg()
	cfg.Team.Push = map[string]string{"app": "never"}
	if got := evaluate("git push", r.app, cfg); got != (verdict{}) {
		t.Errorf("app never: got %+v, want nothing", got)
	}
	cfg.Team.Review.Trigger = "pre-push"
	if got := evaluate("git push", r.app, cfg); got.deny == "" {
		t.Errorf("the review gate still denies: got %+v", got)
	}
}

func TestPushInUnknownDirectoryAsks(t *testing.T) {
	r := newPushRepos(t)
	if got := evaluate(`cd "$X" && git push`, r.brain, r.cfg()); got.ask == "" {
		t.Errorf("unknown directory: got %+v, want ask", got)
	}
	cfg := r.cfg()
	cfg.Team.Push = map[string]string{"app": "never"}
	if got := evaluate(`cd "$X" && git push`, r.brain, cfg); got != (verdict{}) {
		t.Errorf("unknown directory, both never: got %+v, want nothing", got)
	}
}

func TestPushPathInVariableGetsTheRepoVerdict(t *testing.T) {
	r := newPushRepos(t)
	commitFile(t, r.app, "main.go", "package main\n")
	unknownAsk := evaluate(`cd "$X" && git push`, r.brain, r.cfg()).ask
	for _, cmd := range []string{"W=" + r.app + `; git -C "$W" push`, "W=" + r.app + ` && cd "$W" && git push`} {
		got := evaluate(cmd, r.brain, r.cfg())
		if !strings.Contains(got.ask, "push.app") || got.ask == unknownAsk || got.deny != "" {
			t.Errorf("%s: got %+v, want the push.app ask", cmd, got)
		}
	}
	// What may not run is unknown afterwards: the right of `&&`, and a loop body for the next iteration.
	for _, cmd := range []string{
		"W=" + r.app + "; false && W=" + r.brain + `; git -C "$W" push`,
		"W=" + r.brain + `; for i in 1 2; do git -C "$W" push; W=` + r.app + "; done",
		"for i in 1 2; do git push; cd " + r.app + "; done",
	} {
		if got := evaluate(cmd, r.brain, r.cfg()); got.ask != unknownAsk || got.deny != "" {
			t.Errorf("%s: got %+v, want the unknown-repo ask", cmd, got)
		}
	}
}

func TestReviewInABrainWorktreeCounts(t *testing.T) {
	r := newPushRepos(t)
	commitFile(t, r.app, "main.go", "package main\n")
	head := gitIn(t, r.app, "rev-parse", "HEAD")
	review := filepath.Join(r.worktree, "efforts", "x", "01-review.md")
	if err := os.MkdirAll(filepath.Dir(review), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(review, []byte("---\nsha: "+head+"\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := r.cfg()
	cfg.Team.Review.Trigger = "pre-push"
	if got := evaluate("git push", r.app, cfg); got.deny != "" {
		t.Errorf("a review written in the session worktree must count, got %+v", got)
	}
}

func TestSoloBrainKeepsKnowledgeAndAsks(t *testing.T) {
	r := newPushRepos(t)
	commitFile(t, r.worktree, "knowledge/fact.md", "fact\n")
	cfg := r.cfg()
	cfg.Team.Mode = "solo"
	got := evaluate("git push origin HEAD:main", r.worktree, cfg)
	if got.deny != "" || got.ask == "" {
		t.Errorf("solo: knowledge lands where the user chooses, and pushes ask by default; got %+v", got)
	}
}

func TestKnowledgeLandingFromConfig(t *testing.T) {
	r := newPushRepos(t)
	commitFile(t, r.worktree, "knowledge/fact.md", "fact\n")
	cfg := r.cfg()
	cfg.Team.Push = map[string]string{"knowledge": "direct"}
	cfg.Me.Push = map[string]string{"brain": "always"} // me.yaml loosens or tightens the ask, not the landing
	if got := evaluate("git push origin HEAD:main", r.worktree, cfg); got.deny != "" || got.ask == "" {
		t.Errorf("push.knowledge direct: want an ask and no deny, got %+v", got)
	}
	cfg.Team.Push = map[string]string{"knowledge": "pr"}
	cfg.Team.Mode = "solo"
	cfg.Me.Push = map[string]string{"knowledge": "direct"}
	if got := evaluate("git push origin HEAD:main", r.worktree, cfg); !strings.Contains(got.deny, "knowledge/") {
		t.Errorf("solo with push.knowledge pr, me.yaml direct: want a knowledge/ deny, got %+v", got)
	}
}

func TestDefaultBranchFallsBackToMaster(t *testing.T) {
	r := newPushRepos(t)
	gitIn(t, r.worktree, "push", "-q", "origin", "HEAD:refs/heads/master")
	gitIn(t, r.worktree, "fetch", "-q", "origin")
	gitIn(t, r.brain, "remote", "set-head", "origin", "-d")
	gitIn(t, r.brain, "update-ref", "-d", "refs/remotes/origin/main") // as if origin had only master
	commitFile(t, r.worktree, "knowledge/fact.md", "fact\n")
	if got := evaluate("git push origin HEAD:master", r.worktree, r.cfg()); !strings.Contains(got.deny, "knowledge/") {
		t.Errorf("no origin/HEAD and only master: got %+v, want a knowledge/ deny", got)
	}
}

func TestWorktreeReviewStaysInThePersonsFolder(t *testing.T) {
	r := newPushRepos(t)
	commitFile(t, r.app, "main.go", "package main\n")
	head := gitIn(t, r.app, "rev-parse", "HEAD")
	inbox := filepath.Join(r.worktree, "people", "ann", "inbox")
	if err := os.MkdirAll(inbox, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(inbox, "2026-10-27-review-"+head[:7]+".md"), []byte("review\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := r.cfg()
	cfg.Team.Review.Trigger = "pre-push"
	cfg.Me.Handle = "ann"
	if got := evaluate("git push", r.app, cfg); got.deny != "" {
		t.Errorf("ann's inbox review in the worktree must count, got %+v", got)
	}
	cfg.Me.Handle = "bob"
	if got := evaluate("git push", r.app, cfg); got.deny == "" {
		t.Error("another person's inbox review must not count")
	}
}

// skipRepos is an app repo with a reviewed commit R (a review of it in the brain repo's efforts/) and a
// pre-push config with the default skip paths.
func skipRepos(t *testing.T) (pushRepos, team.Config, string) {
	t.Helper()
	r := newPushRepos(t)
	commitFile(t, r.app, "main.go", "package main\n")
	reviewed := gitIn(t, r.app, "rev-parse", "HEAD")
	write(t, r.brain, "efforts/x/01-review.md", "---\nsha: "+reviewed+"\n---\n")
	cfg := r.cfg()
	cfg.Team.Review.Trigger = "pre-push"
	return r, cfg, reviewed
}

func TestReviewOfAncestorCoversSkipPathChanges(t *testing.T) {
	r, cfg, _ := skipRepos(t)
	commitFile(t, r.app, "docs/adr/0001.md", "status\n")
	commitFile(t, r.app, "docs/guide.md", "guide\n")
	if got := evaluate("git push", r.app, cfg); got.deny != "" {
		t.Errorf("docs-only commits after a reviewed commit must pass, got %+v", got)
	}
}

func TestReviewOfAncestorDoesNotCoverOtherChanges(t *testing.T) {
	r, cfg, _ := skipRepos(t)
	commitFile(t, r.app, "docs/guide.md", "guide\n")
	commitFile(t, r.app, "README.md", "readme\n")
	if got := evaluate("git push", r.app, cfg); !strings.Contains(got.deny, "no review of HEAD") {
		t.Errorf("a change outside the skip paths needs a review, got %+v", got)
	}
}

func TestRenameIntoSkipPathsNeedsReview(t *testing.T) {
	r, cfg, _ := skipRepos(t)
	if err := os.MkdirAll(filepath.Join(r.app, "docs"), 0o755); err != nil {
		t.Fatal(err)
	}
	gitIn(t, r.app, "mv", "main.go", "docs/main.go")
	gitIn(t, r.app, "commit", "-q", "-m", "docs: move")
	if got := evaluate("git push", r.app, cfg); got.deny == "" {
		t.Error("a rename from outside the skip paths must need a review")
	}
}

func TestReviewOfNonAncestorDoesNotCover(t *testing.T) {
	r, cfg, _ := skipRepos(t)
	gitIn(t, r.app, "reset", "-q", "--hard", "HEAD~1") // as after a rebase that dropped the reviewed commit
	commitFile(t, r.app, "docs/guide.md", "guide\n")
	if got := evaluate("git push", r.app, cfg); got.deny == "" {
		t.Error("a review of a commit that is not an ancestor of HEAD must not count")
	}
}

func TestEmptySkipPathsNeedsExactReview(t *testing.T) {
	r, cfg, _ := skipRepos(t)
	commitFile(t, r.app, "docs/guide.md", "guide\n")
	cfg.Team.Review.SkipPaths = []string{}
	if got := evaluate("git push", r.app, cfg); got.deny == "" {
		t.Error("review.skip_paths: [] must keep the exact-HEAD rule")
	}
}

func TestMeCannotWidenSkipPaths(t *testing.T) {
	r, cfg, _ := skipRepos(t)
	commitFile(t, r.app, "README.md", "readme\n")
	cfg.Me.Review.SkipPaths = []string{"**"}
	if got := evaluate("git push", r.app, cfg); got.deny == "" {
		t.Error("me.yaml review.skip_paths must be ignored")
	}
}

func TestInboxReviewOfAncestorCovers(t *testing.T) {
	r := newPushRepos(t)
	commitFile(t, r.app, "main.go", "package main\n")
	reviewed := gitIn(t, r.app, "rev-parse", "HEAD")
	write(t, r.brain, "people/ann/inbox/2026-10-28-review-"+reviewed[:7]+".md", "review\n")
	commitFile(t, r.app, "docs/guide.md", "guide\n")
	cfg := r.cfg()
	cfg.Team.Review.Trigger = "pre-push"
	cfg.Me.Handle = "ann"
	if got := evaluate("git push", r.app, cfg); got.deny != "" {
		t.Errorf("an inbox review of an ancestor must cover docs-only commits, got %+v", got)
	}
}

func TestLeadingSpaceDirIsNotDocs(t *testing.T) {
	r, cfg, _ := skipRepos(t)
	commitFile(t, r.app, " docs/evil.go", "package evil\n")
	if got := evaluate("git push", r.app, cfg); got.deny == "" {
		t.Error(`a file under " docs/" is outside docs/** and needs a review`)
	}
}

func TestReviewSHAMustBeAHash(t *testing.T) {
	r, cfg, _ := skipRepos(t)
	commitFile(t, r.app, "docs/guide.md", "guide\n")
	write(t, r.brain, "efforts/x/01-review.md", "---\nsha: HEAD~1\n---\n")
	if got := evaluate("git push", r.app, cfg); got.deny == "" {
		t.Error("a review sha that is a revision expression must not count")
	}
}

// unreviewedApp is an app repo with an unreviewed commit under review.trigger pre-push, and push.app never so
// that only the review gate can answer.
func unreviewedApp(t *testing.T) (pushRepos, team.Config) {
	t.Helper()
	r := newPushRepos(t)
	commitFile(t, r.app, "main.go", "package main\n")
	cfg := r.cfg()
	cfg.Team.Review.Trigger = "pre-push"
	cfg.Team.Push = map[string]string{"app": "never"}
	return r, cfg
}

func TestDeleteOnlyPushSkipsTheReviewGate(t *testing.T) {
	r, cfg := unreviewedApp(t)
	for _, cmd := range []string{
		"git push origin --delete old",
		"git push origin -d old",
		"git push -d origin old older",
		"git push --delete origin refs/heads/old",
		"git push origin --delete tag v1",
		"git push origin :old",
		"git push origin :old :refs/tags/v1",
		"git push origin +:old",
		"git push -q --no-verify --force origin :old",
		`git push origin --delete 'old' "older"`,
		`git push origin ":old" :'older'`,
		"git push origin :old && git push origin --delete older",
		"git push origin --delete old 2>&1",
		"git push origin --delete old >/dev/null 2>&-",
		"git push origin --delete old 2>&1 | tail -3",
		"git push origin --delete old &> out.txt",
	} {
		if got := evaluate(cmd, r.app, cfg); got != (verdict{}) {
			t.Errorf("%s: got %+v, want nothing", cmd, got)
		}
	}
}

func TestPushThatMaySendCommitsKeepsTheReviewGate(t *testing.T) {
	r, cfg := unreviewedApp(t)
	for _, cmd := range []string{
		// a delete next to something that sends commits
		"git push origin :old HEAD:feature",
		"git push origin HEAD:feature :old",
		"git push origin :old +HEAD:feature",
		"git push origin :old feature",
		"git push origin --delete old HEAD:feature",
		"git push origin :old tag v1",
		// not a delete: `:` pushes matching branches, `:path:dst` pushes a file from the index
		"git push origin :",
		"git push origin +:",
		"git push origin :old :",
		"git push origin :main.go:refs/tags/x",
		"git push origin --delete old --no-delete",
		"git push --delete --no-delete origin old",
		"git push origin -- --delete old",
		// no refspec, or the only word is the remote
		"git push --delete",
		"git push --delete origin",
		"git push :old",
		// options that send more, or that git-guard doesn't know
		"git push --mirror origin :old",
		"git push --all origin :old",
		"git push --branches origin :old",
		"git push --prune origin :old",
		"git push --prune origin 'refs/heads/*'",
		"git push --tags origin :old",
		"git push --follow-tags origin :old",
		"git push --recurse-submodules=on-demand origin :old",
		"git push --repo=origin :old",
		"git push --repo --delete origin old",
		"git push -o --delete origin old",
		"git push --push-option -d origin old",
		"git push --receive-pack --delete origin old",
		// words the shell can change
		"git push origin :old $X",
		"git push origin $X --delete old",
		`git push origin :old "$(git branch --show-current)"`,
		"git push origin :$X",
		"X='old HEAD:feature'; git push origin :$X",
		"IFS=,; X='old,--no-delete'; git push origin --delete $X",
		"git push origin :{old,HEAD:feature}",
		"git push origin --delete *",
		"git push origin --delete o?d [o]ld",
		"git push origin :$\\\n!", // bash reads the empty $! and passes a bare `:`
		// expansions: git-guard's value may not be the one the shell uses
		"B=old; git push origin --delete $B",
		`git push origin "${REF:-:old}"`,
		"Y=$(echo ' HEAD'); git push origin :old${Y:-}",
		"Y=$(echo 1); git push origin :old${Y:+ HEAD}",
		"for b in old HEAD; do git push origin ${b:-:old}; done",
		`set -- er HEAD; git push origin :old"$@"`,
		"export IFS=,; X=':old,HEAD'; git push origin $X",
		"export IFS=,; X='old,--no-delete'; git push origin --delete $X",
		`X=:old; for i in 1 2; do git push origin "$X"; X=HEAD:new; done`,
		"readonly X=HEAD:new\nX=:old\ngit push origin \"$X\"",
		`declare "-n" Y=X; X=:old; Y=HEAD:new; git push origin "$X"`,
		"export HOME=--no-delete; git push origin -d old ~",
		"OLDPWD=--no-delete; git push origin -d old ~-",
		"export HOME=--no-delete; git push origin -d old {~,}",
		// words the parser and bash split differently: `>&-word` closes the descriptor and passes word
		"git push origin :old >& -HEAD",
		"git push origin :old 2>&-HEAD:feature",
		"git push origin :old <&-HEAD:feature",
		"git push origin :old && >&-git push origin HEAD",
		"git push origin :old 2147483648>out", // too big for a descriptor: bash passes the number to git
		"git push origin :old 2147483648>&-",
		"git push origin :old 2147483648<in",
		"git push origin :old >\r HEAD:feature",
		"git push origin -d old \r# ; git push origin HEAD:feature",
		// another push on the line
		"git push origin -d old \\\r\ngit push origin HEAD", // bash ends the line at backslash-CR-LF
		"git push origin :old && git push",
		"git push origin :old; git push origin HEAD",
		"git push origin --delete old || git push origin feature",
		"git push origin :old & git push",
		"git push origin :old $(git push origin HEAD)",
	} {
		if got := evaluate(cmd, r.app, cfg); !strings.Contains(got.deny, "no review of HEAD") {
			t.Errorf("%s: got %+v, want the review deny", cmd, got)
		}
	}
}

func TestDeleteOnlyPushStillAsksForApproval(t *testing.T) {
	r, cfg := unreviewedApp(t)
	cfg.Team.Push = map[string]string{"app": "always"}
	for _, cmd := range []string{"git push origin --delete old", "git push origin :old"} {
		if got := evaluate(cmd, r.app, cfg); got.deny != "" || !strings.Contains(got.ask, "push.app is always") {
			t.Errorf("%s: got %+v, want the push.app ask", cmd, got)
		}
	}
	cfg.Team.Push = map[string]string{"app": "default-branch"}
	for _, cmd := range []string{"git push origin --delete main", "git push origin :main", "git push origin :old :main",
		"git push origin :refs/heads/main", "git push origin :heads/main", "git push origin -d heads/main"} {
		if got := evaluate(cmd, r.app, cfg); got.deny != "" || got.ask == "" {
			t.Errorf("%s: got %+v, want the default-branch ask", cmd, got)
		}
	}
	if got := evaluate("git push origin --delete old", r.app, cfg); got != (verdict{}) {
		t.Errorf("default-branch, delete of another branch: got %+v, want nothing", got)
	}
}
