// Package crowdsecconf holds what the agent and Core both need to manage
// CrowdSec's hub and configuration (CS4) safely: the hub kinds and the
// strict patterns item names must match before they reach cscli, the
// configuration files WeManageIt reads, backs up and restores (fixed
// relative paths only, never a path from a request), secret masking for
// the files it shows, the templates it writes (rendered by a YAML encoder,
// never by string building) and the state hash a reviewed plan is bound
// to.
package crowdsecconf

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// ConfigDir is CrowdSec's configuration directory, on the host or in its
// container.
const ConfigDir = "/etc/crowdsec"

// Hub kinds, as cscli names them.
var Kinds = []string{"collections", "parsers", "scenarios", "postoverflows", "contexts", "appsec-configs", "appsec-rules"}

// ValidKind reports whether kind is a hub kind.
func ValidKind(kind string) bool {
	for _, k := range Kinds {
		if k == kind {
			return true
		}
	}
	return false
}

// itemName is a hub item's name: author/name. Local items (no author) are
// never installed, upgraded or removed through WeManageIt.
var itemName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}/[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)

// ValidItem reports whether name is a hub item's name.
func ValidItem(name string) bool { return itemName.MatchString(name) && !strings.Contains(name, "..") }

// Hub actions.
const (
	Install = "install"
	Upgrade = "upgrade"
	Remove  = "remove"
)

// ValidAction reports whether action is a hub action.
func ValidAction(a string) bool { return a == Install || a == Upgrade || a == Remove }

// HubArgs are the cscli arguments of one hub action, each its own argument
// (never through a shell). force overwrites or removes a tainted item and
// is only passed when a person confirmed that explicitly.
func HubArgs(action, kind, name string, force bool) ([]string, error) {
	if !ValidAction(action) || !ValidKind(kind) || !ValidItem(name) {
		return nil, errors.New("Invalid hub item")
	}
	args := []string{kind, action, name}
	if force && action != Install {
		args = append(args, "--force")
	}
	return args, nil
}

// File classes.
const (
	ClassConfig       = "config"
	ClassProfiles     = "profiles"
	ClassAcquisition  = "acquisition"
	ClassNotification = "notification"
	ClassWhitelist    = "whitelist"
	ClassSimulation   = "simulation"
	ClassContext      = "context"
	ClassCredentials  = "credentials"
)

// fixedFiles are the files directly in the configuration directory that
// WeManageIt reads, keyed by their class.
var fixedFiles = map[string]string{
	"config.yaml":                 ClassConfig,
	"profiles.yaml":               ClassProfiles,
	"acquis.yaml":                 ClassAcquisition,
	"simulation.yaml":             ClassSimulation,
	"console.yaml":                ClassCredentials,
	"local_api_credentials.yaml":  ClassCredentials,
	"online_api_credentials.yaml": ClassCredentials,
}

// Dirs are the directories whose regular YAML files WeManageIt reads, with
// their class. Links (installed hub items) are left out: the hub restores
// them.
var Dirs = map[string]string{
	"acquis.d":                    ClassAcquisition,
	"notifications":               ClassNotification,
	"parsers/s02-enrich":          ClassWhitelist,
	"postoverflows/s01-whitelist": ClassWhitelist,
	"contexts":                    ClassContext,
}

// FixedFiles lists the fixed files in a stable order.
func FixedFiles() []string {
	out := make([]string, 0, len(fixedFiles))
	for k := range fixedFiles {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// DirNames lists Dirs in a stable order.
func DirNames() []string {
	out := make([]string, 0, len(Dirs))
	for k := range Dirs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

var fileName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]{0,120}\.ya?ml$`)

// FileNameOK reports whether name is a plain YAML file name in a managed
// directory.
func FileNameOK(name string) bool {
	return fileName.MatchString(name) && !strings.Contains(name, "..")
}

// Class is the class of a managed relative path, and whether it is one.
// Paths are relative to ConfigDir with forward slashes.
func Class(rel string) (string, bool) {
	if c, ok := fixedFiles[rel]; ok {
		return c, true
	}
	dir, name := path.Split(rel)
	dir = strings.TrimSuffix(dir, "/")
	if c, ok := Dirs[dir]; ok && FileNameOK(name) {
		return c, true
	}
	return "", false
}

// Viewable reports whether a class is shown (masked) to administrators.
// The main configuration and credentials never are.
func Viewable(class string) bool {
	return class != ClassCredentials && class != ClassConfig
}

// Sensitive reports whether a class holds credentials: restores name it
// only, never show it.
func Sensitive(class string) bool { return class == ClassCredentials || class == ClassConfig }

// Mask is what a masked value reads.
const Mask = "********"

var (
	secretKey = regexp.MustCompile(`(?i)(pass|secret|token|apikey|api_key|key$|^key|auth|cookie|credential|bearer|private|dsn|signature|webhook)`)
	urlKey    = regexp.MustCompile(`(?i)^(url|uri|endpoint|address|server|host_url)$`)
	headerKey = regexp.MustCompile(`(?i)^headers?$`)
)

// maxMaskInput bounds a file masked.
const maxMaskInput = 1 << 20

// MaskYAML returns a YAML file with secret values replaced by Mask: values
// of keys that name a secret, every header, and the path and query of
// URLs (keeping scheme and host). It also reports how many values it
// masked. A file that is not YAML is not shown at all.
func MaskYAML(b []byte) (string, int, error) {
	if len(b) > maxMaskInput {
		return "", 0, errors.New("file too large to show")
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	n := 0
	for docs := 0; ; docs++ {
		if docs > 200 {
			return "", 0, errors.New("too many documents")
		}
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", 0, errors.New("not valid YAML")
		}
		n += maskNode(&doc, false, 0)
		if err := enc.Encode(&doc); err != nil {
			return "", 0, errors.New("not valid YAML")
		}
	}
	_ = enc.Close()
	return out.String(), n, nil
}

// maskNode masks below node; secret says a parent key named a secret.
func maskNode(node *yaml.Node, secret bool, depth int) int {
	if depth > 64 {
		node.Kind, node.Value, node.Content, node.Tag = yaml.ScalarNode, Mask, nil, "!!str"
		return 1
	}
	n := 0
	switch node.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, c := range node.Content {
			n += maskNode(c, secret, depth+1)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			k, v := node.Content[i], node.Content[i+1]
			switch {
			case secret || secretKey.MatchString(k.Value) || headerKey.MatchString(k.Value):
				n += maskAll(v)
			case urlKey.MatchString(k.Value) && v.Kind == yaml.ScalarNode:
				if masked := maskURL(v.Value); masked != v.Value {
					v.Value, v.Style = masked, 0
					n++
				}
			default:
				n += maskNode(v, false, depth+1)
			}
		}
	case yaml.AliasNode:
		// Aliases point at nodes already walked.
	case yaml.ScalarNode:
		if secret && node.Value != "" {
			node.Value, node.Tag, node.Style = Mask, "!!str", 0
			n++
		}
	}
	return n
}

// maskAll masks every scalar below node.
func maskAll(node *yaml.Node) int {
	switch node.Kind {
	case yaml.ScalarNode:
		if node.Value == "" {
			return 0
		}
		node.Value, node.Tag, node.Style = Mask, "!!str", 0
		return 1
	case yaml.AliasNode:
		node.Kind, node.Value, node.Alias, node.Tag = yaml.ScalarNode, Mask, nil, "!!str"
		return 1
	}
	n := 0
	for i, c := range node.Content {
		if node.Kind == yaml.MappingNode && i%2 == 0 {
			continue
		}
		n += maskAll(c)
	}
	return n
}

// maskURL keeps a URL's scheme and host and masks the rest.
func maskURL(s string) string {
	u, err := url.Parse(strings.TrimSpace(s))
	if err != nil || u.Host == "" {
		if strings.TrimSpace(s) == "" {
			return s
		}
		return Mask
	}
	if u.User == nil && (u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == "" {
		return s
	}
	return u.Scheme + "://" + u.Host + "/" + Mask
}

// HubState is an installed hub item as the state hash sees it.
type HubState struct {
	Kind, Name, Version string
	Tainted             bool
}

// StateHash binds a plan to what CrowdSec looked like when it was made:
// the installed hub items with their versions and the SHA-256 of every
// managed file. Any change makes a new hash, so a plan made before it no
// longer applies.
func StateHash(hub []HubState, files map[string]string) string {
	lines := make([]string, 0, len(hub)+len(files))
	for _, h := range hub {
		lines = append(lines, fmt.Sprintf("hub\x00%s\x00%s\x00%s\x00%t", h.Kind, h.Name, h.Version, h.Tainted))
	}
	for p, sum := range files {
		lines = append(lines, "file\x00"+p+"\x00"+sum)
	}
	sort.Strings(lines)
	h := sha256.New()
	for _, l := range lines {
		h.Write([]byte(l))
		h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// Sum is a file's SHA-256 in hex.
func Sum(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}
