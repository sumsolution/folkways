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
	path := cur.cd(file)
	if file == "" || file == "-" || !path.known || strings.HasPrefix(path.dir, "/dev/") {
		return "", false
	}
	for _, text := range earlier {
		if strings.Contains(text, filepath.Base(path.dir)) {
			return "", false
		}
	}
	if info, err := os.Stat(path.dir); err != nil || !info.Mode().IsRegular() { // opening a named pipe would hang
		return "", false
	}
	f, err := os.Open(path.dir)
	if err != nil {
		return "", false
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxMessage))
	return string(b), err == nil
}

// dropsComments reports whether git removes `#` lines from the message file of `git commit args...`. By default it
// keeps them, unless an editor opens. commit.cleanup in git config isn't checked.
func dropsComments(args []arg) bool {
	for i, a := range args {
		switch a.val {
		case "-e", "--edit", "--cleanup=strip":
			return true
		case "--cleanup":
			return i+1 < len(args) && args[i+1].val == "strip"
		}
	}
	return false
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
