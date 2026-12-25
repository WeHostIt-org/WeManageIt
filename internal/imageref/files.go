package imageref

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// File kinds.
const (
	Compose    = "compose"
	Dockerfile = "dockerfile"
	Kubernetes = "kubernetes"
	Helm       = "helm"
)

// Limits on one file: larger or stranger files are reported, not read.
const (
	maxBytes = 256 << 10
	maxDocs  = 200
	maxDepth = 40
	maxNodes = 50000
	maxPins  = 200
)

// Pin is one place a file names an image. Where names it for people and
// stays the same when the version changes: the Compose service, the build
// stage, the workload and container, or the path of a Helm value.
type Pin struct {
	Kind      string `json:"kind"`
	Where     string `json:"where"`
	Reference string `json:"reference"`
	Line      int    `json:"line"`

	// spots are the scalars that make up the reference.
	whole, tag, digest *spot
	name               string
}

// Skipped is an image the bot leaves to a person, with the reason.
type Skipped struct {
	Where  string `json:"where"`
	Text   string `json:"text"`
	Line   int    `json:"line"`
	Reason string `json:"reason"`
}

// spot is a scalar's bytes in the file.
type spot struct {
	start, end int
	// quote is the scalar's quote, or 0 for a plain one; yaml says a plain
	// value must stay a string.
	quote byte
	yaml  bool
}

var (
	composeName    = regexp.MustCompile(`(?i)^(?:docker-)?compose(?:[._-][\w.-]+)?\.ya?ml$|^(?:docker-)?stack(?:[._-][\w.-]+)?\.ya?ml$`)
	dockerfileName = regexp.MustCompile(`(?i)^(?:dockerfile|containerfile)(?:[._-][\w.-]+)?$|^[\w.-]+\.(?:dockerfile|containerfile)$`)
	valuesName     = regexp.MustCompile(`(?i)^values(?:[._-][\w.-]+)?\.ya?ml$|^[\w.-]+[._-]values\.ya?ml$`)
	fromLine       = regexp.MustCompile(`(?i)^[ \t]*FROM[ \t]+((?:--[a-z]+=[^\s]+[ \t]+)*)([^\s#]+)(?:[ \t]+AS[ \t]+([^\s]+))?[ \t]*\r?$`)
)

// Candidate files by name: what is worth reading in a repository. YAML
// files of any name can be Kubernetes manifests or Compose files.
func Interesting(file string) bool {
	base := path.Base(file)
	ext := strings.ToLower(path.Ext(base))
	return dockerfileName.MatchString(base) || ext == ".yaml" || ext == ".yml"
}

// Find lists the images a file pins, and those it names in a way that
// cannot be changed safely. A file that holds none gives neither.
func Find(file, content string) ([]Pin, []Skipped, error) {
	if len(content) > maxBytes {
		return nil, nil, fmt.Errorf("the file is over %d KB", maxBytes>>10)
	}
	if strings.ContainsRune(content, 0) {
		return nil, nil, errors.New("the file is not text")
	}
	base := path.Base(file)
	if dockerfileName.MatchString(base) {
		pins, skipped := findDockerfile(content)
		return pins, skipped, nil
	}
	if strings.Contains(content, "{{") && strings.Contains("/"+path.Dir(file)+"/", "/templates/") {
		return nil, nil, nil // A chart's templates take their images from its values.
	}
	docs, err := documents(content)
	if err != nil {
		if composeName.MatchString(base) || valuesName.MatchString(base) {
			return nil, nil, errors.New("the file does not parse as YAML")
		}
		return nil, nil, nil
	}
	f := &finder{content: content, lines: lineStarts(content)}
	for _, d := range docs {
		if len(d.Content) == 0 {
			continue
		}
		root := d.Content[0]
		services := MappingValue(root, "services")
		switch {
		case MappingValue(root, "apiVersion") != nil && MappingValue(root, "kind") != nil:
			name := ""
			if n := MappingValue(MappingValue(root, "metadata"), "name"); n != nil {
				name = n.Value
			}
			f.kubernetes(root, strings.Trim(MappingValue(root, "kind").Value+"/"+name, "/"), 0)
		case services != nil && services.Kind == yaml.MappingNode && !valuesName.MatchString(base):
			f.compose(services)
		case valuesName.MatchString(base):
			f.helm(root, "", 0)
		}
		if f.nodes > maxNodes || len(f.pins) > maxPins {
			return nil, nil, errors.New("the file names too many images")
		}
	}
	return f.pins, f.skipped, nil
}

func documents(content string) (docs []*yaml.Node, err error) {
	// The decoder can panic on some malformed input.
	defer func() {
		if recover() != nil {
			docs, err = nil, errors.New("invalid YAML")
		}
	}()
	dec := yaml.NewDecoder(strings.NewReader(content))
	for len(docs) < maxDocs {
		var d yaml.Node
		if err := dec.Decode(&d); errors.Is(err, io.EOF) {
			return docs, nil
		} else if err != nil {
			return nil, err
		}
		docs = append(docs, &d)
	}
	return nil, errors.New("too many documents")
}

type finder struct {
	content string
	lines   []int
	nodes   int
	pins    []Pin
	skipped []Skipped
}

func (f *finder) skip(where string, n *yaml.Node, reason string) {
	text := n.Value
	if len(text) > 200 {
		text = text[:200]
	}
	f.skipped = append(f.skipped, Skipped{Where: clean(where), Text: clean(text), Line: n.Line, Reason: reason})
}

// clean keeps a name from a file short and on one line.
func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f || r == '`' {
			return -1
		}
		return r
	}, s)
	if r := []rune(s); len(r) > 200 {
		s = string(r[:200])
	}
	return s
}

// image adds a scalar that holds a whole reference.
func (f *finder) image(kind, where string, n *yaml.Node) {
	switch {
	case n.Kind == yaml.AliasNode || n.Anchor != "":
		f.skip(where, n, "It takes its image from a YAML anchor; change it by hand.")
	case n.Kind != yaml.ScalarNode || strings.TrimSpace(n.Value) == "":
		return
	case strings.Contains(n.Value, "$") || strings.Contains(n.Value, "{{"):
		f.skip(where, n, "It builds its image from variables; change it by hand.")
	case !Valid(n.Value):
		f.skip(where, n, "It is not an image reference WeManageIt can read.")
	default:
		s, err := f.spot(n)
		if err != nil {
			f.skip(where, n, err.Error())
			return
		}
		f.pins = append(f.pins, Pin{Kind: kind, Where: clean(where), Reference: n.Value, Line: n.Line, whole: s})
	}
}

func (f *finder) compose(services *yaml.Node) {
	for i := 0; i+1 < len(services.Content); i += 2 {
		f.nodes++
		if v := MappingValue(services.Content[i+1], "image"); v != nil {
			f.image(Compose, services.Content[i].Value, v)
		}
	}
}

// kubernetes finds container lists at any depth, so every workload kind,
// custom resources that embed a Pod template and Lists are covered.
func (f *finder) kubernetes(n *yaml.Node, where string, depth int) {
	if f.nodes++; depth > maxDepth || f.nodes > maxNodes {
		return
	}
	switch n.Kind {
	case yaml.SequenceNode:
		for _, c := range n.Content {
			at := where
			if MappingValue(c, "apiVersion") != nil && MappingValue(c, "kind") != nil {
				at = MappingValue(c, "kind").Value
				if name := MappingValue(MappingValue(c, "metadata"), "name"); name != nil {
					at += "/" + name.Value
				}
			}
			f.kubernetes(c, at, depth+1)
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, v := n.Content[i].Value, n.Content[i+1]
			if (key == "containers" || key == "initContainers" || key == "ephemeralContainers") && v.Kind == yaml.SequenceNode {
				for _, c := range v.Content {
					if image := MappingValue(c, "image"); image != nil {
						name := ""
						if x := MappingValue(c, "name"); x != nil {
							name = x.Value
						}
						f.image(Kubernetes, where+" "+name, image)
					}
				}
				continue
			}
			f.kubernetes(v, where, depth+1)
		}
	}
}

// helm finds image values: "image: name:tag", or a mapping with
// repository, tag and, where the chart has them, registry and digest.
func (f *finder) helm(n *yaml.Node, where string, depth int) {
	if f.nodes++; depth > maxDepth || f.nodes > maxNodes {
		return
	}
	switch n.Kind {
	case yaml.SequenceNode:
		for i, c := range n.Content {
			f.helm(c, fmt.Sprintf("%s[%d]", where, i), depth+1)
		}
	case yaml.MappingNode:
		repository, tag := MappingValue(n, "repository"), MappingValue(n, "tag")
		if repository != nil && tag != nil && repository.Kind == yaml.ScalarNode {
			f.helmImage(n, where, repository, tag)
			return
		}
		for i := 0; i+1 < len(n.Content); i += 2 {
			key, v := n.Content[i].Value, n.Content[i+1]
			at := strings.TrimPrefix(where+"."+key, ".")
			if key == "image" && v.Kind == yaml.ScalarNode && strings.Contains(v.Value, ":") {
				f.image(Helm, at, v)
				continue
			}
			f.helm(v, at, depth+1)
		}
	}
}

func (f *finder) helmImage(n *yaml.Node, where string, repository, tag *yaml.Node) {
	if where == "" {
		where = "image"
	}
	if tag.Kind != yaml.ScalarNode || tag.Anchor != "" {
		f.skip(where, tag, "It takes its tag from a YAML anchor; change it by hand.")
		return
	}
	if tag.Value == "" || tag.Tag == "!!null" {
		f.skip(where, repository, "It sets no tag, so the chart's own version decides the image.")
		return
	}
	name := repository.Value
	if r := MappingValue(n, "registry"); r != nil && r.Kind == yaml.ScalarNode && r.Value != "" {
		name = r.Value + "/" + name
	}
	ref := name + ":" + tag.Value
	digest := MappingValue(n, "digest")
	if digest != nil && (digest.Kind != yaml.ScalarNode || digest.Value == "" || digest.Tag == "!!null") {
		digest = nil
	}
	if digest != nil && !strings.Contains(tag.Value, "@") {
		ref += "@" + digest.Value
	}
	if !Valid(ref) {
		f.skip(where, tag, "It is not an image reference WeManageIt can read.")
		return
	}
	p := Pin{Kind: Helm, Where: clean(where), Reference: ref, Line: tag.Line, name: name}
	var err error
	if p.tag, err = f.spot(tag); err == nil && digest != nil {
		p.digest, err = f.spot(digest)
	}
	if err != nil {
		f.skip(where, tag, err.Error())
		return
	}
	f.pins = append(f.pins, p)
}

func findDockerfile(content string) ([]Pin, []Skipped) {
	pins, skipped := []Pin{}, []Skipped{}
	stages := map[string]bool{"scratch": true}
	starts := lineStarts(content)
	for i, start := range starts {
		end := len(content)
		if i+1 < len(starts) {
			end = starts[i+1] - 1
		}
		line := content[start:end]
		m := fromLine.FindStringSubmatchIndex(line)
		if m == nil {
			continue
		}
		ref, stage := line[m[4]:m[5]], ""
		if m[6] >= 0 {
			stage = line[m[6]:m[7]]
		}
		where := "stage " + clean(stage)
		if stage == "" {
			where = fmt.Sprintf("stage %d", len(pins)+len(skipped)+1)
		}
		known := stages[strings.ToLower(ref)]
		if stage != "" {
			stages[strings.ToLower(stage)] = true
		}
		switch {
		case known:
		case strings.Contains(ref, "$"):
			skipped = append(skipped, Skipped{where, clean(ref), i + 1, "It builds its image from a build argument; change it by hand."})
		case !Valid(ref):
			skipped = append(skipped, Skipped{where, clean(ref), i + 1, "It is not an image reference WeManageIt can read."})
		default:
			pins = append(pins, Pin{Kind: Dockerfile, Where: where, Reference: ref, Line: i + 1, whole: &spot{start: start + m[4], end: start + m[5]}})
		}
		if len(pins) >= maxPins {
			break
		}
	}
	return pins, skipped
}

func lineStarts(content string) []int {
	out := []int{0}
	for i := 0; i < len(content); i++ {
		if content[i] == '\n' {
			out = append(out, i+1)
		}
	}
	return out
}

// spot finds a scalar's bytes.
func (f *finder) spot(n *yaml.Node) (*spot, error) {
	if n.Line < 1 || n.Line > len(f.lines) {
		return nil, errors.New("Its line was not found; change it by hand.")
	}
	line := f.content[f.lines[n.Line-1]:]
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	runes := []rune(line)
	at := len(string(runes[:min(max(n.Column-1, 0), len(runes))]))
	s := &spot{start: f.lines[n.Line-1] + at, yaml: true}
	rest := line[at:]
	switch n.Style {
	case yaml.DoubleQuotedStyle, yaml.SingleQuotedStyle:
		if rest == "" {
			break
		}
		end := strings.IndexByte(rest[1:], rest[0])
		if end < 0 || rest[1:1+end] != n.Value {
			break
		}
		s.quote = rest[0]
		s.end = s.start + end + 2
		return s, nil
	case 0:
		if strings.HasPrefix(rest, n.Value) {
			after := rest[len(n.Value):]
			// In a flow mapping, a comma or a bracket ends it.
			if after == "" || strings.ContainsAny(after[:1], " \t\r,}]") {
				s.end = s.start + len(n.Value)
				return s, nil
			}
		}
	}
	return nil, errors.New("It is written over several lines or with a type; change it by hand.")
}

// Edit asks for the pin at Where, now From, to become To (the same image
// name with another tag, digest or both).
type Edit struct {
	Where string
	From  string
	To    string
}

// Apply changes pins in place and keeps the rest of the file as it was:
// comments, quoting, order and line endings. Every edit must match a pin
// that still says From, and the result must read back as asked.
func Apply(file, content string, edits []Edit) (string, error) {
	pins, _, err := Find(file, content)
	if err != nil {
		return "", err
	}
	type change struct {
		*spot
		text string
	}
	changes := []change{}
	for _, e := range edits {
		fromName, _, _ := Split(e.From)
		name, tag, digest := Split(e.To)
		if !Valid(e.To) || name != fromName || (tag == "" && digest == "") {
			return "", fmt.Errorf("%s is not another version of %s", clean(e.To), clean(e.From))
		}
		found := false
		for _, p := range pins {
			if p.Where != e.Where || p.Reference != e.From {
				continue
			}
			found = true
			switch {
			case p.whole != nil:
				changes = append(changes, change{p.whole, e.To})
			case p.digest != nil && digest != "":
				changes = append(changes, change{p.tag, tag}, change{p.digest, digest})
			case p.digest != nil:
				return "", fmt.Errorf("%s has a digest of its own, so its new version needs one", e.Where)
			default:
				changes = append(changes, change{p.tag, strings.TrimPrefix(e.To, name+":")})
			}
		}
		if !found {
			return "", fmt.Errorf("%s no longer uses %s", e.Where, e.From)
		}
	}
	sort.Slice(changes, func(a, b int) bool { return changes[a].start > changes[b].start })
	out := []byte(content)
	last := len(out) + 1
	for _, c := range changes {
		if c.end > last {
			if c.start == last {
				continue // The same scalar, asked for twice.
			}
			return "", errors.New("the edits overlap")
		}
		last = c.start
		text := c.text
		switch {
		case c.quote != 0:
			text = string(c.quote) + text + string(c.quote)
		case c.yaml && !plainString(text):
			text = `"` + text + `"`
		}
		out = bytes.Join([][]byte{out[:c.start], []byte(text), out[c.end:]}, nil)
	}
	check, _, err := Find(file, string(out))
	if err != nil {
		return "", fmt.Errorf("the change would break the file: %w", err)
	}
	for _, e := range edits {
		ok := false
		for _, p := range check {
			ok = ok || p.Where == e.Where && p.Reference == e.To
		}
		if !ok {
			return "", errors.New("the change did not give the expected file")
		}
	}
	return string(out), nil
}

// plainString reports whether a plain scalar reads as text: 1.30 would be
// the number 1.3.
func plainString(s string) bool {
	var n yaml.Node
	return yaml.Unmarshal([]byte(s), &n) == nil && len(n.Content) == 1 && n.Content[0].Kind == yaml.ScalarNode && n.Content[0].Tag == "!!str" && n.Content[0].Value == s
}

// MappingValue is a mapping's value for a key, or nil.
func MappingValue(n *yaml.Node, key string) *yaml.Node {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return n.Content[i+1]
		}
	}
	return nil
}
