package gitguard

import (
	"io"
	"os"
	"path/filepath"
	"strings"
)

// maxMessage is how much of a message file is read: only its first line is checked.
const maxMessage = 64 << 10

// readMessage returns the message in the file of `git commit -F <file>` run in cur, read from where git reads it.
// earlier is the literal text of the line before the commit: the hook runs before the line does, so a file named
// there may not hold its final message yet. ok is false for such a file, for stdin and for one that can't be read.
func readMessage(file string, cur cwd, earlier []string) (msg string, ok bool) {
	path := file
	if !filepath.IsAbs(file) {
		if file == "" || file == "-" || !cur.known {
			return "", false
		}
		path = cur.dir + "/" + file // not filepath.Join: after a symlink, `..` is the parent of its target
	}
	if strings.HasPrefix(filepath.Clean(path), "/dev/") {
		return "", false
	}
	for _, text := range earlier {
		if strings.Contains(text, filepath.Base(path)) {
			return "", false
		}
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() { // opening a named pipe would hang
		return "", false
	}
	f, err := os.Open(path)
	if err != nil {
		return "", false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxMessage))
	return string(b), err == nil
}

// dropsComments reports whether git removes `#` lines from the message file: with --cleanup=strip, or by default
// when an editor opens. Otherwise it keeps them. commit.cleanup in git config isn't checked.
func (c commitArgs) dropsComments() bool {
	return c.cleanup == "strip" || c.edit && (c.cleanup == "" || c.cleanup == "default")
}

// withoutComments returns msg without its `#` lines.
func withoutComments(msg string) string {
	var kept []string
	for _, line := range strings.Split(msg, "\n") {
		if !strings.HasPrefix(line, "#") {
			kept = append(kept, line)
		}
	}
	return strings.Join(kept, "\n")
}
