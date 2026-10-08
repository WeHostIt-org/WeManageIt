package migrate

import (
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// Komodo converts Komodo resource TOML (the format of Komodo's resource
// syncs and exports) into a Resource Sync document. servers maps Komodo
// server names to WeManageIt environment names; unmapped servers keep their
// names.
//
// Converted: stacks (inline file contents or files in a Git repository) and
// deployments of images. Reported for manual steps: servers, repos (create
// checkouts), variables, Komodo-built images and everything else.
func Komodo(files map[string][]byte, servers map[string]string) (Result, error) {
	var r Result
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	skipped := map[string]int{}
	for _, file := range names {
		var doc map[string]any
		if _, err := toml.Decode(string(files[file]), &doc); err != nil {
			return r, fmt.Errorf("%s: %w", file, err)
		}
		kinds := make([]string, 0, len(doc))
		for k := range doc {
			kinds = append(kinds, k)
		}
		sort.Strings(kinds)
		for _, kind := range kinds {
			resources, ok := doc[kind].([]map[string]any)
			if !ok {
				r.note("%s: ignored top-level key %q", file, kind)
				continue
			}
			for _, res := range resources {
				name, _ := res["name"].(string)
				config, _ := res["config"].(map[string]any)
				if config == nil {
					config = map[string]any{}
				}
				switch kind {
				case "stack":
					r.komodoStack(name, config, servers)
				case "deployment":
					r.komodoDeployment(name, config, servers)
				case "repo":
					r.komodoRepo(name, config, servers)
				case "server":
					r.note("server %s: install the WeManageIt agent there and enroll it (or connect its Docker engine); resources use the environment %q", name, environment(servers, name))
				case "variable":
					if secret, _ := res["is_secret"].(bool); secret {
						r.note("variable %s is secret: recreate it with `wmi vars set %s` (its value is not copied)", name, name)
					} else {
						r.note("variable %s: recreate it with `wmi vars set %s` if stacks use it", name, name)
					}
				default:
					skipped[kind]++
				}
			}
		}
	}
	kinds := make([]string, 0, len(skipped))
	for k := range skipped {
		kinds = append(kinds, k)
	}
	sort.Strings(kinds)
	for _, k := range kinds {
		r.note("%d %s resource(s) have no Resource Sync equivalent and were skipped", skipped[k], k)
	}
	return r, nil
}

func str(m map[string]any, key string) string { s, _ := m[key].(string); return s }

func (r *Result) komodoServer(kind, name string, config map[string]any, servers map[string]string) (string, bool) {
	server := str(config, "server")
	if server == "" {
		server = str(config, "server_id")
	}
	if server == "" {
		r.note("%s %s has no server and was skipped", kind, name)
		return "", false
	}
	return environment(servers, server), true
}

// komodoGit returns the repository a Komodo stack or repo reads from.
func (r *Result) komodoGit(kind, name string, config map[string]any) (string, bool) {
	repo := str(config, "repo")
	if repo == "" {
		return "", false
	}
	host := str(config, "git_provider")
	if host == "" {
		host = "github.com"
	}
	if https, ok := config["git_https"].(bool); ok && !https {
		r.note("%s %s reads %s over HTTP; WeManageIt only fetches over HTTPS, so its repository uses https://", kind, name, repo)
	}
	branch := str(config, "branch")
	if branch == "" {
		branch = "main"
	}
	url := "https://" + host + "/" + strings.TrimSuffix(repo, ".git") + ".git"
	return r.repository(url, host, branch, strings.ToLower(str(config, "commit")), str(config, "git_account")), true
}

func (r *Result) komodoStack(name string, config map[string]any, servers map[string]string) {
	env, ok := r.komodoServer("stack", name, config, servers)
	if !ok {
		return
	}
	s := Stack{Name: r.name("stack", name), Environment: env}
	if p := str(config, "project_name"); p != "" && p != s.Name {
		s.Project = r.name("Compose project", p)
	}
	if contents := str(config, "file_contents"); contents != "" {
		s.Compose = contents
	} else if repo, ok := r.komodoGit("stack", name, config); ok {
		s.Repository = repo
		files, _ := config["file_paths"].([]any)
		file := "compose.yaml"
		if len(files) > 0 {
			file, _ = files[0].(string)
		}
		if len(files) > 1 {
			r.note("stack %s combines %d Compose files; a Resource Sync stack reads one, so only %s is used. Merge them, or create the stack in the UI with several files", s.Name, len(files), file)
		}
		s.File = path.Clean(path.Join(str(config, "run_directory"), file))
	} else if str(config, "linked_repo") != "" {
		r.note("stack %s uses the linked Komodo repo %q; convert that repo and point the stack at its repository by hand", s.Name, str(config, "linked_repo"))
		return
	} else {
		r.note("stack %s defines its Compose file on the server (files_on_host); copy the file into Git or create the stack in the UI with host files", s.Name)
		return
	}
	if env := str(config, "environment"); strings.TrimSpace(env) != "" {
		r.note("stack %s has environment variables; save them as shared values (`wmi vars set`) or in its .env settings in the UI — they are not part of the Resource Sync", s.Name)
	}
	r.Document.Stacks = append(r.Document.Stacks, s)
}

func (r *Result) komodoDeployment(name string, config map[string]any, servers map[string]string) {
	env, ok := r.komodoServer("deployment", name, config, servers)
	if !ok {
		return
	}
	d := Deployment{Name: r.name("deployment", name), Environment: env}
	if d.Name != name {
		d.Container = name
	}
	switch image := config["image"].(type) {
	case string:
		d.Image = image
	case map[string]any:
		params, _ := image["params"].(map[string]any)
		if t := str(image, "type"); t == "Build" {
			r.note("deployment %s runs an image built by Komodo (%s) and was skipped; push that image to a registry and declare the deployment with its reference", d.Name, str(params, "build"))
			return
		} else {
			d.Image = str(params, "image")
		}
	}
	if d.Image == "" {
		r.note("deployment %s has no image and was skipped", d.Name)
		return
	}
	if restart := str(config, "restart"); restart != "" {
		d.Restart = map[string]string{"unless-stopped": "unless-stopped", "always": "always", "on-failure": "on-failure", "no": "no", "NoRestart": "no"}[restart]
	}
	d.Network = str(config, "network")
	if d.Network == "" {
		d.Network = "host" // Komodo's default network mode.
	}
	for _, e := range lines(str(config, "environment")) {
		if strings.Contains(e, "=") {
			d.Env = append(d.Env, strings.TrimSpace(e))
		}
	}
	for _, spec := range lines(strings.ReplaceAll(str(config, "ports"), ",", "\n")) {
		if p, ok := port(spec); ok {
			d.Ports = append(d.Ports, p)
		} else {
			r.note("deployment %s: port %q was not understood and was left out", d.Name, spec)
		}
	}
	for _, spec := range lines(strings.ReplaceAll(str(config, "volumes"), ",", "\n")) {
		if m, ok := mount(spec); ok {
			d.Mounts = append(d.Mounts, m)
		} else {
			r.note("deployment %s: volume %q was not understood and was left out", d.Name, spec)
		}
	}
	for _, l := range lines(str(config, "labels")) {
		if k, v, ok := strings.Cut(l, "="); ok {
			if d.Labels == nil {
				d.Labels = map[string]string{}
			}
			d.Labels[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	if command := strings.TrimSpace(str(config, "command")); command != "" {
		d.Command = strings.Fields(command)
		if strings.ContainsAny(command, `"'\`) {
			r.note("deployment %s: its command uses shell quoting; check the converted command list", d.Name)
		}
	}
	if extra, _ := config["extra_args"].([]any); len(extra) > 0 {
		r.note("deployment %s: extra Docker arguments %v are not supported and were left out", d.Name, extra)
	}
	r.Document.Deployments = append(r.Document.Deployments, d)
}

func (r *Result) komodoRepo(name string, config map[string]any, servers map[string]string) {
	repo, ok := r.komodoGit("repo", name, config)
	if !ok {
		r.note("repo %s has no repository and was skipped", name)
		return
	}
	server := str(config, "server")
	steps := []string{}
	for _, key := range []string{"on_clone", "on_pull"} {
		if hook, _ := config[key].(map[string]any); hook != nil && str(hook, "command") != "" {
			steps = append(steps, fmt.Sprintf("%s: %s", strings.ReplaceAll(key, "_", "-"), str(hook, "command")))
		}
	}
	msg := fmt.Sprintf("repo %s became repository %s", name, repo)
	if server != "" {
		msg += fmt.Sprintf("; create a checkout of it on %s under Checkouts", environment(servers, server))
	}
	if len(steps) > 0 {
		msg += " with " + strings.Join(steps, "; ")
	}
	r.note("%s", msg)
}
