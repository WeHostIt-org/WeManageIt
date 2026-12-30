package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strings"

	"github.com/BurntSushi/toml"
)

// KomodoFiles reads Komodo resource TOML (resource sync files or the
// export from Settings → Export) into an inventory. Files carry no Git or
// registry tokens, no Docker networks or volumes and no running state:
// connect to the API for those.
func KomodoFiles(files map[string][]byte) (Inventory, error) {
	inv := Inventory{Source: "komodo"}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if err := inv.komodoTOML(name, string(files[name])); err != nil {
			return inv, err
		}
	}
	inv.Sort()
	return inv, nil
}

// KomodoClient reads a Komodo Core through its API with an API key and
// secret (Settings → Profile → API keys; use an administrator's key so
// secrets and accounts are included).
type KomodoClient struct {
	HTTP    *http.Client
	Address string
	Key     string
	Secret  string
}

func (k KomodoClient) read(ctx context.Context, kind string, params, out any) error {
	if params == nil {
		params = map[string]any{}
	}
	body, _ := json.Marshal(map[string]any{"type": kind, "params": params})
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(k.Address, "/")+"/read", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Api-Key", k.Key)
	req.Header.Set("X-Api-Secret", k.Secret)
	res, err := k.HTTP.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return fmt.Errorf("cannot reach Komodo: %w", err)
	}
	defer res.Body.Close()
	if err := redirected("Komodo", res); err != nil {
		return err
	}
	data, err := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != 200 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		if e.Error == "" {
			e.Error = strings.TrimSpace(string(data))
			if len(e.Error) > 300 {
				e.Error = e.Error[:300]
			}
		}
		return fmt.Errorf("Komodo returned %d for %s: %s", res.StatusCode, kind, e.Error)
	}
	return json.Unmarshal(data, out)
}

// Inventory reads everything an import needs.
func (k KomodoClient) Inventory(ctx context.Context) (Inventory, error) {
	u, err := url.Parse(strings.TrimRight(k.Address, "/"))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return Inventory{}, fmt.Errorf("the Komodo address must be an http or https URL")
	}
	var export struct {
		TOML string `json:"toml"`
	}
	if err := k.read(ctx, "ExportAllResourcesToToml", map[string]any{"include_resources": true, "include_variables": true, "include_user_groups": false, "tags": []string{}}, &export); err != nil {
		return Inventory{}, err
	}
	inv := Inventory{Source: "komodo", Address: u.String()}
	if err := inv.komodoTOML("export", export.TOML); err != nil {
		return inv, err
	}
	var info struct {
		Title string `json:"title"`
	}
	if k.read(ctx, "GetCoreInfo", nil, &info) == nil {
		inv.Title = info.Title
	}
	var accounts []struct {
		Domain   string `json:"domain"`
		Username string `json:"username"`
		Token    string `json:"token"`
	}
	if err := k.read(ctx, "ListGitProviderAccounts", nil, &accounts); err != nil {
		inv.note("Git accounts could not be read (%v); add their tokens under Git repositories → Accounts", err)
	}
	for _, a := range accounts {
		inv.gitAccount(a.Domain, a.Username, a.Token)
	}
	var registries []struct {
		Domain   string `json:"domain"`
		Username string `json:"username"`
		Token    string `json:"token"`
	}
	if err := k.read(ctx, "ListImageRegistryAccounts", nil, &registries); err != nil {
		inv.note("Registry accounts could not be read (%v)", err)
	}
	for _, r := range registries {
		inv.Registries = append(inv.Registries, Registry{Name: r.Domain + " · " + r.Username, Provider: RegistryProvider(r.Domain), Address: r.Domain, Username: r.Username, Secret: r.Token})
	}
	var users []struct {
		Username   string `json:"username"`
		Enabled    bool   `json:"enabled"`
		Admin      bool   `json:"admin"`
		SuperAdmin bool   `json:"super_admin"`
		Config     struct {
			Type string `json:"type"`
		} `json:"config"`
	}
	if err := k.read(ctx, "ListUsers", nil, &users); err != nil {
		inv.note("Users could not be read (%v); an administrator's API key is needed", err)
	}
	for _, usr := range users {
		if usr.Config.Type == "Service" {
			continue
		}
		inv.Users = append(inv.Users, User{Username: usr.Username, Admin: usr.Admin || usr.SuperAdmin, Enabled: usr.Enabled})
	}
	// Running state, so containers and stacks that run at the source are
	// started at the destination.
	type listed struct {
		Name string `json:"name"`
		Info struct {
			State string `json:"state"`
		} `json:"info"`
	}
	var deployments, stacks []listed
	if k.read(ctx, "ListDeployments", map[string]any{"query": map[string]any{}}, &deployments) == nil {
		state := map[string]string{}
		for _, d := range deployments {
			state[d.Name] = strings.ToLower(d.Info.State)
		}
		for i, c := range inv.Containers {
			if s, ok := state[c.Name]; ok {
				inv.Containers[i].Running = s == "running"
			}
		}
	}
	if k.read(ctx, "ListStacks", map[string]any{"query": map[string]any{}}, &stacks) == nil {
		state := map[string]string{}
		for _, s := range stacks {
			state[s.Name] = strings.ToLower(s.Info.State)
		}
		for i, s := range inv.Stacks {
			if st, ok := state[s.Name]; ok {
				inv.Stacks[i].Running = st == "running" || st == "unhealthy" || st == "restarting"
			}
		}
	}
	// Networks and volumes outside Compose, per server.
	for _, srv := range inv.Servers {
		projects := map[string]bool{}
		for _, s := range inv.Stacks {
			if s.Server == srv.Name {
				projects[s.Project] = true
			}
		}
		var networks []struct {
			Name        string `json:"name"`
			Driver      string `json:"driver"`
			Internal    bool   `json:"internal"`
			Attachable  bool   `json:"attachable"`
			EnableIPv6  bool   `json:"enable_ipv6"`
			IPAMSubnet  string `json:"ipam_subnet"`
			IPAMGateway string `json:"ipam_gateway"`
		}
		if err := k.read(ctx, "ListNetworks", map[string]any{"server": srv.Name}, &networks); err != nil {
			inv.note("Networks on %s could not be read: %v", srv.Name, err)
		}
		for _, n := range networks {
			if defaultNetwork(n.Name) || composeOwned(n.Name, projects) {
				continue
			}
			inv.Networks = append(inv.Networks, Network{Server: srv.Name, Name: n.Name, Driver: n.Driver, Internal: n.Internal, Attachable: n.Attachable, IPv6: n.EnableIPv6, Subnet: n.IPAMSubnet, Gateway: n.IPAMGateway})
		}
		var volumes []struct {
			Name   string `json:"name"`
			Driver string `json:"driver"`
		}
		if err := k.read(ctx, "ListVolumes", map[string]any{"server": srv.Name}, &volumes); err != nil {
			inv.note("Volumes on %s could not be read: %v", srv.Name, err)
		}
		for _, v := range volumes {
			if anonymousVolume.MatchString(v.Name) || composeOwned(v.Name, projects) {
				continue
			}
			vol := Volume{Server: srv.Name, Name: v.Name, Driver: v.Driver}
			var detail struct {
				Options map[string]string `json:"Options"`
				Labels  map[string]string `json:"Labels"`
			}
			if k.read(ctx, "InspectVolume", map[string]any{"server": srv.Name, "volume": v.Name}, &detail) == nil {
				vol.Options, vol.Labels = detail.Options, detail.Labels
				if detail.Labels["com.docker.compose.project"] != "" {
					continue
				}
			}
			inv.Volumes = append(inv.Volumes, vol)
		}
	}
	inv.Sort()
	return inv, nil
}

func strs(v any) []string {
	out := []string{}
	if list, ok := v.([]any); ok {
		for _, x := range list {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	if list, ok := v.([]string); ok {
		out = append(out, list...)
	}
	return out
}

func boolean(m map[string]any, key string, def bool) bool {
	if b, ok := m[key].(bool); ok {
		return b
	}
	return def
}

func meta(res map[string]any) Meta {
	return Meta{Description: str(res, "description"), Tags: strs(res["tags"])}
}

func tables(v any) []map[string]any {
	switch list := v.(type) {
	case []map[string]any:
		return list
	case []any:
		out := []map[string]any{}
		for _, x := range list {
			if m, ok := x.(map[string]any); ok {
				out = append(out, m)
			}
		}
		return out
	case map[string]any:
		return []map[string]any{list}
	}
	return nil
}

// komodoTOML adds one resource TOML document to the inventory.
func (inv *Inventory) komodoTOML(file, text string) error {
	var doc map[string]any
	if _, err := toml.Decode(text, &doc); err != nil {
		return fmt.Errorf("%s: %w", file, err)
	}
	builders := map[string]string{}
	for _, res := range tables(doc["builder"]) {
		config, _ := res["config"].(map[string]any)
		params, _ := config["params"].(map[string]any)
		if str(config, "type") == "Server" {
			builders[str(res, "name")] = str(params, "server_id")
		} else {
			inv.note("Builder %s builds on %s instances; WeManageIt builds on its own environments", str(res, "name"), str(config, "type"))
		}
	}
	for _, res := range tables(doc["server"]) {
		config, _ := res["config"].(map[string]any)
		inv.Servers = append(inv.Servers, Server{Name: str(res, "name"), Kind: "docker", Connection: "Komodo Periphery at " + str(config, "address"), Meta: meta(res)})
	}
	for _, res := range tables(doc["variable"]) {
		inv.Variables = append(inv.Variables, Variable{Name: str(res, "name"), Value: str(res, "value"), Secret: boolean(res, "is_secret", false), Description: str(res, "description")})
	}
	for _, res := range tables(doc["repo"]) {
		inv.komodoRepo(res)
	}
	for _, res := range tables(doc["stack"]) {
		inv.komodoStack(res)
	}
	for _, res := range tables(doc["deployment"]) {
		inv.komodoDeployment(res)
	}
	for _, res := range tables(doc["build"]) {
		inv.komodoBuild(res, builders)
	}
	for _, res := range tables(doc["action"]) {
		inv.komodoAction(res)
	}
	for _, res := range tables(doc["procedure"]) {
		inv.komodoProcedure(res)
	}
	for _, res := range tables(doc["alerter"]) {
		inv.komodoAlerter(res)
	}
	for kind, label := range map[string]string{"resource_sync": "resource sync", "server_template": "server template", "user_group": "user group", "swarm": "Swarm"} {
		if n := len(tables(doc[kind])); n > 0 {
			inv.note("%d Komodo %s(s) have no WeManageIt equivalent and are not imported", n, label)
		}
	}
	return nil
}

func config(res map[string]any) map[string]any {
	c, _ := res["config"].(map[string]any)
	if c == nil {
		c = map[string]any{}
	}
	return c
}

// komodoGitURL returns the HTTPS URL of a Komodo repo, build or stack.
func (inv *Inventory) komodoGitURL(kind, name string, c map[string]any) string {
	repo := str(c, "repo")
	if repo == "" {
		return ""
	}
	host := str(c, "git_provider")
	if host == "" {
		host = "github.com"
	}
	if !boolean(c, "git_https", true) {
		inv.note("%s %s reads %s over HTTP; WeManageIt fetches over HTTPS only", kind, name, repo)
	}
	return "https://" + host + "/" + strings.TrimSuffix(repo, ".git") + ".git"
}

func (inv *Inventory) komodoRepoRef(kind, name string, c map[string]any) string {
	if linked := str(c, "linked_repo"); linked != "" {
		return linked
	}
	u := inv.komodoGitURL(kind, name, c)
	if u == "" {
		return ""
	}
	host := str(c, "git_provider")
	if host == "" {
		host = "github.com"
	}
	branch := str(c, "branch")
	if branch == "" {
		branch = "main"
	}
	return inv.gitRepo(name, u, branch, strings.ToLower(str(c, "commit")), inv.gitAccount(host, str(c, "git_account"), ""), Meta{})
}

func (inv *Inventory) komodoRepo(res map[string]any) {
	name, c := str(res, "name"), config(res)
	u := inv.komodoGitURL("repo", name, c)
	if u == "" {
		inv.note("Repo %s has no repository and is not imported", name)
		return
	}
	host := str(c, "git_provider")
	if host == "" {
		host = "github.com"
	}
	branch := str(c, "branch")
	if branch == "" {
		branch = "main"
	}
	repo := Repo{Name: name, URL: u, Provider: provider(host), Standalone: true, Account: inv.gitAccount(host, str(c, "git_account"), ""), Branch: branch, Commit: strings.ToLower(str(c, "commit")), Server: str(c, "server"), Meta: meta(res)}
	if repo.Server == "" {
		repo.Server = str(c, "server_id")
	}
	for key, target := range map[string]*string{"on_clone": &repo.OnClone, "on_pull": &repo.OnPull} {
		if hook, _ := c[key].(map[string]any); hook != nil && str(hook, "command") != "" {
			*target = str(hook, "command")
			if p := str(hook, "path"); p != "" && p != "." {
				*target = "cd " + p + " && " + *target
			}
		}
	}
	if str(c, "builder") != "" || str(c, "builder_id") != "" {
		inv.note("Repo %s builds on a Komodo builder; WeManageIt runs its commands on the checkout's server", name)
	}
	inv.Repositories = append(inv.Repositories, repo)
}

func (inv *Inventory) komodoStack(res map[string]any) {
	name, c := str(res, "name"), config(res)
	s := InvStack{Name: name, Server: str(c, "server"), Project: str(c, "project_name"), Running: true, Meta: meta(res)}
	if s.Server == "" {
		s.Server = str(c, "server_id")
	}
	if s.Project == "" {
		s.Project = name
	}
	files := strs(c["file_paths"])
	switch {
	case str(c, "file_contents") != "":
		s.Compose = str(c, "file_contents")
	case str(c, "repo") != "" || str(c, "linked_repo") != "":
		// A Git Stack: every Compose file, run in its run directory.
		s.Repo = inv.komodoRepoRef("stack", name, c)
		if len(files) == 0 {
			files = []string{"compose.yaml"}
		}
		s.RunDirectory = strings.Trim(path.Clean("/"+str(c, "run_directory")), "/")
		s.Files = files
		s.File = path.Join(s.RunDirectory, files[0])
		s.Reclone = boolean(c, "reclone", false)
		if p := str(c, "env_file_path"); p != "" && p != ".env" {
			s.EnvFilePath = p
		}
		switch list := c["additional_env_files"].(type) {
		case []any:
			for _, f := range list {
				switch f := f.(type) {
				case string:
					s.AdditionalEnvFiles = append(s.AdditionalEnvFiles, InvEnvFile{Path: f, Track: true})
				case map[string]any:
					if str(f, "path") != "" {
						s.AdditionalEnvFiles = append(s.AdditionalEnvFiles, InvEnvFile{Path: str(f, "path"), Track: boolean(f, "track", true)})
					}
				}
			}
		}
		s.Webhook = boolean(c, "webhook_enabled", true)
		s.ForceDeploy = boolean(c, "webhook_force_deploy", false)
		if s.Webhook && str(c, "webhook_secret") != "" {
			inv.note("Stack %s has its own webhook secret; set a secret on the Git Stack and update the webhook at the Git provider", name)
		}
		if n := len(tables(c["config_files"])) + len(strs(c["config_files"])); n > 0 {
			inv.note("Stack %s edits %d config file(s) in the UI; edit them in the repository for now", name, n)
		}
	case boolean(c, "files_on_host", false):
		if len(files) == 0 {
			files = []string{"compose.yaml"}
		}
		for _, f := range files {
			s.HostFiles = append(s.HostFiles, path.Join(str(c, "run_directory"), f))
		}
		if len(s.HostFiles) == 0 || !path.IsAbs(s.HostFiles[0]) {
			inv.note("Stack %s reads Compose files on its server from a relative directory (%s); set the absolute host paths after import", name, str(c, "run_directory"))
		}
	default:
		inv.note("Stack %s has no Compose file and is not imported", name)
		return
	}
	if env := strings.TrimSpace(str(c, "environment")); env != "" {
		s.EnvFile = env + "\n"
	}
	s.ExtraArgs = strs(c["extra_args"])
	s.IgnoredServices = strs(c["ignore_services"])
	s.Links = strs(c["links"])
	s.PrePull = boolean(c, "auto_pull", true)
	s.PreBuild = boolean(c, "run_build", false) && s.Compose == ""
	s.Destroy = boolean(c, "destroy_before_deploy", false)
	s.AutoUpdate = boolean(c, "auto_update", false)
	s.FullStack = boolean(c, "auto_update_all_services", false)
	s.SkipServices = strs(c["auto_update_skip_services"])
	if boolean(c, "poll_for_updates", false) && !s.AutoUpdate {
		inv.note("Stack %s checks for image updates; WeManageIt checks every Server's images when image update checks are on", name)
	}
	for key, label := range map[string]string{"pre_deploy": "pre-deploy", "post_deploy": "post-deploy"} {
		if hook, _ := c[key].(map[string]any); hook != nil && strings.TrimSpace(str(hook, "command")) != "" {
			inv.note("Stack %s runs a %s command; it is not imported, so run it from an Action until Stack commands are available", name, label)
		}
	}
	if strings.TrimSpace(str(c, "compose_cmd_wrapper")) != "" {
		inv.note("Stack %s wraps Compose commands (%s); it is not imported, so decrypt or provide its values another way", name, str(c, "compose_cmd_wrapper"))
	}
	if str(c, "registry_account") != "" {
		inv.note("Stack %s logs in to %s as %s; WeManageIt uses each Server's registry credentials, so add them under Registries", name, str(c, "registry_provider"), str(c, "registry_account"))
	}
	if extra := strs(c["build_extra_args"]); len(extra) > 0 {
		inv.note("Stack %s passes %v to docker compose build; they are not imported", name, extra)
	}
	inv.Stacks = append(inv.Stacks, s)
}

func (inv *Inventory) komodoDeployment(res map[string]any) {
	name, c := str(res, "name"), config(res)
	d := Container{Name: name, Server: str(c, "server"), Restart: "unless-stopped", Running: true, Labels: map[string]string{}, Env: []string{}, Command: []string{}, Ports: []ContainerPort{}, Mounts: []ContainerMount{}, Meta: meta(res)}
	if d.Server == "" {
		d.Server = str(c, "server_id")
	}
	switch image := c["image"].(type) {
	case string:
		d.Image = image
	case map[string]any:
		params, _ := image["params"].(map[string]any)
		if str(image, "type") == "Build" {
			d.Build = str(params, "build")
			if d.Build == "" {
				d.Build = str(params, "build_id")
			}
		} else {
			d.Image = str(params, "image")
		}
	}
	if d.Image == "" && d.Build == "" {
		inv.note("Deployment %s has no image and is not imported", name)
		return
	}
	if restart := str(c, "restart"); restart != "" {
		d.Restart = map[string]string{"unless-stopped": "unless-stopped", "always": "always", "on-failure": "on-failure", "no": "no", "NoRestart": "no"}[restart]
	}
	d.Network = str(c, "network")
	if d.Network == "" {
		d.Network = "host"
	}
	if d.Network == "host" {
		inv.note("Deployment %s uses host networking, which WeManageIt containers do not support; it is imported on the default bridge network", name)
		d.Network = ""
	}
	for _, e := range lines(str(c, "environment")) {
		if strings.Contains(e, "=") {
			d.Env = append(d.Env, e)
		}
	}
	for _, spec := range lines(strings.ReplaceAll(str(c, "ports"), ",", "\n")) {
		if p, ok := port(spec); ok {
			if p.Protocol == "" {
				p.Protocol = "tcp"
			}
			if p.Bind == "" {
				p.Bind = "0.0.0.0"
			}
			d.Ports = append(d.Ports, ContainerPort(p))
		} else {
			inv.note("Deployment %s: port %q was not understood and is left out", name, spec)
		}
	}
	for _, spec := range lines(strings.ReplaceAll(str(c, "volumes"), ",", "\n")) {
		if m, ok := mount(spec); ok {
			if m.Type == "" {
				m.Type = "volume"
			}
			d.Mounts = append(d.Mounts, ContainerMount(m))
		} else {
			inv.note("Deployment %s: volume %q was not understood and is left out", name, spec)
		}
	}
	for k, v := range keyValues(str(c, "labels")) {
		d.Labels[k] = v
	}
	if command := strings.TrimSpace(str(c, "command")); command != "" {
		d.Command = strings.Fields(command)
		if strings.ContainsAny(command, `"'\`) {
			inv.note("Deployment %s: its command uses shell quoting; check the imported arguments", name)
		}
	}
	d.Args = strs(c["extra_args"])
	inv.Containers = append(inv.Containers, d)
}

func (inv *Inventory) komodoBuild(res map[string]any, builders map[string]string) {
	name, c := str(res, "name"), config(res)
	b := Build{Name: name, Context: str(c, "build_path"), Dockerfile: str(c, "dockerfile_path"), Image: str(c, "image_name"), Buildx: boolean(c, "use_buildx", false), Meta: meta(res)}
	if b.Context == "" {
		b.Context = "."
	}
	if b.Dockerfile == "" {
		b.Dockerfile = "Dockerfile"
	}
	if b.Image == "" {
		b.Image = name
	}
	builder := str(c, "builder")
	if builder == "" {
		builder = str(c, "builder_id")
	}
	b.Server = builders[builder]
	if b.Server == "" {
		inv.note("Build %s uses the builder %q, which is not a Komodo server; choose its environment after import", name, builder)
	}
	if content := str(c, "dockerfile"); content != "" {
		b.DockerfileContent = content
	} else if str(c, "repo") != "" || str(c, "linked_repo") != "" {
		b.Repo = inv.komodoRepoRef("build", name, c)
	} else {
		inv.note("Build %s builds files on its server, which WeManageIt imports as a host build", name)
	}
	for _, r := range tables(c["image_registry"]) {
		domain := str(r, "domain")
		if domain == "" {
			continue
		}
		image := domain + "/"
		if org := str(r, "organization"); org != "" {
			image += strings.ToLower(org) + "/"
		}
		b.Image, b.Push = image+b.Image, true
		if len(tables(c["image_registry"])) > 1 {
			inv.note("Build %s pushes to several registries; WeManageIt pushes to %s", name, domain)
		}
		break
	}
	b.Tags = []string{}
	if boolean(c, "include_latest_tag", true) {
		b.Tags = append(b.Tags, "latest")
	}
	if boolean(c, "include_version_tags", true) {
		b.Tags = append(b.Tags, "{number}")
	}
	if boolean(c, "include_commit_tag", true) && b.Repo != "" {
		b.Tags = append(b.Tags, "{commit}")
	}
	if tag := str(c, "image_tag"); tag != "" {
		b.Tags = append(b.Tags, tag)
	}
	b.Args = keyValues(str(c, "build_args"))
	b.Labels = keyValues(str(c, "labels"))
	if secrets := keyValues(str(c, "secret_args")); len(secrets) > 0 {
		inv.note("Build %s has secret build arguments; add them to the imported build's secrets", name)
	}
	if pre, _ := c["pre_build"].(map[string]any); pre != nil && str(pre, "command") != "" {
		b.PreBuild = str(pre, "command")
	}
	inv.Builds = append(inv.Builds, b)
}

func (inv *Inventory) komodoAction(res map[string]any) {
	name, c := str(res, "name"), config(res)
	script := str(c, "file_contents")
	if strings.TrimSpace(script) == "" {
		inv.note("Action %s has no script and is not imported", name)
		return
	}
	a := Action{Name: name, Script: "// Imported from Komodo. Komodo's `komodo` client is not available here: WeManageIt\n// Actions call the API through `wmi` (see docs/ACTIONS.md). Review before running.\n" + script, Meta: meta(res)}
	switch format := str(c, "arguments_format"); format {
	case "", "key_value":
		if args := keyValues(str(c, "arguments")); len(args) > 0 {
			a.Arguments = map[string]any{}
			for k, v := range args {
				a.Arguments[k] = v
			}
		}
	case "json":
		_ = json.Unmarshal([]byte(str(c, "arguments")), &a.Arguments)
	default:
		if strings.TrimSpace(str(c, "arguments")) != "" {
			inv.note("Action %s has %s arguments, which are not converted", name, format)
		}
	}
	if s := str(c, "schedule"); s != "" {
		inv.note("Action %s runs on the schedule %q; WeManageIt schedules Procedures, so add the Action's work to a scheduled Procedure", name, s)
	}
	inv.Actions = append(inv.Actions, a)
}

// komodoStep maps a Komodo execution to a WeManageIt Procedure step.
func komodoStep(e map[string]any) (Step, string) {
	kind := str(e, "type")
	params, _ := e["params"].(map[string]any)
	target := func(key string) []string { return []string{str(params, key)} }
	switch kind {
	case "DeployStack", "DeployStackIfChanged", "PullStack":
		return Step{Action: "compose.deploy", Targets: target("stack")}, ""
	case "StartStack", "RestartStack", "UnpauseStack":
		return Step{Action: "compose.start", Targets: target("stack")}, ""
	case "StopStack", "PauseStack":
		return Step{Action: "compose.stop", Targets: target("stack")}, ""
	case "DestroyStack":
		return Step{Action: "compose.down", Targets: target("stack")}, ""
	case "RunBuild":
		return Step{Action: "build.run", Targets: target("build")}, ""
	case "CloneRepo", "PullRepo":
		return Step{Action: "checkout.pull", Targets: target("repo")}, ""
	case "BackupCoreDatabase":
		return Step{Action: "database.backup"}, ""
	case "None":
		return Step{}, ""
	}
	return Step{}, kind
}

func (inv *Inventory) komodoProcedure(res map[string]any) {
	name, c := str(res, "name"), config(res)
	p := Procedure{Name: name, Meta: meta(res)}
	stages := tables(c["stage"])
	if len(stages) == 0 {
		stages = tables(c["stages"])
	}
	for i, st := range stages {
		if !boolean(st, "enabled", true) {
			continue
		}
		stage := Stage{Name: str(st, "name")}
		if stage.Name == "" {
			stage.Name = fmt.Sprintf("Stage %d", i+1)
		}
		executions := tables(st["executions"])
		if len(executions) == 0 {
			executions = tables(st["execution"])
		}
		for _, ex := range executions {
			if !boolean(ex, "enabled", true) {
				continue
			}
			e, _ := ex["execution"].(map[string]any)
			step, unsupported := komodoStep(e)
			if unsupported != "" {
				p.Notes = append(p.Notes, fmt.Sprintf("%s: %s has no WeManageIt equivalent and is left out", stage.Name, unsupported))
				continue
			}
			if step.Action != "" {
				stage.Steps = append(stage.Steps, step)
			}
		}
		if len(stage.Steps) > 0 {
			p.Stages = append(p.Stages, stage)
		}
	}
	if s := strings.TrimSpace(str(c, "schedule")); s != "" {
		fields := strings.Fields(s)
		if str(c, "schedule_format") == "English" || (len(fields) != 5 && len(fields) != 6) {
			p.Notes = append(p.Notes, fmt.Sprintf("its schedule %q is not a cron expression; add a schedule by hand", s))
		} else {
			if len(fields) == 6 {
				fields = fields[1:] // Komodo cron has seconds.
			}
			tz := str(c, "schedule_timezone")
			if tz == "" {
				tz = "UTC"
				p.Notes = append(p.Notes, "its schedule used Komodo Core's local time and now runs in UTC")
			}
			p.Schedule = &Schedule{Expression: strings.Join(fields, " "), Timezone: tz, Enabled: boolean(c, "schedule_enabled", true)}
		}
	}
	inv.Procedures = append(inv.Procedures, p)
}

var komodoAlertTypes = map[string]string{
	"ServerUnreachable": "server_unreachable", "ServerCpu": "server_usage_cpu", "ServerMem": "server_usage_memory", "ServerDisk": "server_usage_disk",
	"ContainerStateChange": "container_state", "StackStateChange": "stack_state",
	"DeploymentImageUpdateAvailable": "image_update", "StackImageUpdateAvailable": "image_update",
}

func komodoRefs(list any) []Ref {
	out := []Ref{}
	for _, t := range tables(list) {
		kind := map[string]string{"Server": "server", "Stack": "stack", "Deployment": "container"}[str(t, "type")]
		if kind != "" {
			out = append(out, Ref{Kind: kind, Name: str(t, "id")})
		}
	}
	return out
}

func (inv *Inventory) komodoAlerter(res map[string]any) {
	name, c := str(res, "name"), config(res)
	endpoint, _ := c["endpoint"].(map[string]any)
	params, _ := endpoint["params"].(map[string]any)
	kind := map[string]string{"Custom": "webhook", "Slack": "slack", "Discord": "discord", "Ntfy": "ntfy"}[str(endpoint, "type")]
	if kind == "" {
		inv.note("Alerter %s sends to %s, which WeManageIt does not support (use Apprise or a webhook); it is not imported", name, str(endpoint, "type"))
		return
	}
	a := Alerter{Name: name, Kind: kind, URL: str(params, "url"), Enabled: boolean(c, "enabled", false), Types: []string{}, Allow: komodoRefs(c["resources"]), Block: komodoRefs(c["except_resources"])}
	seen := map[string]bool{}
	for _, t := range strs(c["alert_types"]) {
		if m := komodoAlertTypes[t]; m != "" && !seen[m] {
			seen[m] = true
			a.Types = append(a.Types, m)
		}
	}
	if len(strs(c["alert_types"])) > 0 && len(a.Types) == 0 {
		inv.note("Alerter %s only sends alert types WeManageIt does not raise; it is imported disabled", name)
		a.Enabled = false
	}
	if len(tables(c["maintenance_windows"])) > 0 {
		inv.note("Alerter %s has maintenance windows, which are not imported", name)
	}
	inv.Alerters = append(inv.Alerters, a)
}
