package gitguard

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sumsolution/folkways/packages/folkways/internal/output"
	"github.com/sumsolution/folkways/packages/folkways/internal/payload"
	"github.com/sumsolution/folkways/packages/folkways/internal/team"
	"mvdan.cc/sh/v3/syntax"
)

var (
	header    = regexp.MustCompile(`^(?:feat|fix|docs|style|refactor|perf|test|build|ci|chore|revert)(?:\(([a-z0-9._-]+)\))?!?: \S`)
	mainGuard = map[string]bool{"checkout": true, "switch": true, "pull": true, "reset": true, "rebase": true}
)

// Run checks the Bash command of a PreToolUse payload and prints a deny decision when a rule is broken.
func Run(p payload.Payload, cfg team.Config) {
	cmd := p.BashCommand()
	if cmd == "" {
		return
	}
	switch v := evaluate(cmd, p.Cwd, cfg); {
	case v.deny != "":
		output.Deny(v.deny)
	case v.ask != "":
		output.Ask(v.ask)
	}
}

// checkCommand returns the first deny reason of a command line ("" to allow).
func checkCommand(cmd, payloadCwd string, cfg team.Config) string {
	return evaluate(cmd, payloadCwd, cfg).deny
}

// evaluate checks every git command of a command line: the first deny reason, else the first ask reason.
// A line that does not parse is allowed: git-guard catches mistakes, it is not a shell.
func evaluate(cmd, payloadCwd string, cfg team.Config) verdict {
	file, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(cmd), "")
	if err != nil {
		return verdict{}
	}
	dir := payloadCwd
	if dir == "" {
		dir, _ = os.Getwd()
	}
	home, _ := os.UserHomeDir()
	w := &walker{cfg: cfg, res: newResolver(home)}
	w.list(file.Stmts, cwd{dir, dir != ""}, true)
	if w.reason != "" {
		return verdict{deny: w.reason}
	}
	return verdict{ask: w.ask}
}

// Commit options that take an operand. A short one in a cluster (`-Skey`, `-Fmsg.txt`) takes the rest of the
// cluster, or the next word when nothing is attached. -S and -u take only an attached operand.
const (
	shortWithOperand   = "FcCt"
	shortOptionalAfter = "Su"
)

// commitArgs is what the message check needs from the arguments of a `git commit`.
type commitArgs struct {
	msg     arg    // the first message given by -m, -am, -m<msg>, --message <msg> or --message=<msg>
	file    arg    // without one, the last file given by -F <file>, -F<file>, --file <file> or --file=<file>
	edit    bool   // -e or --edit, unless --no-edit comes later
	cleanup string // the last --cleanup mode
}

// parseCommit reads the arguments of a `git commit`. A short-option cluster is read left to right: an m ends it
// with the message, an option with an operand ends it without one. msg and file are not ok when there is none or
// it is not statically known.
func parseCommit(args []arg) commitArgs {
	var c commitArgs
	for i := 0; i < len(args); i++ {
		if !args[i].ok {
			if attachesFile(literalPrefix(args[i].w)) {
				c.file = arg{}
			}
			continue
		}
		var next arg
		if i+1 < len(args) {
			next = args[i+1]
		}
		v := args[i].val
		name, value, _ := strings.Cut(v, "=")
		attached := arg{val: value, ok: true}
		switch {
		case v == "--":
			return c
		case v == "--message":
			return commitArgs{msg: next}
		case name == "--message":
			return commitArgs{msg: attached}
		case v == "--file":
			c.file = next
			i++
		case name == "--file":
			c.file = attached
		case v == "--cleanup":
			c.cleanup = next.val
			i++
		case name == "--cleanup":
			c.cleanup = value
		case v == "--edit" || v == "--no-edit":
			c.edit = v == "--edit"
		case strings.HasPrefix(v, "-") && !strings.HasPrefix(v, "--"):
		cluster:
			for k := 1; k < len(v); k++ {
				switch o := v[k]; {
				case o == 'e':
					c.edit = true
				case o == 'm':
					if k+1 < len(v) {
						return commitArgs{msg: arg{val: v[k+1:], ok: true}}
					}
					return commitArgs{msg: next}
				case strings.IndexByte(shortWithOperand, o) >= 0:
					operand := arg{val: v[k+1:], ok: true}
					if operand.val == "" {
						operand = next
						i++
					}
					if o == 'F' {
						c.file = operand
					}
					break cluster
				case strings.IndexByte(shortOptionalAfter, o) >= 0:
					break cluster
				}
			}
		}
	}
	return c
}

// attachesFile reports whether a word that starts with prefix and goes on with an unknown value names a message
// file: `--file="$F"`, `-F"$F"` or `-aF"$F"`.
func attachesFile(prefix string) bool {
	if strings.HasPrefix(prefix, "--") || !strings.HasPrefix(prefix, "-") {
		return strings.HasPrefix(prefix, "--file=")
	}
	i := strings.IndexAny(prefix, "m"+shortWithOperand+shortOptionalAfter)
	return i > 0 && prefix[i] == 'F'
}

// subjectOf returns the first non-empty line of a message.
func subjectOf(msg string) string {
	for _, line := range strings.Split(msg, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			return line
		}
	}
	return ""
}

// personalHint names the personal root in a deny message.
func personalHint(cfg team.Config) string {
	if cfg.Solo() {
		return "the repo root"
	}
	return "people/<handle>"
}

// shorten cuts a subject for a deny message: the first line of a file can be the whole file.
func shorten(subject string) string {
	const limit = 100
	if r := []rune(subject); len(r) > limit {
		return string(r[:limit-3]) + "..."
	}
	return subject
}

// checkCommit checks the message of `git commit args...` run in cur; earlier is the literal text before it on the line.
func checkCommit(args []arg, cur cwd, earlier []string, cfg team.Config) string {
	convention := cfg.Team.Git.CommitConvention
	if convention == "none" {
		return ""
	}
	c := parseCommit(args)
	msg := c.msg
	if c.file.ok {
		msg.val, msg.ok = readMessage(c.file.val, cur, earlier)
		if c.dropsComments() {
			msg.val = withoutComments(msg.val)
		}
	}
	if !msg.ok {
		return ""
	}
	subject := subjectOf(msg.val)
	if convention == "pattern" {
		return checkPattern(subject, cfg.Team.Git.CommitPattern)
	}
	m := header.FindStringSubmatch(subject)
	if m == nil {
		return fmt.Sprintf("Commit message is not Angular \"type(scope): subject\": \"%s\".", shorten(subject))
	}
	scopes := cfg.Team.Git.Scopes
	if len(scopes) == 0 {
		return ""
	}
	if m[1] == "" {
		return fmt.Sprintf("Commit message needs a scope: \"type(scope): subject\", one of folkways.yaml git.scopes (%s).", strings.Join(scopes, ", "))
	}
	for _, s := range scopes {
		if s == m[1] {
			return ""
		}
	}
	return fmt.Sprintf("Scope \"%s\" is not in folkways.yaml git.scopes (%s).", m[1], strings.Join(scopes, ", "))
}

// checkPattern checks the subject against git.commit_pattern. An empty or invalid pattern checks nothing.
func checkPattern(subject, pattern string) string {
	re, err := regexp.Compile(pattern)
	if pattern == "" || err != nil || re.MatchString(subject) {
		return ""
	}
	return fmt.Sprintf("Commit subject doesn't match folkways.yaml git.commit_pattern (%s): \"%s\".", pattern, shorten(subject))
}

func gitOut(dir string, args ...string) (string, error) {
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).Output()
	return strings.TrimSpace(string(out)), err
}

func checkPush(dir string, cfg team.Config) string {
	if cfg.ReviewTrigger() != "pre-push" {
		return ""
	}
	if isBrain(dir, cfg) {
		return "" // the brain repo or its worktrees: knowledge goes by PR, state and work by direct push
	}
	head, err := gitOut(dir, "rev-parse", "HEAD")
	if err != nil || head == "" {
		return "" // not a repo we can read: fail open
	}
	skip := cfg.ReviewSkipPaths()
	for _, brain := range brainCheckouts(cfg) {
		personal := rebase(cfg.PersonalRoot(), cfg.Dir, brain)
		if hasReview(brain, personal, head) {
			return ""
		}
		for _, sha := range reviewedSHAs(brain, personal) {
			if coversHead(dir, sha, head, skip) {
				return ""
			}
		}
	}
	return fmt.Sprintf("Push blocked: review.trigger is pre-push and no review of HEAD %s exists. Run the review first (a file under efforts/ or %s/work/ with frontmatter sha: %s, or %s/inbox/<date>-review-%s.md).", head[:min(7, len(head))], personalHint(cfg), head, personalHint(cfg), head[:min(7, len(head))])
}

// checkMainClone denies checkout/switch/pull/reset/rebase in a main clone (`.git` is a directory)
// under projects_dir. Worktrees have a `.git` file and pass.
func checkMainClone(sub, dir string, cfg team.Config) string {
	if cfg.Me.ProjectsDir == "" {
		return ""
	}
	projects, err1 := filepath.EvalSymlinks(cfg.Me.ProjectsDir)
	target, err2 := filepath.EvalSymlinks(dir)
	if err1 != nil || err2 != nil || !within(projects, target) {
		return ""
	}
	top, err := gitOut(target, "rev-parse", "--show-toplevel")
	if err != nil {
		return ""
	}
	if info, err := os.Stat(filepath.Join(top, ".git")); err != nil || !info.IsDir() {
		return ""
	}
	if sameDir(top, cfg.Dir) {
		return "" // the folkways repo itself is never guarded
	}
	return fmt.Sprintf("git %s in the main clone %s is not allowed. Create a worktree instead (git worktree add) and work there.", sub, top)
}

func within(root, p string) bool {
	rel, err := filepath.Rel(root, p)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// sameDir reports whether two paths name the same directory once symlinks are resolved.
func sameDir(a, b string) bool {
	ra, err1 := filepath.EvalSymlinks(a)
	rb, err2 := filepath.EvalSymlinks(b)
	return err1 == nil && err2 == nil && ra == rb
}
