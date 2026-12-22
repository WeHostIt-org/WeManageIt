package stacks

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"wemanageit/internal/platform"
)

// Detection looks in a Stack's working directory for the scripts a
// project deploys and updates itself with, and suggests them as Stack
// commands. Nothing is enabled: the person chooses. Files are only read,
// never run: some scripts (mailcow's update.sh among them) change things
// before they get to their --help, so non-interactive flags are suggested
// only when the script's own text parses them.

// CommandSuggestion is one suggested Stack command.
type CommandSuggestion struct {
	// Action is deploy, update, pull, stop or down.
	Action  string `json:"action"`
	Command string `json:"command"`
	// File is the file it was found in.
	File string `json:"file"`
	// Note says what was checked, such as the flag the script parses.
	Note string `json:"note,omitempty"`
}

// CommandDetection is what a working directory suggests.
type CommandDetection struct {
	Directory string `json:"directory"`
	// Project names a project recognised by its files, such as mailcow.
	Project     string              `json:"project,omitempty"`
	Suggestions []CommandSuggestion `json:"suggestions"`
	// Error is why the directory could not be read.
	Error string `json:"error,omitempty"`
}

// quietFlags are flags scripts use to run without asking, in order of
// preference.
var quietFlags = []string{"--force", "--yes", "--non-interactive", "--noninteractive", "--assume-yes", "--unattended", "--batch", "-y", "-f"}

// parsesFlag reports whether a shell script's text parses flag as a case
// pattern (--force) or -f|--force)) or a getopts letter.
func parsesFlag(script []byte, flag string) bool {
	q := regexp.QuoteMeta(flag)
	pattern := regexp.MustCompile(`(?m)(^|[\s|(])` + q + `(\|[^)\s]+)*\)`)
	return pattern.Match(script)
}

// readSmall reads a regular file of up to 1 MiB.
func readSmall(p string) ([]byte, bool) {
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, false
	}
	b, err := os.ReadFile(p)
	return b, err == nil
}

// scriptInvocation is how a script in the directory is run: ./name when it
// is executable, otherwise with the interpreter its first line names.
func scriptInvocation(dir, name string, text []byte) string {
	if info, err := os.Stat(filepath.Join(dir, name)); err == nil && info.Mode().Perm()&0o111 != 0 {
		return "./" + name
	}
	first, _, _ := bytes.Cut(text, []byte("\n"))
	if bytes.Contains(first, []byte("bash")) {
		return "bash " + name
	}
	return "sh " + name
}

var makeTarget = regexp.MustCompile(`(?m)^(update|upgrade|deploy)\s*:`)

// DetectCommands reads a working directory the Server allows for scripts
// a project deploys and updates itself with.
func DetectCommands(dir string, allowed []string) CommandDetection {
	d := CommandDetection{Directory: dir, Suggestions: []CommandSuggestion{}}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir || strings.ContainsAny(dir, string([]rune{0, 10, 13})) {
		d.Error = "The working directory is a clean absolute path on the Server"
		return d
	}
	real, err := allowedHostDirectory(dir, allowed)
	if err != nil {
		d.Error = err.Error()
		return d
	}
	add := func(action, command, file, note string) {
		for _, s := range d.Suggestions {
			if s.Action == action {
				return
			}
		}
		d.Suggestions = append(d.Suggestions, CommandSuggestion{Action: action, Command: command, File: file, Note: note})
	}
	script := func(action, name string, preferQuiet bool) {
		text, ok := readSmall(filepath.Join(real, name))
		if !ok {
			return
		}
		command, note := scriptInvocation(real, name, text), ""
		if preferQuiet {
			for _, f := range quietFlags {
				if parsesFlag(text, f) {
					command += " " + f
					note = name + " parses " + f
					break
				}
			}
			if note == "" {
				note = "No non-interactive flag found in " + name + "; it may ask questions, which fail here"
			}
		}
		add(action, command, name, note)
	}
	if _, ok := readSmall(filepath.Join(real, "mailcow.conf")); ok {
		if _, ok := readSmall(filepath.Join(real, "update.sh")); ok {
			d.Project = "mailcow"
		}
	}
	script("update", "update.sh", true)
	script("update", "upgrade.sh", true)
	script("deploy", "deploy.sh", true)
	if d.Project == "" {
		script("deploy", "install.sh", true)
	}
	for _, name := range []string{"Makefile", "makefile", "GNUmakefile"} {
		text, ok := readSmall(filepath.Join(real, name))
		if !ok {
			continue
		}
		for _, m := range makeTarget.FindAllSubmatch(text, -1) {
			target := string(m[1])
			action := map[string]string{"update": "update", "upgrade": "update", "deploy": "deploy"}[target]
			add(action, "make "+target, name, "")
		}
		break
	}
	return d
}

// detectCommands reads a Stack's working directory on its Server: through
// the agent, or here for Core's local engine.
func (m *Module) detectCommands(ctx context.Context, s Stack) (CommandDetection, error) {
	c := s.Configuration
	if c.Source != "host" || c.WorkingDirectory == "" {
		return CommandDetection{}, errors.New("Commands other than Compose need a Stack of host files with a working directory, such as a project taken over in place")
	}
	e, _, err := m.Environments.Get(ctx, s.EnvironmentID)
	if err != nil {
		return CommandDetection{}, errors.New("Environment unavailable")
	}
	switch {
	case strings.HasPrefix(e.Endpoint, "agent://"):
		if m.Environments.AgentStackCommands == nil {
			return CommandDetection{}, errors.New("Agent transport unavailable")
		}
		var d CommandDetection
		err := m.Environments.AgentStackCommands(ctx, strings.TrimPrefix(e.Endpoint, "agent://"), c.WorkingDirectory, &d)
		if d.Suggestions == nil {
			d.Suggestions = []CommandSuggestion{}
		}
		return d, err
	case strings.HasPrefix(e.Endpoint, "unix://"):
		return DetectCommands(c.WorkingDirectory, m.RunDirs(c.WorkingDirectory)), nil
	}
	return CommandDetection{}, errors.New("Commands need the agent or Core's local engine")
}

// commandSuggestions answers GET /api/stacks/{id}/commands: the scripts the
// Stack's working directory suggests as commands. Reading them needs what
// changing commands needs, since it reads files on the Server.
func (m *Module) commandSuggestions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	s, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, "Stack not found")
		return
	}
	if err := mayChangeCommands(r, s.EnvironmentID, s.ID); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	d, err := m.detectCommands(r.Context(), s)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, d)
}
