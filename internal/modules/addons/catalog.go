// Package addons is the catalog of Core add-ons: optional services that
// WeManageIt deploys and uses itself, such as VictoriaMetrics for long-term
// metrics or ntfy for phone push. Unlike plugins they do not manage an
// outside product; they extend Core. Each add-on is a checked-in, versioned
// Compose definition with images pinned by digest, installed through the
// template deployment path (governance policies, sealed values, stack
// executions) and watched through its stack's containers.
package addons

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"wemanageit/internal/modules/templates"
)

//go:embed catalog
var catalogFS embed.FS

// Footprint is what an add-on needs from its server.
type Footprint struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
	Disk   string `json:"disk"`
	Note   string `json:"note,omitempty"`
}

// Limits cap every service of an add-on. Memory and CPUs become the
// parameters MEMORY_LIMIT and CPU_LIMIT, so an administrator can change
// them when installing; Pids is fixed.
type Limits struct {
	Memory string `json:"memory"` // such as 512m or 1g
	CPUs   string `json:"cpus"`   // such as 0.5
	Pids   int    `json:"pids"`
}

// Use is one Core feature that consumes an add-on; State is available
// (works today) or planned.
type Use struct {
	Feature string `json:"feature"`
	State   string `json:"state"`
}

// Integration says how Core uses an add-on. State is available (Core uses
// it today), partial (some of it today, more planned), planned (not yet:
// Design describes it) or none (Core does not use it). Design is a path
// in the repository.
type Integration struct {
	State   string `json:"state"`
	Summary string `json:"summary"`
	Design  string `json:"design,omitempty"`
	UsedBy  []Use  `json:"usedBy"`
}

// Addon is one catalog entry.
type Addon struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Category string `json:"category"`
	Summary  string `json:"summary"`
	// Improves is what the add-on improves in WeManageIt.
	Improves string `json:"improves"`
	Upstream string `json:"upstream"`
	Source   string `json:"source"`
	License  string `json:"license"`
	// Version is the upstream version the definition deploys.
	Version string `json:"version"`
	// Heavy add-ons need much memory or a GPU; OptIn ones are not
	// suggested by default.
	Heavy bool `json:"heavy"`
	OptIn bool `json:"optIn"`
	// Privileged add-ons run with host privileges (eBPF); installing one
	// needs a fresh sign-in.
	Privileged bool `json:"privileged,omitempty"`
	// Retired says why an add-on is no longer offered, such as "Built into
	// Core". It cannot be installed again; installations made before keep
	// running, can be changed and uninstalled, and the catalog lists it
	// only while it has some. Its folder stays so they remain manageable.
	Retired   string    `json:"retired,omitempty"`
	Footprint Footprint `json:"footprint"`
	// Limits are applied to every service; nil leaves them unlimited.
	Limits      *Limits     `json:"limits,omitempty"`
	Integration Integration `json:"integration"`
	// Connect says how to point Core (or its users) at an installation.
	Connect []string `json:"connect"`
	Note    string   `json:"note"`
	// Generated names the password parameters Core generates when left
	// empty.
	Generated []string `json:"generated"`
	// Provided names the parameters Core fills in at install, such as a
	// configuration it renders or a token it issues. They are not shown
	// and cannot be entered.
	Provided []string `json:"provided,omitempty"`
	// Lifecycle names the setup Core runs for the add-on after it is
	// installed, such as "openbao"; Managed are the parameters that setup
	// fills, which are not shown or entered.
	Lifecycle  string                `json:"lifecycle,omitempty"`
	Managed    []string              `json:"managed,omitempty"`
	Parameters []templates.Parameter `json:"parameters"`
	// Images are the pinned image references; Definition is the Compose
	// file.
	Images     []string `json:"images"`
	Definition string   `json:"definition"`
	secrets    map[string]int
}

// manifest is an addon.json file.
type manifest struct {
	Addon
	Secrets map[string]int `json:"secrets"`
}

var (
	idRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)
	pinned   = regexp.MustCompile(`^[a-z0-9]+([._/-][a-z0-9]+)*(:[0-9]+)?(/[a-z0-9]+([._-][a-z0-9]+)*)*:[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}@sha256:[a-f0-9]{64}$`)
	memRe    = regexp.MustCompile(`^[1-9][0-9]{0,5}[mg]$`)
	refRe    = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	states   = []string{"available", "partial", "planned", "none"}
	useState = []string{"available", "planned"}
)

// Catalog is the checked-in catalog.
type Catalog struct {
	// Version changes whenever an entry changes.
	Version int     `json:"version"`
	Addons  []Addon `json:"addons"`
}

// Load reads and checks the embedded catalog.
func Load() (Catalog, error) {
	raw, err := catalogFS.ReadFile("catalog/index.json")
	if err != nil {
		return Catalog{}, err
	}
	var index struct {
		Version int      `json:"version"`
		Addons  []string `json:"addons"`
	}
	if err = json.Unmarshal(raw, &index); err != nil {
		return Catalog{}, fmt.Errorf("index: %w", err)
	}
	if index.Version < 1 || len(index.Addons) == 0 {
		return Catalog{}, errors.New("index: a version and add-ons are required")
	}
	dirs, err := catalogFS.ReadDir("catalog")
	if err != nil {
		return Catalog{}, err
	}
	for _, d := range dirs {
		if d.IsDir() && !slices.Contains(index.Addons, d.Name()) {
			return Catalog{}, fmt.Errorf("%s is not listed in the index", d.Name())
		}
	}
	c := Catalog{Version: index.Version, Addons: []Addon{}}
	for _, id := range index.Addons {
		a, err := load(id)
		if err != nil {
			return Catalog{}, fmt.Errorf("%s: %w", id, err)
		}
		if slices.ContainsFunc(c.Addons, func(o Addon) bool { return o.ID == id }) {
			return Catalog{}, fmt.Errorf("%s is listed twice", id)
		}
		c.Addons = append(c.Addons, a)
	}
	return c, nil
}

func load(id string) (Addon, error) {
	raw, err := catalogFS.ReadFile("catalog/" + id + "/addon.json")
	if err != nil {
		return Addon{}, err
	}
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.DisallowUnknownFields()
	var m manifest
	if err = dec.Decode(&m); err != nil {
		return Addon{}, err
	}
	definition, err := catalogFS.ReadFile("catalog/" + id + "/compose.yaml")
	if err != nil {
		return Addon{}, err
	}
	a := m.Addon
	a.Definition, a.secrets = string(definition), m.Secrets
	if a.Limits != nil {
		if a.Definition, err = a.Limits.apply(a.Definition); err != nil {
			return Addon{}, err
		}
		a.Parameters = append(a.Parameters,
			templates.Parameter{Name: "MEMORY_LIMIT", Label: "Memory limit", Description: "Most memory each container may use, such as 512m or 1g.", Default: a.Limits.Memory, Required: true},
			templates.Parameter{Name: "CPU_LIMIT", Label: "CPU limit", Description: "Most CPUs each container may use, such as 0.5.", Type: "number", Default: a.Limits.CPUs, Required: true})
	}
	if a.Connect == nil {
		a.Connect = []string{}
	}
	if a.Integration.UsedBy == nil {
		a.Integration.UsedBy = []Use{}
	}
	if err = a.check(id); err != nil {
		return Addon{}, err
	}
	return a, nil
}

func https(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

// check validates an entry: identity, links, integration, generated
// secrets, the Compose definition and its image pins.
func (a *Addon) check(id string) error {
	switch {
	case a.ID != id || !idRe.MatchString(a.ID):
		return errors.New("the id must match its folder")
	case a.Name == "" || a.Summary == "" || a.Improves == "" || a.Category == "" || a.Version == "" || a.License == "":
		return errors.New("name, summary, improves, category, version and license are required")
	case !https(a.Upstream) || !https(a.Source):
		return errors.New("upstream and source must be https links")
	case a.Footprint.CPU == "" || a.Footprint.Memory == "" || a.Footprint.Disk == "":
		return errors.New("the footprint needs cpu, memory and disk")
	case len(a.Retired) > 40:
		return errors.New("retired is a short reason, 40 characters at most")
	case a.Retired != "" && a.Integration.State != "none":
		return errors.New("a retired add-on is not used by Core: its integration state is none")
	case !slices.Contains(states, a.Integration.State) || a.Integration.Summary == "":
		return fmt.Errorf("integration state must be one of %v, with a summary", states)
	case a.Integration.State == "planned" && len(a.Integration.UsedBy) == 0:
		return errors.New("a planned integration names the features that will use it")
	case a.Integration.Design != "" && (!strings.HasPrefix(a.Integration.Design, "docs/") || !strings.HasSuffix(a.Integration.Design, ".md")):
		return errors.New("design is a docs/*.md path")
	}
	for _, u := range a.Integration.UsedBy {
		if u.Feature == "" || !slices.Contains(useState, u.State) {
			return fmt.Errorf("usedBy %q: state must be available or planned", u.Feature)
		}
	}
	t := a.Template()
	if err := t.Validate(); err != nil {
		return err
	}
	a.Parameters = t.Parameters
	params := map[string]templates.Parameter{}
	for _, p := range a.Parameters {
		params[p.Name] = p
	}
	a.Generated = []string{}
	for name, size := range a.secrets {
		p, ok := params[name]
		switch {
		case !ok || p.Type != "password":
			return fmt.Errorf("secret %s must be a password parameter", name)
		case size < 16 || size > 64:
			return fmt.Errorf("secret %s: generate 16–64 bytes", name)
		case p.Required:
			return fmt.Errorf("secret %s is generated, so it cannot be required", name)
		}
		a.Generated = append(a.Generated, name)
	}
	slices.Sort(a.Generated)
	for _, name := range a.Provided {
		p, ok := params[name]
		switch {
		case !ok:
			return fmt.Errorf("provided %s is not a parameter", name)
		case p.Required || p.Default != "" || slices.Contains(a.Generated, name):
			return fmt.Errorf("provided %s is filled in by Core: no default, not required, not generated", name)
		}
	}
	if a.Lifecycle != "" && a.Lifecycle != "openbao" {
		return fmt.Errorf("unknown lifecycle %s", a.Lifecycle)
	}
	for _, name := range a.Managed {
		if p, ok := params[name]; !ok || p.Type != "password" || p.Required || a.Lifecycle == "" {
			return fmt.Errorf("managed %s must be an optional password parameter of an add-on with a lifecycle", name)
		}
	}
	for _, text := range append(append([]string{a.Note}, a.Connect...), a.Footprint.Note) {
		for _, m := range refRe.FindAllStringSubmatch(text, -1) {
			if p, ok := params[m[1]]; !ok || p.Type == "password" {
				return fmt.Errorf("%q refers to %s, which is not a shown parameter", text, m[1])
			}
		}
	}
	images, err := composeImages(a.Definition)
	if err != nil {
		return err
	}
	for _, img := range images {
		if !pinned.MatchString(img) {
			return fmt.Errorf("image %s must be pinned as name:tag@sha256:digest", img)
		}
	}
	a.Images = images
	return nil
}

// composeImages lists the images of a Compose file's services; every
// service must name one.
func composeImages(definition string) ([]string, error) {
	var doc struct {
		Services map[string]struct {
			Image string `yaml:"image"`
			Build any    `yaml:"build"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(definition), &doc); err != nil {
		return nil, fmt.Errorf("compose.yaml: %w", err)
	}
	if len(doc.Services) == 0 {
		return nil, errors.New("compose.yaml has no services")
	}
	out := []string{}
	for name, s := range doc.Services {
		if s.Image == "" || s.Build != nil {
			return nil, fmt.Errorf("service %s must use a published image", name)
		}
		if !slices.Contains(out, s.Image) {
			out = append(out, s.Image)
		}
	}
	slices.Sort(out)
	return out, nil
}

// check validates limits.
func (l Limits) check() error {
	cpus, err := strconv.ParseFloat(l.CPUs, 64)
	switch {
	case !memRe.MatchString(l.Memory):
		return fmt.Errorf("limits: memory %q must be like 512m or 1g", l.Memory)
	case err != nil || cpus < 0.1 || cpus > 64:
		return fmt.Errorf("limits: cpus %q must be 0.1–64", l.CPUs)
	case l.Pids < 16 || l.Pids > 65536:
		return errors.New("limits: pids must be 16–65536")
	}
	return nil
}

// apply adds the limits to every service of a Compose file. A service
// that sets a limit itself keeps its own.
func (l Limits) apply(definition string) (string, error) {
	if err := l.check(); err != nil {
		return "", err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(definition), &doc); err != nil {
		return "", fmt.Errorf("compose.yaml: %w", err)
	}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return "", errors.New("compose.yaml is not a mapping")
	}
	root := doc.Content[0]
	var services *yaml.Node
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "services" {
			services = root.Content[i+1]
		}
	}
	if services == nil || services.Kind != yaml.MappingNode {
		return "", errors.New("compose.yaml has no services")
	}
	scalar := func(v, tag string) *yaml.Node { return &yaml.Node{Kind: yaml.ScalarNode, Value: v, Tag: tag} }
	for i := 1; i < len(services.Content); i += 2 {
		svc := services.Content[i]
		if svc.Kind != yaml.MappingNode {
			continue
		}
		set := map[string]bool{}
		for j := 0; j+1 < len(svc.Content); j += 2 {
			set[svc.Content[j].Value] = true
		}
		for _, kv := range [][2]*yaml.Node{
			{scalar("mem_limit", "!!str"), scalar("${MEMORY_LIMIT}", "!!str")},
			{scalar("cpus", "!!str"), scalar("${CPU_LIMIT}", "")},
			{scalar("pids_limit", "!!str"), scalar(strconv.Itoa(l.Pids), "!!int")},
		} {
			if !set[kv[0].Value] {
				svc.Content = append(svc.Content, kv[0], kv[1])
			}
		}
	}
	var out strings.Builder
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return "", err
	}
	if err := enc.Close(); err != nil {
		return "", err
	}
	return out.String(), nil
}

// Template is the add-on as a template, for the deployment path.
func (a Addon) Template() templates.Template {
	ps := make([]templates.Parameter, len(a.Parameters))
	copy(ps, a.Parameters)
	return templates.Template{ID: "addon:" + a.ID, Name: a.ID, Title: a.Name, Description: a.Summary, Categories: []string{"add-on"}, Kind: "compose",
		Source: "addon", SourceURL: a.Upstream, Definition: a.Definition, Parameters: ps, Note: a.Note, Version: 1}
}

// display fills ${NAME} references in text with parameter defaults, for
// showing an entry before anything is installed.
func (a Addon) display(text string) string {
	return refRe.ReplaceAllStringFunc(text, func(ref string) string {
		name := refRe.FindStringSubmatch(ref)[1]
		for _, p := range a.Parameters {
			if p.Name == name && p.Type != "password" && p.Default != "" {
				return p.Default
			}
		}
		return "<" + strings.ToLower(strings.ReplaceAll(name, "_", "-")) + ">"
	})
}
