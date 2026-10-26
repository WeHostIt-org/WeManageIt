package migrate

import (
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"
)

// Inventory is everything read from a Komodo or Portainer instance, in
// WeManageIt's terms, for the in-app import. Names are the source's; the
// importer adjusts them to WeManageIt's rules. Secrets (tokens, passwords,
// secret variable values) are included when the source returns them.
type Inventory struct {
	Source       string       `json:"source"`
	Address      string       `json:"address"`
	Title        string       `json:"title,omitempty"`
	Servers      []Server     `json:"servers"`
	GitAccounts  []GitAccount `json:"gitAccounts"`
	Registries   []Registry   `json:"registries"`
	Variables    []Variable   `json:"variables"`
	Repositories []Repo       `json:"repositories"`
	Stacks       []InvStack   `json:"stacks"`
	Containers   []Container  `json:"containers"`
	Networks     []Network    `json:"networks"`
	Volumes      []Volume     `json:"volumes"`
	Builds       []Build      `json:"builds"`
	Actions      []Action     `json:"actions"`
	Procedures   []Procedure  `json:"procedures"`
	Alerters     []Alerter    `json:"alerters"`
	Users        []User       `json:"users"`
	// Notes describe what the source has that cannot be imported.
	Notes []string `json:"notes"`
}

// Meta is a resource's description and tags.
type Meta struct {
	Description string   `json:"description,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

// Server is a Komodo server or Portainer environment.
type Server struct {
	Name string `json:"name"`
	// Kind is docker, kubernetes or other.
	Kind string `json:"kind"`
	// Connection says how the source reaches it, such as "Komodo Periphery
	// at https://10.0.0.5:8120" or "Portainer agent".
	Connection string `json:"connection"`
	Meta
}

type GitAccount struct {
	Name     string `json:"name"`
	Domain   string `json:"domain"`
	Username string `json:"username"`
	Token    string `json:"token,omitempty"`
}

type Registry struct {
	Name string `json:"name"`
	// Provider is a WeManageIt registry provider.
	Provider string `json:"provider"`
	Address  string `json:"address"`
	Username string `json:"username"`
	Secret   string `json:"secret,omitempty"`
}

type Variable struct {
	Name        string `json:"name"`
	Value       string `json:"value"`
	Secret      bool   `json:"secret"`
	Description string `json:"description,omitempty"`
}

// Repo is a Git repository; Server and the hooks make it a checkout too.
type Repo struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Provider string `json:"provider"`
	Account  string `json:"account,omitempty"`
	Branch   string `json:"branch"`
	Commit   string `json:"commit,omitempty"`
	Server   string `json:"server,omitempty"`
	OnClone  string `json:"onClone,omitempty"`
	OnPull   string `json:"onPull,omitempty"`
	// Standalone repos are their own resource at the source; the others only
	// back stacks or builds.
	Standalone bool `json:"standalone,omitempty"`
	Meta
}

// InvStack is a Compose stack: an inline definition, or a file in Repo.
type InvStack struct {
	Name    string `json:"name"`
	Server  string `json:"server"`
	Project string `json:"project"`
	Compose string `json:"compose,omitempty"`
	Repo    string `json:"repo,omitempty"`
	File    string `json:"file,omitempty"`
	EnvFile string `json:"envFile,omitempty"`
	// HostFiles are Compose files already on the server.
	HostFiles []string `json:"hostFiles,omitempty"`
	Running   bool     `json:"running"`
	// A stack deploying from Repo (a Git Stack): the directory Compose runs
	// in, its Compose files there, and its env files.
	RunDirectory       string       `json:"runDirectory,omitempty"`
	Files              []string     `json:"files,omitempty"`
	Reclone            bool         `json:"reclone,omitempty"`
	EnvFilePath        string       `json:"envFilePath,omitempty"`
	AdditionalEnvFiles []InvEnvFile `json:"additionalEnvFiles,omitempty"`
	// Settings every stack shares.
	Links           []string `json:"links,omitempty"`
	ExtraArgs       []string `json:"extraArgs,omitempty"`
	IgnoredServices []string `json:"ignoredServices,omitempty"`
	PrePull         bool     `json:"prePull,omitempty"`
	PreBuild        bool     `json:"preBuild,omitempty"`
	Destroy         bool     `json:"destroy,omitempty"`
	// Pushes deploy the stack; ForceDeploy deploys an already deployed commit.
	Webhook     bool `json:"webhook,omitempty"`
	ForceDeploy bool `json:"forceDeploy,omitempty"`
	// AutoUpdate redeploys on new images: every service but SkipServices
	// when FullStack, otherwise only those with new images.
	AutoUpdate   bool     `json:"autoUpdate,omitempty"`
	FullStack    bool     `json:"fullStack,omitempty"`
	SkipServices []string `json:"skipServices,omitempty"`
	Meta
}

// InvEnvFile is an env file in a Git Stack's run directory.
type InvEnvFile struct {
	Path  string `json:"path"`
	Track bool   `json:"track"`
}

type ContainerPort struct {
	Host      int    `json:"host"`
	Container int    `json:"container"`
	Protocol  string `json:"protocol"`
	Bind      string `json:"bind"`
}

type ContainerMount struct {
	Type     string `json:"type"`
	Source   string `json:"source"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"readOnly"`
}

// Container is a standalone container: a Komodo deployment or a Portainer
// container outside Compose.
type Container struct {
	Name    string            `json:"name"`
	Server  string            `json:"server"`
	Image   string            `json:"image"`
	Build   string            `json:"build,omitempty"`
	Restart string            `json:"restart"`
	Network string            `json:"network,omitempty"`
	Env     []string          `json:"env"`
	Command []string          `json:"command"`
	Labels  map[string]string `json:"labels"`
	Ports   []ContainerPort   `json:"ports"`
	Mounts  []ContainerMount  `json:"mounts"`
	Args    []string          `json:"args,omitempty"`
	Running bool              `json:"running"`
	Meta
}

type Network struct {
	Server     string            `json:"server"`
	Name       string            `json:"name"`
	Driver     string            `json:"driver"`
	Internal   bool              `json:"internal"`
	Attachable bool              `json:"attachable"`
	IPv6       bool              `json:"ipv6"`
	Subnet     string            `json:"subnet,omitempty"`
	Gateway    string            `json:"gateway,omitempty"`
	Options    map[string]string `json:"options,omitempty"`
	Labels     map[string]string `json:"labels,omitempty"`
}

type Volume struct {
	Server  string            `json:"server"`
	Name    string            `json:"name"`
	Driver  string            `json:"driver"`
	Options map[string]string `json:"options,omitempty"`
	Labels  map[string]string `json:"labels,omitempty"`
}

type Build struct {
	Name              string            `json:"name"`
	Server            string            `json:"server"`
	Repo              string            `json:"repo,omitempty"`
	Context           string            `json:"context"`
	Dockerfile        string            `json:"dockerfile"`
	DockerfileContent string            `json:"dockerfileContent,omitempty"`
	Image             string            `json:"image"`
	Tags              []string          `json:"tags"`
	Push              bool              `json:"push"`
	Args              map[string]string `json:"args,omitempty"`
	Labels            map[string]string `json:"labels,omitempty"`
	PreBuild          string            `json:"preBuild,omitempty"`
	Buildx            bool              `json:"buildx"`
	Meta
}

type Schedule struct {
	Expression string `json:"expression"`
	Timezone   string `json:"timezone"`
	Enabled    bool   `json:"enabled"`
}

type Action struct {
	Name      string         `json:"name"`
	Script    string         `json:"script"`
	Arguments map[string]any `json:"arguments,omitempty"`
	Meta
}

// Step is one Procedure operation: a WeManageIt action (compose.deploy,
// build.run, checkout.pull, database.backup…) on targets named in the
// source (stacks, builds or repos; Core's database has none).
type Step struct {
	Action  string   `json:"action"`
	Targets []string `json:"targets"`
}

type Stage struct {
	Name  string `json:"name"`
	Steps []Step `json:"steps"`
}

type Procedure struct {
	Name     string    `json:"name"`
	Stages   []Stage   `json:"stages"`
	Schedule *Schedule `json:"schedule,omitempty"`
	// Notes list steps that have no WeManageIt equivalent.
	Notes []string `json:"notes,omitempty"`
	Meta
}

// Ref names a resource an Alerter selects or excludes.
type Ref struct {
	// Kind is server, stack or container.
	Kind   string `json:"kind"`
	Name   string `json:"name"`
	Server string `json:"server,omitempty"`
}

type Alerter struct {
	Name string `json:"name"`
	// Kind is a WeManageIt Alerter destination.
	Kind    string   `json:"kind"`
	URL     string   `json:"url"`
	Enabled bool     `json:"enabled"`
	Types   []string `json:"types"`
	Allow   []Ref    `json:"allow"`
	Block   []Ref    `json:"block"`
}

type User struct {
	Username string `json:"username"`
	Admin    bool   `json:"admin"`
	Enabled  bool   `json:"enabled"`
}

func (inv *Inventory) note(format string, args ...any) {
	inv.Notes = append(inv.Notes, fmt.Sprintf(format, args...))
}

// gitRepo adds a repository once per URL, branch and commit and returns its
// name in the inventory.
func (inv *Inventory) gitRepo(name, url, branch, commit, account string, meta Meta) string {
	for _, r := range inv.Repositories {
		if r.URL == url && r.Branch == branch && r.Commit == commit {
			return r.Name
		}
	}
	if name == "" {
		name = strings.TrimSuffix(path.Base(url), ".git")
	}
	base, n := name, name
	for i := 2; inv.repoTaken(n); i++ {
		n = fmt.Sprintf("%s-%d", base, i)
	}
	host := ""
	if _, rest, ok := strings.Cut(url, "://"); ok {
		host, _, _ = strings.Cut(rest, "/")
	}
	inv.Repositories = append(inv.Repositories, Repo{Name: n, URL: url, Provider: provider(host), Account: account, Branch: branch, Commit: commit, Meta: meta})
	return n
}

func (inv *Inventory) repoTaken(name string) bool {
	for _, r := range inv.Repositories {
		if r.Name == name {
			return true
		}
	}
	return false
}

// gitAccount adds an account once per domain and user name and returns its name.
func (inv *Inventory) gitAccount(domain, username, token string) string {
	if username == "" {
		return ""
	}
	for i, a := range inv.GitAccounts {
		if a.Domain == domain && a.Username == username {
			if a.Token == "" && token != "" {
				inv.GitAccounts[i].Token = token
			}
			return a.Name
		}
	}
	name := domain + " · " + username
	inv.GitAccounts = append(inv.GitAccounts, GitAccount{Name: name, Domain: domain, Username: username, Token: token})
	return name
}

// RegistryProvider picks a WeManageIt registry provider for an address.
func RegistryProvider(address string) string {
	a := strings.ToLower(address)
	switch {
	case a == "docker.io" || a == "index.docker.io" || a == "registry-1.docker.io" || a == "registry.hub.docker.com" || a == "hub.docker.com":
		return "dockerhub"
	case a == "ghcr.io":
		return "ghcr"
	case a == "quay.io":
		return "quay"
	case strings.HasSuffix(a, ".azurecr.io"):
		return "azure"
	case strings.HasSuffix(a, "-docker.pkg.dev") || strings.HasSuffix(a, "gcr.io"):
		return "google"
	case regexp.MustCompile(`\.dkr\.ecr\.[a-z0-9-]+\.amazonaws\.com$`).MatchString(a):
		return "ecr"
	case strings.Contains(a, "gitlab"):
		return "gitlab"
	}
	return "custom"
}

// keyValues reads KEY=value lines, as Komodo stores build arguments and
// labels.
func keyValues(s string) map[string]string {
	out := map[string]string{}
	for _, l := range lines(s) {
		if k, v, ok := strings.Cut(l, "="); ok && strings.TrimSpace(k) != "" {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return out
}

// Sort orders the inventory by name for stable plans.
func (inv *Inventory) Sort() {
	sort.Slice(inv.Servers, func(i, j int) bool { return inv.Servers[i].Name < inv.Servers[j].Name })
	sort.Slice(inv.Stacks, func(i, j int) bool { return inv.Stacks[i].Name < inv.Stacks[j].Name })
	sort.Slice(inv.Containers, func(i, j int) bool { return inv.Containers[i].Name < inv.Containers[j].Name })
	sort.Slice(inv.Networks, func(i, j int) bool {
		return inv.Networks[i].Server+inv.Networks[i].Name < inv.Networks[j].Server+inv.Networks[j].Name
	})
	sort.Slice(inv.Volumes, func(i, j int) bool {
		return inv.Volumes[i].Server+inv.Volumes[i].Name < inv.Volumes[j].Server+inv.Volumes[j].Name
	})
	sort.Slice(inv.Builds, func(i, j int) bool { return inv.Builds[i].Name < inv.Builds[j].Name })
	sort.Slice(inv.Procedures, func(i, j int) bool { return inv.Procedures[i].Name < inv.Procedures[j].Name })
	sort.Slice(inv.Users, func(i, j int) bool { return inv.Users[i].Username < inv.Users[j].Username })
}

// composeOwned reports whether a network or volume name belongs to a
// Compose project on its server (project_name or project-name prefixes),
// which the stack's own deploy creates.
func composeOwned(name string, projects map[string]bool) bool {
	for p := range projects {
		if strings.HasPrefix(name, p+"_") || name == p+"_default" {
			return true
		}
	}
	return false
}

// defaultNetwork reports Docker's built-in networks.
func defaultNetwork(name string) bool {
	switch name {
	case "bridge", "host", "none", "ingress", "docker_gwbridge":
		return true
	}
	return false
}

var anonymousVolume = regexp.MustCompile(`^[0-9a-f]{64}$`)
