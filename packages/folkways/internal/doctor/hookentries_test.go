package doctor

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const guard = "command -v folkways >/dev/null 2>&1 || exit 0; "

// Shapes the clicontract fixtures (doctor/hook-*) don't cover.
func TestHookEntryFindings(t *testing.T) {
	const gone = "node_modules/.bin/folkways-hook"
	dead := func(what, path, fix string) []Finding {
		return []Finding{{"error", ".claude/settings.json: " + what + " can't run: " + path + "; " + fix}}
	}
	const sync, remove = "run 'folkways sync'", "remove the entry, then run 'folkways sync'"
	for _, c := range []struct {
		name, command string
		want          []Finding
	}{
		{"synced", guard + "folkways hook git-guard", nil},
		{"synced, with a notice", "command -v folkways >/dev/null 2>&1 || { echo 'off'; exit 0; }; folkways hook session-start", nil},
		{"unguarded, on PATH or not: hooks.Warnings covers it", "folkways hook git-guard", nil},
		{"no hook name", gone, dead("a folkways hook (Stop)", gone+" doesn't exist", remove)},
		{"a prefix assignment", "A=1 " + gone + " x", dead("the x hook (Stop)", gone+" doesn't exist", remove)},
		{"behind the guard", guard + gone + " x", dead("the x hook (Stop)", gone+" doesn't exist", sync)},
		{"a path outside the repo", "/nonexistent/folkways hook x", dead("the x hook (Stop)", "/nonexistent/folkways doesn't exist", remove)},
		{"$HOME", `"$HOME"/bin/folkways hook x`, nil}, // exists, below
		{"~", "~/bin/folkways-hook x", dead("the x hook (Stop)", "HOME/bin/folkways-hook doesn't exist", remove)},
		{"a folder", "dir/folkways hook x", dead("the x hook (Stop)", "dir/folkways isn't executable", remove)},
		{"a bare folkways-hook: PATH differs by machine and by entry", "folkways-hook x", nil},
		{"more than one command behind the guard", guard + "cd node_modules; .bin/folkways-hook x", nil},
		{"a variable doctor can't know", `"$CLAUDE_PLUGIN_ROOT"/bin/folkways-hook x`, nil},
		{"a glob", "tools/*/bin/folkways hook x", nil},
		{"a brace expansion", "{tools,}/bin/folkways hook x", nil},
		{"an unknown user's home", "~nosuchuser/bin/folkways hook x", nil},
		{"a command substitution, never run", `"$(touch ran)"/folkways-hook x`, nil},
		{"not valid shell", gone + " 'x", nil},
		{"two statements", "scripts/team.sh; " + gone + " x", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			team, home := t.TempDir(), t.TempDir()
			t.Chdir(team)
			t.Setenv("PATH", home)
			for _, d := range []string{filepath.Join(team, "dir/folkways"), filepath.Join(home, "bin")} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(home, "bin/folkways"), nil, 0o755); err != nil {
				t.Fatal(err)
			}
			json := `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":` + strconv.Quote(c.command) + `}]}]}}`
			for i := range c.want {
				c.want[i].Message = strings.Replace(c.want[i].Message, "HOME", home, 1)
			}
			if got := hookEntryFindings(team, home, []byte(json)); !slices.Equal(got, c.want) {
				t.Errorf("got %v, want %v", got, c.want)
			}
			if exists(filepath.Join(team, "ran")) {
				t.Error("doctor ran a command from the hook entry")
			}
		})
	}
}

func TestHookEntryFindingsOddShapes(t *testing.T) {
	for _, s := range []string{`null`, `[]`, `{}`, `{"hooks":[]}`, `{"hooks":{"Stop":{}}}`, `{"hooks":{"Stop":[1,{"hooks":2},{"hooks":[3,{"command":4}]}]}}`, `{`} {
		if got := hookEntryFindings(t.TempDir(), "", []byte(s)); got != nil {
			t.Errorf("%s: got %v, want none", s, got)
		}
	}
}
