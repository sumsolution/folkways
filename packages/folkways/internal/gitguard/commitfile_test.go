package gitguard

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sumsolution/folkways/packages/folkways/internal/team"
)

// messageFiles writes message files into a new directory and returns it: good and bad ones at the top, and in
// sub/ a msg.txt that is good where the top one is bad.
func messageFiles(t *testing.T) string {
	t.Helper()
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	mkdir(t, dir, "sub", "folder")
	for name, content := range map[string]string{
		"msg.txt":      "bad message\n\nthe body stays out\n",
		"good.txt":     "fix(auth): handle expired tokens\n\nbody\n",
		"blank.txt":    "\n  \nbad message\n",
		"crlf.txt":     "fix: windows\r\n\r\nbody\r\n",
		"comment.txt":  "# a comment\nfix: x\n",
		"long.txt":     strings.Repeat("é", 5000),
		"-":            "bad message\n",
		"sub/msg.txt":  "fix: in sub\n",
		"sub/only.txt": "bad message\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestCommitMessageFile(t *testing.T) {
	dir := messageFiles(t)
	t.Setenv("HOME", dir)
	const bad = `not Angular "type(scope): subject": "bad message".`
	checkAll(t, env{}, []dirCase{
		{"-F", "git commit -F msg.txt", dir, bad},
		{"attached -F", "git commit -Fmsg.txt", dir, bad},
		{"--file", "git commit --file msg.txt", dir, bad},
		{"--file=", "git commit --file=msg.txt", dir, bad},
		{"cluster", "git commit -aF msg.txt", dir, bad},
		{"attached in a cluster", "git commit -aFmsg.txt", dir, bad},
		{"good", "git commit -F good.txt", dir, ""},
		{"blank lines first", "git commit -F blank.txt", dir, bad},
		{"CRLF", "git commit -F crlf.txt", dir, ""},
		{"last file wins, as in git", "git commit -F msg.txt -F good.txt", dir, ""},
		{"last file wins: bad", "git commit -F good.txt --file=msg.txt", dir, bad},
		{"after --", "git commit -- -F msg.txt", dir, ""},
		{"operand of another option", "git commit -C -F msg.txt", dir, ""},

		// Read from where git reads it.
		{"cd", "cd sub && git commit -F msg.txt", dir, ""},
		{"cd: bad there", "cd sub && git commit -F only.txt", dir, bad},
		{"-C", "git -C sub commit -F msg.txt", dir, ""},
		{"-C: bad there", "git -C sub commit -F only.txt", dir, bad},
		{"parent", "cd sub && git commit -F ../msg.txt", dir, bad},
		{"absolute", "cd sub && git commit -F " + dir + "/msg.txt", dir, bad},
		{"absolute in an unknown directory", `cd "$X" && git commit -F ` + dir + "/msg.txt", dir, bad},
		{"relative in an unknown directory", `cd "$X" && git commit -F msg.txt`, dir, ""},
		{"tilde", "git commit -F ~/msg.txt", "/", bad},
		{"known variable", "F=" + dir + `/msg.txt; git commit -F "$F"`, "/", ""}, // named earlier in the line

		// Can't be read: allowed.
		{"missing", "git commit -F nope.txt", dir, ""},
		{"stdin", "git commit -F -", dir, ""},
		{"attached stdin", "git commit --file=-", dir, ""},
		{"stdin device", "git commit -F /dev/stdin", dir, ""},
		{"directory", "git commit -F sub", dir, ""},
		{"unknown variable", `git commit -F "$F"`, dir, ""},
		{"attached unknown variable", `git commit -F"$F"`, dir, ""},
		{"unknown variable after a file", `git commit -F msg.txt -F "$F"`, dir, ""},
		{"process substitution", "git commit -F <(echo bad)", dir, ""},
		{"no operand", "git commit -F", dir, ""},

		// git keeps comment lines of a -F file unless told to strip them or an editor opens.
		{"comment", "git commit -F comment.txt", dir, `"# a comment"`},
		{"comment, --cleanup=strip", "git commit --cleanup=strip -F comment.txt", dir, ""},
		{"comment, --cleanup strip", "git commit --cleanup strip -F comment.txt", dir, ""},
		{"comment, --cleanup=whitespace", "git commit --cleanup=whitespace -F comment.txt", dir, `"# a comment"`},
		{"comment, -e", "git commit -e -F comment.txt", dir, ""},
	})
}

// The hook runs before the line, so a file that the line itself may write still holds the old message.
func TestCommitMessageFileWrittenOnTheLine(t *testing.T) {
	dir := messageFiles(t)
	const bad = "not Angular"
	checkAll(t, env{}, []dirCase{
		{"heredoc", "cat > msg.txt <<'EOF'\nfix: new\nEOF\ngit commit -F msg.txt", dir, ""},
		{"heredoc and", "cat > msg.txt <<'EOF' && git commit -F msg.txt\nfix: new\nEOF", dir, ""},
		{"other spelling", "cat > " + dir + "/msg.txt <<'EOF'\nfix: new\nEOF\ngit commit -F ./msg.txt", dir, ""},
		{"printf", "printf 'fix: new' >msg.txt && git add -A && git commit -F msg.txt", dir, ""},
		{"block", "{ echo 'fix: new'; } > msg.txt; git commit -F msg.txt", dir, ""},
		{"tee", "echo 'fix: new' | tee msg.txt && git commit -F msg.txt", dir, ""},
		{"copy", "cp good.txt msg.txt && git commit -F msg.txt", dir, ""},
		{"script", `python3 -c "open('msg.txt','w').write('fix: new')" && git commit -F msg.txt`, dir, ""},
		{"directory in a variable", `cat good.txt > "$D/msg.txt" && git commit -F msg.txt`, dir, ""},
		{"path in a variable", "F=" + dir + `/msg.txt; cat good.txt > "$F"; git commit -F "$F"`, dir, ""},
		{"in a condition", "if true; then cp good.txt msg.txt; fi; git commit -F msg.txt", dir, ""},

		{"another file", "cp msg.txt other.txt && git add -A && git commit -F blank.txt", dir, bad},
		{"written afterwards", "git commit -F msg.txt && echo x > msg.txt", dir, bad},
	})
}

func TestCommitMessageFileDenyIsShort(t *testing.T) {
	dir := messageFiles(t)
	if got := checkCommand("git commit -F msg.txt", dir, team.Config{}); strings.Contains(got, "body") {
		t.Errorf("reason %q shows the body", got)
	}
	got := checkCommand("git commit -F long.txt", dir, team.Config{})
	if got == "" || strings.Count(got, "é") > 100 || strings.ContainsRune(got, '\uFFFD') {
		t.Errorf("reason %q, want a deny with a shortened subject", got)
	}
}

// Opening a named pipe would hang the hook until something writes to it.
func TestCommitMessageFileNamedPipe(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o644); err != nil {
		t.Skip(err)
	}
	if got := checkCommand("git commit -F pipe", dir, team.Config{}); got != "" {
		t.Errorf("reason %q, want a pass", got)
	}
}

func TestCommitConventionWithFile(t *testing.T) {
	dir := messageFiles(t)
	for _, c := range []struct{ convention, pattern, file, denied string }{
		{"pattern", "^bad", "msg.txt", ""},
		{"pattern", `^[A-Z]+-\d+: .+`, "msg.txt", "git.commit_pattern"},
		{"pattern", "", "msg.txt", ""},
		{"none", "", "msg.txt", ""},
	} {
		var cfg team.Config
		cfg.Team.Git.CommitConvention, cfg.Team.Git.CommitPattern = c.convention, c.pattern
		got := checkCommand("git commit -F "+c.file, dir, cfg)
		if (c.denied == "") != (got == "") || !strings.Contains(got, c.denied) {
			t.Errorf("%+v: reason %q", c, got)
		}
	}
	if got := checkCommand("git commit -F good.txt", dir, scoped("ci")); !strings.Contains(got, "not in folkways.yaml") {
		t.Errorf("scope: reason %q", got)
	}
}
