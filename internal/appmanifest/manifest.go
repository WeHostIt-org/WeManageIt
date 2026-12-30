// Package appmanifest is the app catalog's open, versioned app format
// (docs/APP-CATALOG.md): what a manifest may say, how its Compose file is
// checked and filled in, how a catalog is indexed and signed, and how
// other formats convert to it. It holds no state and reads nothing but
// what it is given, so Core, the command line and a catalog's CI run the
// same checks.
//
// Everything here treats a manifest as untrusted input. Settings that are
// not known are refused, so one Compose adds later is refused until it is
// reviewed, and settings that reach the server beyond the app's own
// containers are reported as risks an administrator has to accept.
package appmanifest

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

// SchemaVersion is the manifest format this Core reads.
const SchemaVersion = 1

// MaxManifest is the largest manifest accepted, in bytes.
const MaxManifest = 256 << 10

// Manifest describes one app.
type Manifest struct {
	SchemaVersion int    `yaml:"schemaVersion" json:"schemaVersion"`
	ID            string `yaml:"id" json:"id"`
	Name          string `yaml:"name" json:"name"`
	// Version is the app's own version; Revision counts changes to this
	// manifest that keep the version.
	Version     string   `yaml:"version" json:"version"`
	Revision    int      `yaml:"revision,omitempty" json:"revision"`
	Summary     string   `yaml:"summary" json:"summary"`
	Description string   `yaml:"description,omitempty" json:"description"`
	Categories  []string `yaml:"categories" json:"categories"`
	// Icon is one of WeManageIt's own icon names, or an https address.
	Icon        string   `yaml:"icon,omitempty" json:"icon"`
	Screenshots []string `yaml:"screenshots,omitempty" json:"screenshots"`
	Links       Links    `yaml:"links,omitempty" json:"links"`
	Licence     string   `yaml:"licence" json:"licence"`
	Maintainer  string   `yaml:"maintainer" json:"maintainer"`
	// Compose is the app's Compose file. ${NAME} stands for a variable or
	// one of the names in Derived; $$ is a plain dollar sign.
	Compose   string     `yaml:"compose" json:"compose"`
	Variables []Variable `yaml:"variables,omitempty" json:"variables"`
	Web       *Web       `yaml:"web,omitempty" json:"web,omitempty"`
	Resources Resources  `yaml:"resources,omitempty" json:"resources"`
	Backup    Backup     `yaml:"backup,omitempty" json:"backup"`
	SSO       *SSO       `yaml:"sso,omitempty" json:"sso,omitempty"`
	Database  *Database  `yaml:"database,omitempty" json:"database,omitempty"`
	Serves    *Serves    `yaml:"serves,omitempty" json:"serves,omitempty"`
	// Requires lists apps of the same catalog that must run on the server
	// first.
	Requires []string `yaml:"requires,omitempty" json:"requires"`
	Upgrade  Upgrade  `yaml:"upgrade,omitempty" json:"upgrade"`
	// Notes are shown after an install, such as how to sign in first.
	Notes string `yaml:"notes,omitempty" json:"notes"`
}

// Links are the app's own pages.
type Links struct {
	Website string `yaml:"website,omitempty" json:"website"`
	Source  string `yaml:"source,omitempty" json:"source"`
	Docs    string `yaml:"docs,omitempty" json:"docs"`
}

// Variable is a setting chosen at install.
type Variable struct {
	Name        string `yaml:"name" json:"name"`
	Label       string `yaml:"label" json:"label"`
	Description string `yaml:"description,omitempty" json:"description"`
	// Type is text, number, boolean, select, port or secret.
	Type     string   `yaml:"type,omitempty" json:"type"`
	Default  string   `yaml:"default,omitempty" json:"default"`
	Required bool     `yaml:"required,omitempty" json:"required"`
	Options  []Option `yaml:"options,omitempty" json:"options"`
	// Generate makes an empty secret at install from this many random
	// bytes, written in hexadecimal.
	Generate int `yaml:"generate,omitempty" json:"generate"`
	// Advanced settings are folded away in the install form.
	Advanced bool `yaml:"advanced,omitempty" json:"advanced"`
}

// Option is a choice of a select variable.
type Option struct {
	Value string `yaml:"value" json:"value"`
	Label string `yaml:"label,omitempty" json:"label"`
}

// Web is where the app answers over HTTP.
type Web struct {
	Service string `yaml:"service" json:"service"`
	// Port is the container port; PortVariable the variable that holds the
	// published one.
	Port         int    `yaml:"port" json:"port"`
	PortVariable string `yaml:"portVariable" json:"portVariable"`
	Path         string `yaml:"path,omitempty" json:"path"`
	// HealthPath answers a 2xx or 3xx without signing in.
	HealthPath string `yaml:"healthPath,omitempty" json:"healthPath"`
}

// Resources are suggestions shown before an install, not limits.
type Resources struct {
	MemoryMB int     `yaml:"memoryMb,omitempty" json:"memoryMb"`
	CPUs     float64 `yaml:"cpus,omitempty" json:"cpus"`
	DiskGB   int     `yaml:"diskGb,omitempty" json:"diskGb"`
}

// Backup names what a backup policy for the app covers.
type Backup struct {
	// Volumes are named volumes of the Compose file.
	Volumes []string `yaml:"volumes,omitempty" json:"volumes"`
	// Dumps write a database dump into one of the service's own volumes
	// before its container is backed up.
	Dumps []Dump `yaml:"dumps,omitempty" json:"dumps"`
}

// Dump runs a command inside a service's container.
type Dump struct {
	Service string   `yaml:"service" json:"service"`
	Command []string `yaml:"command" json:"command"`
	Cleanup []string `yaml:"cleanup,omitempty" json:"cleanup"`
}

// SSO tells an administrator what to register with their identity
// provider, and which variables take its answers.
type SSO struct {
	// Protocol is oidc or saml.
	Protocol     string   `yaml:"protocol" json:"protocol"`
	RedirectURIs []string `yaml:"redirectUris,omitempty" json:"redirectUris"`
	Variables    []string `yaml:"variables,omitempty" json:"variables"`
	Note         string   `yaml:"note,omitempty" json:"note"`
	// Fills names the variables that take the client an identity provider
	// made, when WeManageIt registers the app itself.
	Fills *Fills `yaml:"fills,omitempty" json:"fills,omitempty"`
}

// Fills names variables, each left out when the app has none for it.
type Fills struct {
	// Enabled is a boolean variable that turns single sign-on on.
	Enabled string `yaml:"enabled,omitempty" json:"enabled"`
	Issuer  string `yaml:"issuer,omitempty" json:"issuer"`
	// Discovery takes the address of the provider's configuration, which
	// ends in /.well-known/openid-configuration.
	Discovery    string `yaml:"discovery,omitempty" json:"discovery"`
	ClientID     string `yaml:"clientId" json:"clientId"`
	ClientSecret string `yaml:"clientSecret" json:"clientSecret"`
}

// Upgrade says how an app moves between versions.
type Upgrade struct {
	// MinimumVersion is the oldest installed version that may go straight
	// to this one.
	MinimumVersion string        `yaml:"minimumVersion,omitempty" json:"minimumVersion"`
	Notes          []UpgradeNote `yaml:"notes,omitempty" json:"notes"`
}

// UpgradeNote is what to know when an update passes Version.
type UpgradeNote struct {
	Version  string `yaml:"version" json:"version"`
	Text     string `yaml:"text" json:"text"`
	Breaking bool   `yaml:"breaking,omitempty" json:"breaking"`
}

// Categories are the ones a catalog may use.
var Categories = []string{"files", "photos", "media", "music", "books", "development", "wiki", "security", "documents", "automation", "chat", "website", "home", "reading", "tasks", "food", "bookmarks", "finance", "monitoring", "database", "other"}

// Icons are WeManageIt's own icon names (web/src/modules/appcatalog/icons).
var Icons = []string{"app", "folder", "sync", "image", "film", "music", "headphones", "git", "book", "file", "lock", "scan", "workflow", "message", "globe", "pen", "home", "rss", "utensils", "check", "bookmark", "database"}

// Derived are the names every Compose file may use besides its variables:
// the project name, the address people open and its host.
var Derived = []string{"APP_NAME", "APP_URL", "APP_HOST"}

var (
	idPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,47}$`)
	verPattern  = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+_-]{0,63}$`)
	varPattern  = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)
	varTypes    = []string{"text", "number", "boolean", "select", "port", "secret"}
	secretish   = regexp.MustCompile(`(?i)(password|passwd|secret|token|api_?key|private_?key|salt)$`)
	badVarNames = regexp.MustCompile(`^(DOCKER_|COMPOSE_|LD_|DYLD_|BASH_|GIT_|WMI_)|^(PATH|HOME|ENV|IFS)$`)
)

// Problem is one thing wrong with a manifest.
type Problem struct {
	Field   string `json:"field"`
	Message string `json:"message"`
}

// Problems is everything wrong with a manifest, as one error.
type Problems []Problem

func (p Problems) Error() string {
	out := make([]string, len(p))
	for i, x := range p {
		out[i] = x.Field + ": " + x.Message
	}
	return strings.Join(out, "; ")
}

// Parse reads and validates a manifest. A setting the format does not have
// is an error, not ignored.
func Parse(raw []byte) (*Manifest, error) {
	if len(raw) > MaxManifest {
		return nil, fmt.Errorf("The manifest is larger than %d KiB", MaxManifest>>10)
	}
	if !utf8.Valid(raw) {
		return nil, errors.New("The manifest is not valid UTF-8")
	}
	if err := plainYAML(raw); err != nil {
		return nil, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	dec.KnownFields(true)
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("The manifest is empty")
		}
		return nil, fmt.Errorf("The manifest is not valid: %s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return nil, errors.New("The manifest must be a single YAML document")
	}
	m.normalise()
	if p := m.Validate(); len(p) > 0 {
		return nil, p
	}
	return &m, nil
}

// plainYAML refuses what makes a YAML file read differently to different
// programs, or grow when it is read: anchors and aliases, explicit tags
// (Compose acts on some), keys written twice and needless depth.
func plainYAML(raw []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("Not valid YAML: %s", strings.TrimPrefix(err.Error(), "yaml: "))
	}
	var walk func(n *yaml.Node, depth int) error
	walk = func(n *yaml.Node, depth int) error {
		if n.Kind == yaml.AliasNode || n.Anchor != "" {
			return errors.New("YAML anchors and aliases are not allowed")
		}
		if n.Style&yaml.TaggedStyle != 0 {
			return errors.New("YAML tags are not allowed")
		}
		if depth > 40 {
			return errors.New("The YAML is nested too deeply")
		}
		if n.Kind == yaml.MappingNode {
			seen := map[string]bool{}
			for i := 0; i+1 < len(n.Content); i += 2 {
				k := n.Content[i]
				if k.Kind != yaml.ScalarNode {
					return errors.New("YAML keys are plain text")
				}
				if seen[k.Value] {
					return fmt.Errorf("line %d: %q is set twice", k.Line, k.Value)
				}
				// Compose merges what is under this key into the mapping, where
				// no check would look for it.
				if k.Value == "<<" {
					return fmt.Errorf("line %d: YAML merge keys (<<) are not allowed", k.Line)
				}
				seen[k.Value] = true
			}
		}
		for _, c := range n.Content {
			if err := walk(c, depth+1); err != nil {
				return err
			}
		}
		return nil
	}
	return walk(&doc, 0)
}

// normalise makes lists non-null in JSON and fills in defaults.
func (m *Manifest) normalise() {
	for _, l := range []*[]string{&m.Categories, &m.Screenshots, &m.Requires, &m.Backup.Volumes} {
		if *l == nil {
			*l = []string{}
		}
	}
	if m.Variables == nil {
		m.Variables = []Variable{}
	}
	if m.Revision == 0 {
		m.Revision = 1
	}
	if m.Icon == "" {
		m.Icon = "app"
	}
	for i := range m.Variables {
		v := &m.Variables[i]
		if v.Type == "" {
			v.Type = "text"
		}
		if v.Label == "" {
			v.Label = v.Name
		}
		if v.Options == nil {
			v.Options = []Option{}
		}
		for j := range v.Options {
			if v.Options[j].Label == "" {
				v.Options[j].Label = v.Options[j].Value
			}
		}
	}
	if m.Backup.Dumps == nil {
		m.Backup.Dumps = []Dump{}
	}
	for i := range m.Backup.Dumps {
		if m.Backup.Dumps[i].Cleanup == nil {
			m.Backup.Dumps[i].Cleanup = []string{}
		}
	}
	if m.Upgrade.Notes == nil {
		m.Upgrade.Notes = []UpgradeNote{}
	}
	if m.Web != nil {
		if m.Web.Path == "" {
			m.Web.Path = "/"
		}
		if m.Web.HealthPath == "" {
			m.Web.HealthPath = m.Web.Path
		}
	}
	if m.Database != nil && m.Database.Clients == nil {
		m.Database.Clients = []string{}
	}
	if m.SSO != nil {
		if m.SSO.RedirectURIs == nil {
			m.SSO.RedirectURIs = []string{}
		}
		if m.SSO.Variables == nil {
			m.SSO.Variables = []string{}
		}
	}
}

func text(s string, limit int, lines bool) bool {
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > limit {
		return false
	}
	for _, r := range s {
		if (r < 0x20 && !(lines && (r == '\n' || r == '\t'))) || r == 0x7f || (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) {
			return false
		}
	}
	return true
}

// WebLink checks an address people will open: http or https only, with a
// host and without credentials.
func WebLink(raw string) (*url.URL, error) {
	bad := errors.New("use an http:// or https:// address without a user name or password")
	if raw == "" || len(raw) > 2048 || !text(raw, 2048, false) || strings.ContainsAny(raw, " \"'<>`\\") {
		return nil, bad
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Opaque != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, bad
	}
	return u, nil
}

func (m *Manifest) variable(name string) *Variable {
	for i := range m.Variables {
		if m.Variables[i].Name == name {
			return &m.Variables[i]
		}
	}
	return nil
}

// Validate lists everything wrong with the manifest.
func (m *Manifest) Validate() Problems {
	var out Problems
	bad := func(field, format string, args ...any) {
		out = append(out, Problem{field, fmt.Sprintf(format, args...)})
	}
	if m.SchemaVersion != SchemaVersion {
		bad("schemaVersion", "this WeManageIt reads version %d", SchemaVersion)
		return out
	}
	if !idPattern.MatchString(m.ID) {
		bad("id", "use lower-case letters, digits and dashes, up to 48")
	}
	if strings.TrimSpace(m.Name) == "" || !text(m.Name, 80, false) {
		bad("name", "enter a name of up to 80 characters")
	}
	if !verPattern.MatchString(m.Version) {
		bad("version", "enter the app's version, such as 1.4.2")
	}
	if m.Revision < 1 || m.Revision > 100000 {
		bad("revision", "use a whole number from 1")
	}
	if strings.TrimSpace(m.Summary) == "" || !text(m.Summary, 200, false) {
		bad("summary", "say what the app does in up to 200 characters")
	}
	if !text(m.Description, 4000, true) {
		bad("description", "use plain text of up to 4,000 characters")
	}
	if !text(m.Notes, 4000, true) {
		bad("notes", "use plain text of up to 4,000 characters")
	}
	if len(m.Categories) == 0 || len(m.Categories) > 5 {
		bad("categories", "choose one to five")
	}
	for _, c := range m.Categories {
		if !slices.Contains(Categories, c) {
			bad("categories", "%q is not one of %s", c, strings.Join(Categories, ", "))
		}
	}
	if !slices.Contains(Icons, m.Icon) {
		if u, err := WebLink(m.Icon); err != nil || u.Scheme != "https" {
			bad("icon", "use an https address or one of %s", strings.Join(Icons, ", "))
		}
	}
	if len(m.Screenshots) > 8 {
		bad("screenshots", "list at most eight")
	}
	for _, s := range m.Screenshots {
		if u, err := WebLink(s); err != nil || u.Scheme != "https" {
			bad("screenshots", "use https addresses")
		}
	}
	for field, l := range map[string]string{"links.website": m.Links.Website, "links.source": m.Links.Source, "links.docs": m.Links.Docs} {
		if l != "" {
			if _, err := WebLink(l); err != nil {
				bad(field, "%s", err)
			}
		}
	}
	if strings.TrimSpace(m.Licence) == "" || !text(m.Licence, 100, false) {
		bad("licence", "name the app's licence, such as AGPL-3.0")
	}
	if strings.TrimSpace(m.Maintainer) == "" || !text(m.Maintainer, 100, false) {
		bad("maintainer", "name who looks after this manifest")
	}
	m.validateVariables(bad)
	if len(m.Requires) > 10 {
		bad("requires", "list at most ten apps")
	}
	for _, r := range m.Requires {
		if !idPattern.MatchString(r) || r == m.ID {
			bad("requires", "%q is not another app's id", r)
		}
	}
	if m.Resources.MemoryMB < 0 || m.Resources.MemoryMB > 1<<20 || m.Resources.CPUs < 0 || m.Resources.CPUs > 512 || m.Resources.DiskGB < 0 || m.Resources.DiskGB > 1<<20 {
		bad("resources", "use positive amounts")
	}
	if m.Upgrade.MinimumVersion != "" && !verPattern.MatchString(m.Upgrade.MinimumVersion) {
		bad("upgrade.minimumVersion", "enter a version")
	}
	if len(m.Upgrade.Notes) > 50 {
		bad("upgrade.notes", "keep the latest 50")
	}
	for _, n := range m.Upgrade.Notes {
		if !verPattern.MatchString(n.Version) || strings.TrimSpace(n.Text) == "" || !text(n.Text, 1000, true) {
			bad("upgrade.notes", "each note needs a version and up to 1,000 characters of text")
		}
	}
	m.validateCompose(bad)
	return out
}

func (m *Manifest) validateVariables(bad func(string, string, ...any)) {
	if len(m.Variables) > 60 {
		bad("variables", "list at most 60")
	}
	seen := map[string]bool{}
	for _, v := range m.Variables {
		field := "variables." + v.Name
		switch {
		case !varPattern.MatchString(v.Name):
			bad("variables", "%q: use upper-case letters, digits and underscores", v.Name)
		case seen[v.Name]:
			bad(field, "is listed twice")
		case slices.Contains(Derived, v.Name) || badVarNames.MatchString(v.Name):
			bad(field, "this name is reserved")
		}
		seen[v.Name] = true
		if !text(v.Label, 100, false) || !text(v.Description, 500, false) || !text(v.Default, 1000, false) {
			bad(field, "its label, description or default is too long or holds control characters")
		}
		if !slices.Contains(varTypes, v.Type) {
			bad(field, "its type is one of %s", strings.Join(varTypes, ", "))
			continue
		}
		if (v.Type == "select") != (len(v.Options) > 0) || len(v.Options) > 100 {
			bad(field, "options belong to a select, which needs 1 to 100")
		}
		for _, o := range v.Options {
			if !text(o.Value, 200, false) || !text(o.Label, 200, false) {
				bad(field, "its options are too long")
			}
		}
		if v.Generate != 0 && (v.Type != "secret" || v.Generate < 16 || v.Generate > 64) {
			bad(field, "generate belongs to a secret and takes 16 to 64 bytes")
		}
		if v.Type == "secret" && v.Default != "" {
			bad(field, "a secret has no default: a manifest is public")
		} else if v.Type != "secret" && v.Type != "boolean" && v.Default != "" && secretish.MatchString(v.Name) {
			bad(field, "looks like a secret; give it type secret and no default")
		}
		if v.Default != "" && v.Type != "secret" {
			if err := v.check(v.Default); err != nil {
				bad(field, "its default: %s", err)
			}
		}
	}
}

// check tests an entered value.
func (v Variable) check(s string) error {
	if !text(s, 2000, false) {
		return errors.New("use one line of up to 2,000 characters")
	}
	switch v.Type {
	case "number":
		if _, err := strconv.ParseFloat(s, 64); err != nil {
			return errors.New("enter a number")
		}
	case "boolean":
		if s != "true" && s != "false" {
			return errors.New("choose true or false")
		}
	case "port":
		if n, err := strconv.Atoi(s); err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != s {
			return errors.New("enter a port from 1 to 65535")
		}
	case "select":
		if !slices.ContainsFunc(v.Options, func(o Option) bool { return o.Value == s }) {
			return errors.New("choose one of the options")
		}
	}
	return nil
}

// Digest is a manifest file's SHA-256, in hexadecimal.
func Digest(raw []byte) string {
	h := sha256.Sum256(raw)
	return hex.EncodeToString(h[:])
}

// Compare orders versions: numbers by value, anything else as text, and a
// pre-release (1.2.0-rc1) before its release. A leading v is ignored.
func Compare(a, b string) int {
	split := func(s string) ([]string, string) {
		s = strings.TrimPrefix(strings.TrimPrefix(s, "v"), "V")
		s, _, _ = strings.Cut(s, "+")
		main, pre, _ := strings.Cut(s, "-")
		return strings.Split(main, "."), pre
	}
	part := func(x, y string) int {
		n, e1 := strconv.Atoi(x)
		k, e2 := strconv.Atoi(y)
		switch {
		case e1 == nil && e2 == nil:
			return n - k
		case e1 == nil:
			return 1
		case e2 == nil:
			return -1
		}
		return strings.Compare(x, y)
	}
	am, ap := split(a)
	bm, bp := split(b)
	for i := range max(len(am), len(bm)) {
		x, y := "0", "0"
		if i < len(am) {
			x = am[i]
		}
		if i < len(bm) {
			y = bm[i]
		}
		if d := part(x, y); d != 0 {
			return sign(d)
		}
	}
	switch {
	case ap == bp:
		return 0
	case ap == "":
		return 1
	case bp == "":
		return -1
	}
	return sign(strings.Compare(ap, bp))
}

func sign(n int) int { return max(-1, min(1, n)) }

// Newer reports whether m is a later release than the installed version
// and revision.
func (m *Manifest) Newer(version string, revision int) bool {
	d := Compare(m.Version, version)
	return d > 0 || (d == 0 && m.Revision > revision)
}

// Passed lists the upgrade notes between an installed version and this
// one, oldest first.
func (m *Manifest) Passed(version string) []UpgradeNote {
	out := []UpgradeNote{}
	for _, n := range m.Upgrade.Notes {
		if Compare(n.Version, version) > 0 && Compare(n.Version, m.Version) <= 0 {
			out = append(out, n)
		}
	}
	slices.SortStableFunc(out, func(a, b UpgradeNote) int { return Compare(a.Version, b.Version) })
	return out
}
