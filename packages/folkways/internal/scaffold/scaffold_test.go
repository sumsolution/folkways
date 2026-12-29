package scaffold

import (
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/sumsolution/folkways/packages/folkways/internal/bundle"
	"github.com/sumsolution/folkways/packages/folkways/internal/git"
)

// The unit cases the init fixtures can't express (fixtures/init/COVERAGE.md): templateTarget, and the
// cases below.

func TestTemplateTarget(t *testing.T) {
	for in, want := range map[string]string{
		"dot-gitignore":                  ".gitignore",
		"dot-claude/settings.json":       ".claude/settings.json",
		"AGENTS.md.tmpl":                 "AGENTS.md",
		"a/dot-b/dot-c.tmpl":             "a/.b/.c",
		"README.md":                      "README.md",
		"sub/notdot-x":                   "sub/notdot-x",
		"dot-dot-x":                      ".dot-x",
		"people/README.md":               "people/README.md",
		"efforts/dot-gitkeep.tmpl.tmpl2": "efforts/.gitkeep.tmpl.tmpl2",
	} {
		if got := templateTarget(in); got != want {
			t.Errorf("templateTarget(%q) = %q, want %q", in, got, want)
		}
	}
}

func gitEnv(t *testing.T) {
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for k, v := range map[string]string{"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com"} {
		t.Setenv(k, v)
	}
}

func TestInitWritesNoNodeFiles(t *testing.T) {
	gitEnv(t)
	dest, err := Init(filepath.Join(t.TempDir(), "Équipe (A)"), bundle.Embedded("1.2.3"), Options{})
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"package.json", "pnpm-workspace.yaml", "node_modules"} {
		if _, err := os.Stat(filepath.Join(dest, f)); err == nil {
			t.Errorf("init wrote %s", f)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dest, ".folkways", "manifest.json"))
	if err != nil || !strings.Contains(string(raw), `"version": "1.2.3"`) {
		t.Errorf("manifest: %s, %v", raw, err)
	}
}

// A folder init can't list is an error, and init must not delete it (TS throws EACCES and keeps it).
func TestInitKeepsUnreadableFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can list any folder")
	}
	dest := filepath.Join(t.TempDir(), "team")
	if err := os.Mkdir(dest, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dest, 0o755) })
	if _, err := Init(dest, bundle.Bundle{}, Options{Existing: true}); err == nil {
		t.Error("Init on an unreadable folder succeeded")
	}
	if _, err := os.Stat(dest); err != nil {
		t.Errorf("folder is gone: %v", err)
	}
}

func write(t *testing.T, dir string, contents map[string]string) {
	t.Helper()
	for name, content := range contents {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		mode := os.FileMode(0o644)
		if strings.HasPrefix(content, "#!") {
			mode = 0o755
		}
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
}

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git.Run(dir, args...)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// snapshot is every entry under dir, `.git` and empty folders included, with its mode and content or link
// target. It leaves out .git/objects: git add writes unreferenced objects there, which git gc removes.
func snapshot(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == filepath.Join(".git", "objects") {
			return filepath.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out[rel] = info.Mode().String()
		if d.Type()&fs.ModeSymlink != 0 {
			target, _ := os.Readlink(p)
			out[rel] += " -> " + target
		} else if d.Type().IsRegular() {
			raw, _ := os.ReadFile(p)
			out[rel] += "\n" + string(raw)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func checkSame(t *testing.T, before, after map[string]string) {
	t.Helper()
	if maps.Equal(before, after) {
		return
	}
	for p, v := range before {
		if a, ok := after[p]; !ok {
			t.Errorf("removed  %s", p)
		} else if a != v {
			t.Errorf("changed  %s", p)
		}
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			t.Errorf("added    %s", p)
		}
	}
}

// dirtyRepo is a repo with a commit and staged, unstaged and untracked changes.
func dirtyRepo(t *testing.T) string {
	t.Helper()
	gitEnv(t)
	dir := filepath.Join(t.TempDir(), "team")
	write(t, dir, map[string]string{"app.txt": "one\n", "staged.txt": "one\n", "knowledge/mine.md": "mine\n"})
	run(t, dir, "init", "-q", "-b", "trunk")
	run(t, dir, "add", "-A")
	run(t, dir, "commit", "-q", "-m", "mine")
	write(t, dir, map[string]string{"app.txt": "two\n", "staged.txt": "two\n", "untracked.txt": "new\n"})
	run(t, dir, "add", "staged.txt")
	return dir
}

// A failed commit leaves the folder and .git byte for byte as they were: index, last commit message, refs
// and reflogs, empty folders.
func TestInitExistingCommitFailsRestoresEverything(t *testing.T) {
	for _, hook := range []string{"pre-commit", "commit-msg"} {
		t.Run(hook, func(t *testing.T) {
			dir := dirtyRepo(t)
			// The hook also reformats a file init wrote, as formatters do.
			write(t, dir, map[string]string{".git/hooks/" + hook: "#!/bin/sh\necho x >> README.md\necho no >&2\nexit 1\n"})
			for _, d := range []string{"efforts", ".github/ISSUE_TEMPLATE"} {
				if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			before := snapshot(t, dir)
			if _, err := Init(dir, bundle.Embedded("1.2.3"), Options{Existing: true}); err == nil || !strings.Contains(err.Error(), "no") {
				t.Fatalf("err = %v, want the hook's refusal", err)
			}
			checkSame(t, before, snapshot(t, dir))
		})
	}
}

// Another git process holds the index lock, so git add fails.
func TestInitExistingAddFailsRestoresEverything(t *testing.T) {
	dir := dirtyRepo(t)
	write(t, dir, map[string]string{".git/index.lock": ""})
	before := snapshot(t, dir)
	if _, err := Init(dir, bundle.Embedded("1.2.3"), Options{Existing: true}); err == nil {
		t.Fatal("Init succeeded with the index locked")
	}
	checkSame(t, before, snapshot(t, dir))
}

// A success leaves the user's entries as they were, empty folders included, even when git ignores the
// scaffold's paths.
func TestInitExistingKeepsEntriesAndCommitsIgnoredPaths(t *testing.T) {
	dir := dirtyRepo(t)
	write(t, dir, map[string]string{".git/info/exclude": ".claude/\nREADME.md\n"})
	if err := os.MkdirAll(filepath.Join(dir, ".github/ISSUE_TEMPLATE"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("nowhere", filepath.Join(dir, "dangling")); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	if _, err := Init(dir, bundle.Embedded("1.2.3"), Options{Existing: true}); err != nil {
		t.Fatal(err)
	}
	after := snapshot(t, dir)
	for p, v := range before {
		if !strings.HasPrefix(p, ".git/") && after[p] != v {
			t.Errorf("%s: %q, want %q", p, after[p], v)
		}
	}
	tracked := run(t, dir, "ls-tree", "-r", "--name-only", "HEAD")
	for _, want := range []string{"README.md", ".claude/settings.json", ".claude/skills/setup/SKILL.md"} {
		if !strings.Contains("\n"+tracked+"\n", "\n"+want+"\n") {
			t.Errorf("%s is not in the init commit", want)
		}
	}
}

// init must not write through a link: the files would land outside the folder.
func TestInitExistingRefusesLinksAtItsPaths(t *testing.T) {
	gitEnv(t)
	outside := t.TempDir()
	dir := filepath.Join(t.TempDir(), "team")
	write(t, dir, map[string]string{"notes.txt": "mine\n"})
	for name, target := range map[string]string{"knowledge": outside, "README.md": filepath.Join(outside, "new.md"), ".claude": "missing"} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	before := snapshot(t, dir)
	_, err := Init(dir, bundle.Embedded("1.2.3"), Options{Existing: true})
	if err == nil || !strings.Contains(err.Error(), "\n  .claude\n  README.md\n  knowledge\n") {
		t.Errorf("err = %v, want the three links listed", err)
	}
	checkSame(t, before, snapshot(t, dir))
	checkSame(t, map[string]string{".": snapshot(t, outside)["."]}, snapshot(t, outside))
}

// With a .git that isn't this folder's repo, git would act on the repo around it.
func TestInitExistingRefusesBrokenGit(t *testing.T) {
	outer := dirtyRepo(t)
	dir := filepath.Join(outer, "sub")
	write(t, dir, map[string]string{"notes.txt": "mine\n"})
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, outer)
	if _, err := Init(dir, bundle.Embedded("1.2.3"), Options{Existing: true}); err == nil {
		t.Error("Init succeeded with an empty .git")
	}
	checkSame(t, before, snapshot(t, outer))
}

// A folder inside another repo gets a repo of its own, as a new folder there does; the outer repo is untouched.
func TestInitExistingInsideAnotherRepo(t *testing.T) {
	outer := dirtyRepo(t)
	dir := filepath.Join(outer, "sub")
	write(t, dir, map[string]string{"notes.txt": "mine\n"})
	index := snapshot(t, outer)[".git/index"]
	if _, err := Init(dir, bundle.Embedded("1.2.3"), Options{Existing: true}); err != nil {
		t.Fatal(err)
	}
	if got := run(t, dir, "log", "--format=%s"); got != "chore(folkways): init at 1.2.3" {
		t.Errorf("log = %q", got)
	}
	if got := run(t, outer, "log", "--format=%s"); got != "mine" || snapshot(t, outer)[".git/index"] != index {
		t.Errorf("outer repo changed: log %q", got)
	}
}

// A linked worktree has a .git file, and its index lives in the main repo.
func TestInitExistingInWorktree(t *testing.T) {
	repo := dirtyRepo(t)
	wt := filepath.Join(t.TempDir(), "wt")
	run(t, repo, "worktree", "add", "-q", "-b", "topic", wt)
	write(t, wt, map[string]string{"staged.txt": "three\n"})
	run(t, wt, "add", "staged.txt")
	hook := filepath.Join(repo, ".git/hooks/pre-commit")
	write(t, repo, map[string]string{".git/hooks/pre-commit": "#!/bin/sh\nexit 1\n"})
	before, beforeWT := snapshot(t, repo), snapshot(t, wt)
	if _, err := Init(wt, bundle.Embedded("1.2.3"), Options{Existing: true}); err == nil {
		t.Fatal("Init succeeded with a failing hook")
	}
	checkSame(t, before, snapshot(t, repo))
	checkSame(t, beforeWT, snapshot(t, wt))
	os.Remove(hook)
	if _, err := Init(wt, bundle.Embedded("1.2.3"), Options{Existing: true}); err != nil {
		t.Fatal(err)
	}
	if got := run(t, wt, "status", "--porcelain"); got != "M  staged.txt" {
		t.Errorf("status = %q", got)
	}
}

// Git's environment variables would send the commit, or its objects, to another repo.
func TestInitRefusesGitEnvironment(t *testing.T) {
	for name, value := range map[string]string{"GIT_DIR": ".git", "GIT_COMMON_DIR": ".git", "GIT_OBJECT_DIRECTORY": ".git/objects"} {
		t.Run(name, func(t *testing.T) {
			other, dir := dirtyRepo(t), dirtyRepo(t)
			before, beforeOther := snapshot(t, dir), snapshot(t, other)
			t.Setenv(name, filepath.Join(other, value))
			if _, err := Init(dir, bundle.Embedded("1.2.3"), Options{Existing: true}); err == nil || !strings.Contains(err.Error(), name+" is set") {
				t.Errorf("err = %v", err)
			}
			checkSame(t, before, snapshot(t, dir))
			checkSame(t, beforeOther, snapshot(t, other))
		})
	}
}

// Putting the index back must not write over a file that happens to sit beside it, or through a link there.
func TestInitExistingRestoreKeepsFilesBesideTheIndex(t *testing.T) {
	dir := dirtyRepo(t)
	outside := filepath.Join(t.TempDir(), "precious.txt")
	if err := os.WriteFile(outside, []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	write(t, dir, map[string]string{
		".git/hooks/commit-msg":        "#!/bin/sh\nexit 1\n",
		".git/COMMIT_EDITMSG.folkways": "mine\n",
	})
	if err := os.Symlink(outside, filepath.Join(dir, ".git/index.folkways")); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, dir)
	if _, err := Init(dir, bundle.Embedded("1.2.3"), Options{Existing: true}); err == nil {
		t.Fatal("Init succeeded with a failing hook")
	}
	checkSame(t, before, snapshot(t, dir))
	if got, _ := os.ReadFile(outside); string(got) != "mine\n" {
		t.Errorf("init wrote through the link: %d bytes", len(got))
	}
}

// In a cone-mode sparse checkout git add stages the top-level files, then fails on the rest.
func TestInitExistingPartialAddRestoresIndex(t *testing.T) {
	dir := dirtyRepo(t)
	run(t, dir, "sparse-checkout", "set", "--cone", "src")
	before := snapshot(t, dir)
	_, err := Init(dir, bundle.Embedded("1.2.3"), Options{Existing: true})
	if err == nil || !strings.HasPrefix(err.Error(), "git add failed; removed what init created:\n") {
		t.Fatalf("err = %v, want git add's refusal", err)
	}
	checkSame(t, before, snapshot(t, dir))
}

// Ctrl-C or a kill during the commit cleans up like any other failure.
func TestInitExistingInterruptedRestoresEverything(t *testing.T) {
	dir := dirtyRepo(t)
	// The hook's grandparent is this process: Ctrl-C reaches folkways and git, as in a terminal.
	write(t, dir, map[string]string{".git/hooks/pre-commit": "#!/bin/sh\nkill -INT " + strconv.Itoa(os.Getpid()) + " $PPID\nsleep 1\n"})
	before := snapshot(t, dir)
	_, err := Init(dir, bundle.Embedded("1.2.3"), Options{Existing: true})
	if err == nil || strings.Contains(err.Error(), "folkways.yaml") {
		t.Fatalf("err = %v, want a short failure", err)
	}
	checkSame(t, before, snapshot(t, dir))
}

// A signal after git has made the commit must not undo half of it.
func TestInitExistingInterruptedAfterCommitSucceeds(t *testing.T) {
	dir := dirtyRepo(t)
	write(t, dir, map[string]string{".git/hooks/post-commit": "#!/bin/sh\nkill -INT " + strconv.Itoa(os.Getpid()) + " $PPID\nsleep 1\n"})
	status := run(t, dir, "status", "--porcelain")
	if _, err := Init(dir, bundle.Embedded("1.2.3"), Options{Existing: true}); err != nil {
		t.Fatal(err)
	}
	if got := run(t, dir, "log", "--format=%s"); got != "chore(folkways): init at 1.2.3\nmine" {
		t.Errorf("log = %q", got)
	}
	if got := run(t, dir, "status", "--porcelain"); got != status {
		t.Errorf("status = %q, want %q", got, status)
	}
}

// Git skips reading a file whose size and time match the index, unless the index is as recent as the file.
// So the restored index keeps its time, or a same-second edit of the same size would stop showing.
func TestInitExistingRestoredIndexKeepsItsTime(t *testing.T) {
	dir := dirtyRepo(t)
	write(t, dir, map[string]string{".git/hooks/pre-commit": "#!/bin/sh\nexit 1\n"})
	index := filepath.Join(dir, ".git/index")
	before, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Init(dir, bundle.Embedded("1.2.3"), Options{Existing: true}); err == nil {
		t.Fatal("Init succeeded with a failing hook")
	}
	after, err := os.Stat(index)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Errorf("index time = %v, want %v", after.ModTime(), before.ModTime())
	}
}

// A commit would end, or be dropped by, whatever git is in the middle of.
func TestInitExistingRefusesUnfinishedGitOperation(t *testing.T) {
	for name, args := range map[string][][]string{
		"rebase":       {{"rebase", "-q", "-i", "HEAD~"}},
		"merge":        {{"merge", "-q", "--no-commit", "--no-ff", "side"}},
		"squash merge": {{"merge", "-q", "--squash", "side"}},
		"revert":       {{"revert", "--no-commit", "HEAD"}},
		"cherry-pick":  {{"cherry-pick", "--no-commit", "side"}},
		"bisect":       {{"bisect", "start"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := dirtyRepo(t)
			run(t, dir, "commit", "-q", "-a", "-m", "second")
			run(t, dir, "checkout", "-q", "-b", "side")
			write(t, dir, map[string]string{"side.txt": "side\n"})
			run(t, dir, "add", "side.txt")
			run(t, dir, "commit", "-q", "-m", "side")
			run(t, dir, "checkout", "-q", "trunk")
			t.Setenv("GIT_SEQUENCE_EDITOR", "sed -i.bak s/^pick/edit/")
			for _, a := range args {
				run(t, dir, a...)
			}
			before := snapshot(t, dir)
			_, err := Init(dir, bundle.Embedded("1.2.3"), Options{Existing: true})
			if err == nil || !strings.Contains(err.Error(), "in the middle of") {
				t.Errorf("err = %v, want a refusal", err)
			}
			checkSame(t, before, snapshot(t, dir))
		})
	}
}

// Ctrl-C can hit the git call that reads HEAD. Reading that as "no commits" would report a failed commit as done.
func TestInitExistingInterruptedHeadCheckIsAFailure(t *testing.T) {
	dir := dirtyRepo(t)
	write(t, dir, map[string]string{".git/hooks/pre-commit": "#!/bin/sh\nexit 1\n"})
	before := snapshot(t, dir)
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	for _, nth := range []string{"1", "2", "3"} { // the conflict check, before the commit, after it failed
		bin := t.TempDir()
		write(t, bin, map[string]string{"git": "#!/bin/sh\nif [ \"$*\" = \"rev-parse --quiet --verify HEAD\" ]; then\n" +
			"  echo x >> " + bin + "/calls\n  [ $(wc -l < " + bin + "/calls) -eq " + nth + " ] && kill -INT $$\nfi\nexec " + real + " \"$@\"\n"})
		t.Run(nth, func(t *testing.T) {
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
			if _, err := Init(dir, bundle.Embedded("1.2.3"), Options{Existing: true}); err == nil {
				t.Error("Init reported success without a commit")
			}
			if _, err := os.Stat(filepath.Join(bin, "calls")); err != nil {
				t.Error("the git wrapper never saw the HEAD check")
			}
			checkSame(t, before, snapshot(t, dir))
		})
	}
}
