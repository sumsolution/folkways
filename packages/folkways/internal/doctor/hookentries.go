package doctor

import (
	"errors"
	"io/fs"
	"os/exec"
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"

	"github.com/sumsolution/folkways/packages/folkways/internal/settings"
)

// hookEntryFindings reports the folkways hook entries in .claude/settings.json (data) whose command can't run,
// without running any. Only programs given as a path count: a bare `folkways` off PATH is hooks.Warnings' (ADR 0012).
// Entries of unexpected shape, and commands doctor can't read without running them, get no finding.
func hookEntryFindings(team, home string, data []byte) []Finding {
	v, err := settings.Parse(data)
	if err != nil {
		return nil // settingsFindings reports it
	}
	root, _ := v.(*settings.Object)
	events, _ := get(root, "hooks").(*settings.Object)
	if events == nil {
		return nil
	}
	var findings []Finding
	for _, event := range events.Keys {
		groups, _ := get(events, event).([]any)
		for _, g := range groups {
			group, _ := g.(*settings.Object)
			entries, _ := get(group, "hooks").([]any)
			for _, e := range entries {
				entry, _ := e.(*settings.Object)
				command, _ := get(entry, "command").(string)
				program, name, ok := folkwaysHook(command, team, home)
				if !ok {
					continue
				}
				problem := cannotRun(program, team)
				if problem == "" {
					continue
				}
				what := "a folkways hook"
				if name != "" {
					what = "the " + name + " hook"
				}
				fix := "run 'folkways sync'"
				if !settings.IsFrameworkHook(command) { // sync keeps it as the team's own
					fix = "remove the entry, then " + fix
				}
				findings = append(findings, errorf(".claude/settings.json: %s (%s) can't run: %s; %s", what, event, problem, fix))
			}
		}
	}
	return findings
}

func get(o *settings.Object, key string) any {
	if o == nil {
		return nil
	}
	v, _ := o.Get(key)
	return v
}

// folkwaysHook reads the program and hook name from a command that calls folkways: `<path>/folkways hook <name>`
// or `<path>/folkways-hook <name>`, alone or behind the synced guard. ok is false for any other command.
func folkwaysHook(command, team, home string) (program, name string, ok bool) {
	file, err := syntax.NewParser().Parse(strings.NewReader(command), "")
	if err != nil {
		return "", "", false
	}
	// The synced guard is a statement of its own.
	if n := len(file.Stmts); n != 1 && (n != 2 || !strings.HasPrefix(command, settings.FrameworkHookPrefix)) {
		return "", "", false
	}
	call, isCall := file.Stmts[len(file.Stmts)-1].Cmd.(*syntax.CallExpr)
	if !isCall {
		return "", "", false
	}
	// No CmdSubst or ProcSubst, and only these variables: any other makes the word an error, not a guess.
	env := []string{"CLAUDE_PROJECT_DIR=" + team}
	if home != "" {
		env = append(env, "HOME="+home)
	}
	cfg := &expand.Config{Env: expand.ListEnviron(env...), NoUnset: true}
	var words []string
	for _, w := range call.Args[:min(len(call.Args), 3)] {
		s, err := expand.Literal(cfg, w)
		if err != nil {
			break
		}
		words = append(words, s)
	}
	// The shell would expand a glob or brace, and an unresolved ~ isn't a folder in the repo.
	if len(words) == 0 || strings.HasPrefix(words[0], "~") || strings.ContainsAny(words[0], "*?[{") {
		return "", "", false
	}
	args := words[1:]
	switch filepath.Base(words[0]) {
	case "folkways-hook":
	case "folkways":
		if len(args) == 0 || args[0] != "hook" {
			return "", "", false
		}
		args = args[1:]
	default:
		return "", "", false
	}
	if len(args) > 0 {
		name = args[0]
	}
	return words[0], name, true
}

// cannotRun says why the shell can't start program from the team repo, or "" when it can.
func cannotRun(program, team string) string {
	if !strings.Contains(program, "/") {
		return "" // found on PATH, which differs by machine
	}
	path := program
	if !filepath.IsAbs(path) {
		path = filepath.Join(team, path)
	}
	_, err := exec.LookPath(path)
	if err == nil {
		return ""
	}
	shown := path
	if rel, relErr := filepath.Rel(team, path); relErr == nil && filepath.IsLocal(rel) {
		shown = rel
	}
	if errors.Is(err, fs.ErrNotExist) {
		return shown + " doesn't exist"
	}
	return shown + " isn't executable"
}
