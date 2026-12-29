// Package scaffold creates a team repo (`folkways init`). It needs no Node: the content is embedded.
package scaffold

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/sumsolution/folkways/packages/folkways/internal/bundle"
	"github.com/sumsolution/folkways/packages/folkways/internal/clierr"
	"github.com/sumsolution/folkways/packages/folkways/internal/files"
	"github.com/sumsolution/folkways/packages/folkways/internal/git"
	"github.com/sumsolution/folkways/packages/folkways/internal/teamsync"
)

// templateTarget maps a template path: `dot-x` becomes `.x`, `name.tmpl` becomes `name`.
func templateTarget(rel string) string {
	parts := strings.Split(rel, "/")
	for i, p := range parts {
		if rest, ok := strings.CutPrefix(p, "dot-"); ok {
			parts[i] = "." + rest
		}
	}
	return strings.TrimSuffix(strings.Join(parts, "/"), ".tmpl")
}

// Options are init's flags.
type Options struct {
	// Existing allows a folder that already has files in it. Init adds to it and never changes what's there.
	Existing bool
}

// junk are files the OS leaves in folders. A folder with nothing else counts as empty.
var junk = []string{".DS_Store", "Thumbs.db"}

// Init scaffolds a team repo at path, syncs b (the manifest records b.Version, the pin) and commits only the
// files it wrote. It returns the repo's absolute path. On failure it removes what it wrote and nothing else,
// so a rerun works.
func Init(path string, b bundle.Bundle, opts Options) (string, error) {
	dest, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dest)
	existed := err == nil
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err // e.g. unreadable or a file: never treat it as absent, or cleanup would delete it
	}
	hasFiles := slices.ContainsFunc(entries, func(e fs.DirEntry) bool {
		return !e.Type().IsRegular() || !slices.Contains(junk, e.Name())
	})
	if hasFiles && !opts.Existing {
		return "", clierr.New("%s exists and has files in it. init would add folkways files beside them.\n"+
			"To do that, run 'folkways init --existing <path>'. It never changes your files.", dest)
	}
	paths, err := writtenPaths(b.FS)
	if err != nil {
		return "", err
	}
	if err := checkRepo(dest); err != nil {
		return "", err
	}
	if err := checkConflicts(dest, paths); err != nil {
		return "", err
	}

	// A signal must not stop init halfway: it cleans up, or finishes when git already has the commit in hand. A
	// running git gets the terminal's Ctrl-C itself and fails.
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer signal.Stop(interrupt)

	if !existed {
		if err := os.MkdirAll(dest, 0o755); err != nil {
			return "", err
		}
		if err := scaffold(dest, b, paths, interrupt); err != nil {
			os.RemoveAll(dest)
			return "", err
		}
		return dest, nil
	}
	undo := planUndo(dest, paths)
	if err := scaffold(dest, b, paths, interrupt); err != nil {
		if left := undo(); len(left) > 0 {
			return "", clierr.New("%v\nThese files from init could not be removed; delete them before a rerun:\n  %s", err, strings.Join(left, "\n  "))
		}
		return "", err
	}
	return dest, nil
}

// writtenPaths are the files init writes, sorted, as slash paths relative to the repo: the templates and the
// files of the first sync.
func writtenPaths(fsys fs.FS) ([]string, error) {
	paths, err := teamsync.Paths(fsys)
	if err != nil {
		return nil, err
	}
	templates, err := files.ListFS(fsys, "templates")
	if err != nil {
		return nil, err
	}
	for _, rel := range templates {
		paths = append(paths, templateTarget(rel))
	}
	slices.Sort(paths)
	return slices.Compact(paths), nil
}

func lexists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// gitPaths are the absolute paths of names in dest's git folder.
func gitPaths(dest string, names ...string) ([]string, error) {
	args := []string{"rev-parse"}
	for _, name := range names {
		args = append(args, "--git-path", name)
	}
	out, err := git.Run(dest, args...)
	if err != nil {
		return nil, err
	}
	paths := strings.Split(out, "\n")
	for i, p := range paths {
		if !filepath.IsAbs(p) {
			paths[i] = filepath.Join(dest, p)
		}
	}
	return paths, nil
}

// head is the commit HEAD points at, "" before the first commit.
func head(dest string) (string, error) {
	out, err := git.Run(dest, "rev-parse", "--quiet", "--verify", "HEAD")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 {
		return "", nil
	}
	return out, err
}

// checkRepo makes sure that git in dest will use dest's own repo. With a broken .git it would act on a repo
// further up, and git's environment variables point it anywhere.
func checkRepo(dest string) error {
	for _, name := range []string{"GIT_DIR", "GIT_COMMON_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY"} {
		if os.Getenv(name) != "" {
			return clierr.New("%s is set, so git could write somewhere other than the repo in %s. Unset it, then rerun.", name, dest)
		}
	}
	if !lexists(filepath.Join(dest, ".git")) {
		return nil
	}
	top, err := git.Run(dest, "rev-parse", "--show-toplevel")
	if err != nil {
		return clierr.New("git can't use the repo in %s, so nothing was changed:\n%s", dest, git.Detail(err))
	}
	a, errA := os.Stat(top)
	b, errB := os.Stat(dest)
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		return clierr.New("%s has a .git, but git uses %s as the repo's folder. Nothing was changed.", dest, top)
	}
	// A commit would end a merge, revert or cherry-pick, and aborting a rebase or bisect would drop it.
	unfinished, err := gitPaths(dest, "rebase-merge", "rebase-apply", "sequencer", "MERGE_HEAD", "CHERRY_PICK_HEAD",
		"REVERT_HEAD", "MERGE_MSG", "SQUASH_MSG", "BISECT_LOG")
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(unfinished, lexists); i >= 0 {
		return clierr.New("git in %s is in the middle of a merge, rebase or similar (%s exists). Finish or abort it, or remove that if nothing is in progress, then rerun. Nothing was changed.",
			dest, unfinished[i])
	}
	return nil
}

// claim is what must be free for init to write path: the folder, for one that holds only framework files (a
// framework skill, .folkways), else the path itself.
func claim(path string) string {
	parts := strings.Split(path, "/")
	switch {
	case parts[0] == ".folkways":
		return parts[0]
	case len(parts) > 3 && parts[0] == ".claude" && parts[1] == "skills":
		return strings.Join(parts[:3], "/")
	}
	return path
}

// parents are the folders above a slash path, topmost first.
func parents(path string) []string {
	var out []string
	for i, r := range path {
		if r == '/' {
			out = append(out, path[:i])
		}
	}
	return out
}

// checkConflicts refuses when something is at a path init writes, or a file or link is where it needs a
// folder. A path that git has but the folder doesn't counts too: committing over it would undo a deletion.
func checkConflicts(dest string, paths []string) error {
	tracked := map[string]bool{}     // files in the index or the last commit
	trackedDirs := map[string]bool{} // the folders above them
	if lexists(filepath.Join(dest, ".git")) {
		lists := [][]string{{"ls-files", "-z"}}
		commit, err := head(dest)
		if err != nil {
			return err
		}
		if commit != "" {
			lists = append(lists, []string{"ls-tree", "-r", "-z", "--name-only", "HEAD"})
		}
		for _, args := range lists {
			out, err := git.Run(dest, args...)
			if err != nil {
				return err
			}
			for _, f := range strings.Split(out, "\x00") {
				tracked[f] = true
				for _, dir := range parents(f) {
					trackedDirs[dir] = true
				}
			}
		}
	}

	const missing = " (not in the folder, but still in git)"
	var conflicts []string
	for _, p := range paths {
		c := claim(p)
		hit := ""
		for _, dir := range parents(c) {
			info, err := os.Lstat(filepath.Join(dest, dir))
			if err == nil && !info.IsDir() {
				hit = dir
				break
			}
			if tracked[dir] {
				hit = dir // a submodule
				if err != nil {
					hit += missing
				}
				break
			}
		}
		if hit == "" {
			if _, err := os.Lstat(filepath.Join(dest, c)); err == nil {
				hit = c
			} else if !errors.Is(err, fs.ErrNotExist) {
				return err
			} else if tracked[c] || trackedDirs[c] {
				hit = c + missing
			}
		}
		if hit != "" {
			conflicts = append(conflicts, hit)
		}
	}
	if len(conflicts) == 0 {
		return nil
	}
	slices.Sort(conflicts)
	return clierr.New("%s already has something where init writes its files:\n  %s\nNothing was changed. Move or rename these, commit that if git tracks them, then rerun.",
		dest, strings.Join(slices.Compact(conflicts), "\n  "))
}

// stages are the staging folders of interrupted syncs in dest.
func stages(dest string) []string {
	entries, _ := os.ReadDir(dest)
	var out []string
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), teamsync.StagePrefix) {
			out = append(out, e.Name())
		}
	}
	return out
}

// planUndo looks at dest, which exists, before init writes to it. The returned function removes what init
// wrote: the files at paths, the folders made for them if they are empty again, a staging folder sync left,
// and .git if there was none. It returns what it could not remove.
func planUndo(dest string, paths []string) func() []string {
	hadGit := lexists(filepath.Join(dest, ".git"))
	hadStages := stages(dest)
	var newDirs []string
	for _, p := range paths {
		for _, dir := range parents(p) {
			if !lexists(filepath.Join(dest, dir)) {
				newDirs = append(newDirs, dir)
			}
		}
	}
	slices.Sort(newDirs)
	newDirs = slices.Compact(newDirs)
	slices.Reverse(newDirs) // a folder sorts before what's in it
	return func() []string {
		var left []string
		for _, p := range paths {
			if err := os.Remove(filepath.Join(dest, p)); err != nil && !errors.Is(err, fs.ErrNotExist) {
				left = append(left, p)
			}
		}
		for _, dir := range newDirs {
			os.Remove(filepath.Join(dest, dir)) // fails, as it should, when something else is in it
		}
		added := slices.DeleteFunc(stages(dest), func(name string) bool { return slices.Contains(hadStages, name) })
		if !hadGit {
			added = append(added, ".git")
		}
		for _, name := range added {
			if err := os.RemoveAll(filepath.Join(dest, name)); err != nil {
				left = append(left, name)
			}
		}
		return left
	}
}

func scaffold(dest string, b bundle.Bundle, paths []string, interrupt <-chan os.Signal) error {
	list, err := files.ListFS(b.FS, "templates")
	if err != nil {
		return err
	}
	for _, rel := range list {
		out := filepath.Join(dest, filepath.FromSlash(templateTarget(rel)))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		if err := files.CopyFS(b.FS, "templates/"+rel, out); err != nil {
			return err
		}
	}

	if !lexists(filepath.Join(dest, ".git")) {
		if _, err := git.Run(dest, "init", "-q", "-b", "main"); err != nil {
			return err
		}
	}
	if _, err := teamsync.Sync(dest, b, teamsync.Options{}); err != nil {
		return err
	}
	select {
	case <-interrupt:
		return clierr.New("interrupted; removed what init created")
	default:
	}
	return commit(dest, "chore(folkways): init at "+b.Version, paths)
}

// commit commits paths and nothing else that is staged or changed. On failure it puts git's index and last
// commit message back as they were.
func commit(dest, message string, paths []string) error {
	changed, err := gitPaths(dest, "index", "COMMIT_EDITMSG")
	if err != nil {
		return err
	}
	var saved []savedFile
	for _, p := range changed {
		f, err := save(p)
		if err != nil {
			return err
		}
		saved = append(saved, f)
	}
	before, err := head(dest)
	if err != nil {
		return err
	}
	// -f: the user's own ignore rules may cover a scaffold path. A failed add can still have staged some paths.
	for _, args := range [][]string{{"add", "-f", "--"}, {"commit", "-q", "-m", message, "--"}} {
		_, err := git.Run(dest, append(args, paths...)...)
		if err == nil {
			continue
		}
		// Git can fail after it made the commit, e.g. on Ctrl-C in a post-commit hook. Then init is done.
		now, headErr := head(dest)
		for i := 0; headErr != nil && i < 5; i++ { // another Ctrl-C may have stopped the check itself
			now, headErr = head(dest)
		}
		if headErr == nil && now != before {
			return nil
		}
		msg := "git " + args[0] + " failed; removed what init created:\n" + reason(err)
		for _, f := range saved {
			if err := f.restore(); err != nil {
				msg += "\nCould not restore " + f.path + ": " + err.Error()
			}
		}
		return clierr.New("%s", msg)
	}
	return nil
}

// reason is git's own message, or how git ended when it printed none: git.Detail would list every path.
func reason(err error) string {
	var ge *git.Error
	if errors.As(err, &ge) && strings.TrimSpace(ge.Stderr) == "" {
		return ge.Err.Error()
	}
	return git.Detail(err)
}

// savedFile is a file's content before init changed it; info is nil when there was no file.
type savedFile struct {
	path    string
	content []byte
	info    fs.FileInfo
}

func save(path string) (savedFile, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return savedFile{path: path}, nil
	}
	if err != nil {
		return savedFile{}, err
	}
	content, err := os.ReadFile(path)
	return savedFile{path, content, info}, err
}

func (f savedFile) restore() error {
	if f.info == nil {
		if err := os.Remove(f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if now, err := os.ReadFile(f.path); err == nil && bytes.Equal(now, f.content) {
		return nil
	}
	// Write a new file beside it and rename, so an interrupted restore can't leave half an index.
	tmp, err := os.CreateTemp(filepath.Dir(f.path), filepath.Base(f.path)+".folkways-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // gone already after the rename
	_, err = tmp.Write(f.content)
	if err := errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), f.info.Mode().Perm()); err != nil {
		return err
	}
	// Git trusts file times older than the index's: a newer index would hide a user's edit made just before.
	if err := os.Chtimes(tmp.Name(), f.info.ModTime(), f.info.ModTime()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f.path)
}
