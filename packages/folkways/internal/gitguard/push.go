package gitguard

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/sumsolution/folkways/packages/folkways/internal/team"
	"mvdan.cc/sh/v3/syntax"
)

// verdict is git-guard's answer for a command line: deny wins over ask; both empty allows.
type verdict struct {
	deny, ask string
}

// pushTarget is where a push goes: the remote and each source → destination branch. known is false when a
// word isn't statically known or the push names no single set of branches (--all, --mirror).
type pushTarget struct {
	remote string
	refs   [][2]string
	known  bool
}

// Push options whose operand is the next word.
var pushOptWithArg = map[string]bool{"--repo": true, "-o": true, "--push-option": true, "--receive-pack": true, "--exec": true}

// parsePush reads `git push [options] [remote [refspec...]]` run in dir. With no refspec it uses the
// branch's upstream, else the branch of the same name.
func parsePush(dir string, args []arg) pushTarget {
	var pos []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if !a.ok {
			return pushTarget{}
		}
		switch v := a.val; {
		case v == "--all" || v == "--mirror" || v == "--branches":
			return pushTarget{}
		case pushOptWithArg[v]:
			i++
		case strings.HasPrefix(v, "-"):
		default:
			pos = append(pos, v)
		}
	}
	branch, _ := gitOut(dir, "symbolic-ref", "--short", "-q", "HEAD")
	t := pushTarget{remote: "origin", known: true}
	if len(pos) > 0 {
		t.remote = pos[0]
	}
	if len(pos) <= 1 {
		dst := branch
		if up, err := gitOut(dir, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}"); err == nil {
			remote, b, _ := strings.Cut(up, "/")
			if len(pos) == 0 {
				t.remote = remote
			}
			if remote == t.remote {
				dst = b
			}
		}
		if dst == "" {
			return pushTarget{}
		}
		t.refs = [][2]string{{"HEAD", dst}}
		return t
	}
	for _, spec := range pos[1:] {
		src, dst, hasDst := strings.Cut(strings.TrimPrefix(spec, "+"), ":")
		if !hasDst {
			dst = src
			if src == "HEAD" {
				dst = branch
			}
		}
		if src == "" {
			src = "HEAD" // a deletion (`:branch`) is checked like a push of HEAD: approval still applies
		}
		dst = strings.TrimPrefix(strings.TrimPrefix(dst, "refs/"), "heads/")
		if dst == "" {
			return pushTarget{}
		}
		t.refs = append(t.refs, [2]string{src, dst})
	}
	return t
}

// Push options that change nothing about which refs a push sends.
var pushOptSameRefs = map[string]bool{"-f": true, "--force": true, "-q": true, "--quiet": true, "-v": true,
	"--verbose": true, "-n": true, "--dry-run": true, "--porcelain": true, "--atomic": true, "--no-verify": true}

// onlyDeletes reports whether `git push args...` can only delete remote refs, so no commit leaves the machine:
// it names a remote, and every ref is a `:ref` refspec or comes with --delete. Any word or option it isn't sure
// about makes it false, so the review gate stays on: --tags sends tags next to a delete, a bare `:` pushes matching
// branches, and `:path:dst` pushes a file from the index. push.followTags in git config isn't checked: with only
// deletes it sends tags of commits the remote already has.
func onlyDeletes(args []arg) bool {
	del := false
	var pos []string
	for _, a := range args {
		switch v := a.val; {
		// A resolved expansion isn't enough: the walker can miss a change to a variable, HOME or IFS.
		case !a.ok || !plainText(a.w.Parts):
			return false
		case v == "-d" || v == "--delete":
			del = true
		case pushOptSameRefs[v]:
		case strings.HasPrefix(v, "-"):
			return false
		default:
			pos = append(pos, v)
		}
	}
	if len(pos) < 2 {
		return false
	}
	for _, spec := range pos[1:] {
		ref, deletes := spec, true
		if !del {
			ref, deletes = strings.CutPrefix(strings.TrimPrefix(spec, "+"), ":")
		}
		if !deletes || ref == "" || strings.Contains(ref, ":") {
			return false
		}
	}
	return true
}

// plainText reports whether word parts hold only literal and quoted text. The parser leaves `~`, globs, braces and
// a `$` it read as literal in the text, so those characters count as an expansion too.
func plainText(parts []syntax.WordPart) bool {
	for _, p := range parts {
		switch p := p.(type) {
		case *syntax.Lit:
			if strings.ContainsAny(p.Value, "~*?[{$") {
				return false
			}
		case *syntax.SglQuoted:
			if p.Dollar {
				return false
			}
		case *syntax.DblQuoted:
			if p.Dollar || !plainText(p.Parts) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

// defaultBranch is the remote's default branch: refs/remotes/<remote>/HEAD, else "master" when the remote has
// a master and no main (a repo pushed after `git init` has no remote HEAD), else "main".
func defaultBranch(dir, remote string) string {
	if ref, err := gitOut(dir, "symbolic-ref", "--short", "refs/remotes/"+remote+"/HEAD"); err == nil {
		if b, ok := strings.CutPrefix(ref, remote+"/"); ok && b != "" {
			return b
		}
	}
	hasRef := func(b string) bool {
		_, err := gitOut(dir, "rev-parse", "--verify", "-q", "refs/remotes/"+remote+"/"+b)
		return err == nil
	}
	if !hasRef("main") && hasRef("master") {
		return "master"
	}
	return "main"
}

// brainCheckouts is the brain repo's main clone and its worktrees: a session writes reviews in its worktree.
func brainCheckouts(cfg team.Config) []string {
	dirs := []string{cfg.Dir}
	out, err := gitOut(cfg.Dir, "worktree", "list", "--porcelain")
	if err != nil {
		return dirs
	}
	for _, line := range strings.Split(out, "\n") {
		if p, ok := strings.CutPrefix(line, "worktree "); ok && !sameDir(p, cfg.Dir) {
			dirs = append(dirs, p)
		}
	}
	return dirs
}

// rebase moves path from under root to the same place under other ("" stays "").
func rebase(path, root, other string) string {
	rel, err := filepath.Rel(root, path)
	if path == "" || err != nil {
		return path
	}
	return filepath.Join(other, rel)
}

// isBrain reports whether dir is in the brain repo or one of its worktrees: they share a git common dir.
func isBrain(dir string, cfg team.Config) bool {
	a, err1 := gitOut(dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	b, err2 := gitOut(cfg.Dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	return err1 == nil && err2 == nil && sameDir(a, b)
}

// checkPushVerdict is the push rule set (ADR 0014): outside the brain, the review gate unless deletes says the
// push only deletes refs; in the brain, no knowledge/ change goes straight to the default branch unless
// push.knowledge is direct; then push.brain or push.app decides whether to ask.
func checkPushVerdict(dir string, args []arg, deletes bool, cfg team.Config) verdict {
	brain := isBrain(dir, cfg)
	if !brain && !deletes {
		if reason := checkPush(dir, cfg); reason != "" {
			return verdict{deny: reason}
		}
	}
	t := parsePush(dir, args)
	def := defaultBranch(dir, t.remote)
	toDefault := !t.known
	for _, r := range t.refs {
		if r[1] != def {
			continue
		}
		toDefault = true
		if brain && cfg.KnowledgeByPR() {
			if reason := checkKnowledge(dir, t.remote, r[0], def); reason != "" {
				return verdict{deny: reason}
			}
		}
	}
	kind := "app"
	if brain {
		kind = "brain"
	}
	switch approval := cfg.PushApproval(kind); {
	case approval == "always", approval == "default-branch" && toDefault:
		return verdict{ask: fmt.Sprintf("folkways.yaml push.%s is %s: confirm this push with the user.", kind, approval)}
	}
	return verdict{}
}

// checkKnowledge denies a push to the default branch whose new commits change knowledge/: knowledge lands by
// PR. It fails open when the remote branch can't be read.
func checkKnowledge(dir, remote, src, def string) string {
	out, err := gitOut(dir, "log", "--format=%h", remote+"/"+def+".."+src, "--", "knowledge/")
	if err != nil || out == "" {
		return ""
	}
	return fmt.Sprintf("Push blocked: commits for %s change knowledge/, which lands by PR. Push the branch and open a PR instead (the pr skill).", def)
}

// unknownPush is the verdict for a push whose directory isn't known: ask unless no push ever asks.
func unknownPush(cfg team.Config) verdict {
	if cfg.PushApproval("brain") == "never" && cfg.PushApproval("app") == "never" {
		return verdict{}
	}
	return verdict{ask: "git-guard can't tell which repo this push is in: confirm it with the user."}
}
