package stacks

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"
)

// maxConfinedFiles bounds the Compose files one project may pull in.
const maxConfinedFiles = 64

// confineProjectFiles checks, for a project deployed from its repository's
// files (an archive), that every file Compose reads for it lies inside the
// project directory: the Compose files given with --file, the files they
// include or extend (followed to any depth), and the env and label files
// they name, as well as the --env-file files. Symbolic links are followed
// inside the directory and may not leave it.
//
// An agent with -docker-restricted sets Module.ConfineFiles: the resolved
// configuration (checkResolved) then shows every setting Compose applies,
// and this makes sure none of it came from, or copies in, a host file
// outside the project. A file that cannot be checked here (a remote
// include, a path with variables, a file that cannot be read) is refused.
func confineProjectFiles(project string, args []string) error {
	root, err := os.OpenRoot(project)
	if err != nil {
		return fmt.Errorf("The project directory cannot be checked: %w", err)
	}
	defer root.Close()
	inside := func(p string) (string, error) {
		if !filepath.IsAbs(p) {
			p = filepath.Join(project, p)
		}
		rel, err := filepath.Rel(project, p)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return "", fmt.Errorf("%s is outside the project directory", p)
		}
		return filepath.ToSlash(rel), nil
	}
	var queue, envFiles []string
	var first string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--file", "-f", "--env-file":
			if i+1 >= len(args) {
				return errors.New("Invalid Compose arguments")
			}
			rel, err := inside(args[i+1])
			if err != nil {
				return refusedFile(err)
			}
			if args[i] == "--env-file" {
				envFiles = append(envFiles, rel)
			} else {
				if first == "" {
					first = path.Dir(rel)
				}
				queue = append(queue, rel)
			}
			i++
		}
	}
	if len(queue) == 0 {
		return errors.New("The project has no Compose file to check")
	}
	// A referenced path is relative to the file that names it; env files
	// of services in override files are relative to the project's
	// directory (the first file's), so both are checked.
	ref := func(base, p string) ([]string, error) {
		if p == "" {
			return nil, nil
		}
		if strings.Contains(p, "$") || strings.HasPrefix(p, "~") {
			return nil, refusedFile(fmt.Errorf("%s uses variables or a home directory, so it cannot be checked", p))
		}
		if remoteReference(p) {
			return nil, refusedFile(fmt.Errorf("%s is not in the repository, so it cannot be checked", p))
		}
		if !filepath.IsAbs(p) && path.IsAbs(filepath.ToSlash(p)) {
			return nil, refusedFile(fmt.Errorf("%s is outside the project directory", p))
		}
		if filepath.IsAbs(p) {
			rel, err := inside(p)
			if err != nil {
				return nil, refusedFile(err)
			}
			return []string{rel}, nil
		}
		out := []string{}
		for _, b := range []string{base, first} {
			rel, err := inside(filepath.Join(project, filepath.FromSlash(path.Join(b, filepath.ToSlash(p)))))
			if err != nil {
				return nil, refusedFile(fmt.Errorf("%s is outside the project directory", p))
			}
			out = append(out, rel)
		}
		return out, nil
	}
	seen := map[string]bool{}
	for len(queue) > 0 {
		rel := queue[0]
		queue = queue[1:]
		if seen[rel] {
			continue
		}
		seen[rel] = true
		if len(seen) > maxConfinedFiles {
			return errors.New("The project pulls in too many Compose files to check")
		}
		b, err := readInside(root, rel, true)
		if err != nil {
			return refusedFile(err)
		}
		var doc struct {
			Include  any                       `yaml:"include"`
			Services map[string]map[string]any `yaml:"services"`
		}
		if err := yaml.Unmarshal(b, &doc); err != nil {
			return refusedFile(fmt.Errorf("%s could not be read: %v", rel, err))
		}
		dir := path.Dir(rel)
		follow := func(p string) error {
			refs, err := ref(dir, p)
			if err == nil && len(refs) > 0 {
				queue = append(queue, refs[0])
			}
			return err
		}
		mention := func(p string) error {
			refs, err := ref(dir, p)
			envFiles = append(envFiles, refs...)
			return err
		}
		includes, _ := doc.Include.([]any)
		if doc.Include != nil && includes == nil {
			return refusedFile(fmt.Errorf("%s has an include that cannot be read", rel))
		}
		for _, inc := range includes {
			switch t := inc.(type) {
			case string:
				err = follow(t)
			case map[string]any:
				for _, p := range stringsOf(t["path"]) {
					if err == nil {
						err = follow(p)
					}
				}
				for _, p := range stringsOf(t["env_file"]) {
					if err == nil {
						err = mention(p)
					}
				}
				if d, ok := t["project_directory"].(string); ok && err == nil {
					_, err = ref(dir, d)
				}
			default:
				err = refusedFile(fmt.Errorf("%s has an include that cannot be read", rel))
			}
			if err != nil {
				return err
			}
		}
		for _, svc := range doc.Services {
			if e, ok := svc["extends"].(map[string]any); ok {
				if f, ok := e["file"].(string); ok {
					if err := follow(f); err != nil {
						return err
					}
				}
			}
			for _, key := range []string{"env_file", "label_file"} {
				for _, p := range envPaths(svc[key]) {
					if err := mention(p); err != nil {
						return err
					}
				}
			}
		}
	}
	// Env and label files may be optional; those that exist must be
	// regular files inside the project.
	for _, rel := range envFiles {
		if _, err := readInside(root, rel, false); err != nil {
			return refusedFile(err)
		}
	}
	return nil
}

// readInside reads a regular file inside root, following links only inside
// it. A file that is not required may be missing; it is then only checked,
// not read.
func readInside(root *os.Root, rel string, required bool) ([]byte, error) {
	info, err := root.Stat(rel)
	if errors.Is(err, os.ErrNotExist) && !required {
		return nil, nil
	}
	if err != nil {
		if strings.Contains(err.Error(), "escapes") {
			return nil, fmt.Errorf("%s leads outside the project directory", rel)
		}
		return nil, fmt.Errorf("%s cannot be read: %v", rel, errors.Unwrap(err))
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", rel)
	}
	if !required {
		return nil, nil
	}
	if info.Size() > 4<<20 {
		return nil, fmt.Errorf("%s is too large to check", rel)
	}
	return root.ReadFile(rel)
}

func refusedFile(err error) error {
	return fmt.Errorf("This server (-docker-restricted) runs a project's Compose files only when it can check them: %v", err)
}

// remoteReference reports an include from a Git repository, an OCI
// artifact or a URL rather than a file.
func remoteReference(p string) bool {
	lower := strings.ToLower(p)
	return strings.Contains(lower, "://") || strings.HasPrefix(lower, "git@") || strings.HasPrefix(lower, "github.com/")
}

// stringsOf is a string or a list of strings.
func stringsOf(v any) []string {
	switch t := v.(type) {
	case string:
		return []string{t}
	case []any:
		out := []string{}
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

// envPaths is an env_file or label_file value: a string, a list of
// strings, or a list of {path, required}.
func envPaths(v any) []string {
	out := stringsOf(v)
	if list, ok := v.([]any); ok {
		for _, x := range list {
			if m, ok := x.(map[string]any); ok {
				if p, ok := m["path"].(string); ok {
					out = append(out, p)
				}
			}
		}
	}
	return out
}
