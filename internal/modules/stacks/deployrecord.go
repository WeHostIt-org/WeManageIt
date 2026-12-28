package stacks

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"gopkg.in/yaml.v3"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

// What a Git Stack's deploy ran, kept for its Info: the commit, who
// deployed it and when, its Compose and env files, and the configuration
// `docker compose config` rendered on the Server just before up. Values
// from the environment, env files and shared values are masked before
// anything is kept; the record is sealed like other Stack settings, and the
// last KeptDeployments of each Stack are kept.

// KeptDeployments is how many deploy records each Stack keeps.
const KeptDeployments = 10

// Masked stands for a hidden value.
const Masked = "••••••"

// configMarker starts the line a deploy uses to hand its rendered config
// back to Core; Core takes such lines out of the output.
const configMarker = "\x1eWMI-DEPLOYED-CONFIG "

// RecordFile is a file as it was deployed.
type RecordFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// DeployRecord is one deploy of a Git Stack.
type DeployRecord struct {
	ID         int64     `json:"id"`
	Commit     string    `json:"commit"`
	Branch     string    `json:"branch"`
	Actor      string    `json:"actor"`
	DeployedAt time.Time `json:"deployedAt"`
	// Files are the Compose files; Env the env files from the repository
	// and the Stack's own environment, keys only.
	Files []RecordFile `json:"files,omitempty"`
	Env   []RecordFile `json:"env,omitempty"`
	// Config is the rendered configuration with values masked; Rendered is
	// false when the Server did not render one.
	Config   string `json:"config,omitempty"`
	Rendered bool   `json:"rendered"`
}

// MaskEnv keeps an env file's keys and comments and masks its values.
func MaskEnv(body string) string {
	lines := strings.Split(body, "\n")
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if key, _, ok := strings.Cut(line, "="); ok {
			lines[i] = key + "=" + Masked
		}
	}
	return strings.Join(lines, "\n")
}

// maskText masks each known value (four characters or longer, longest
// first) wherever it appears.
func maskText(text string, values []string) string {
	sorted := []string{}
	for _, v := range values {
		if len(v) >= 4 {
			sorted = append(sorted, v)
		}
	}
	sort.Slice(sorted, func(i, j int) bool { return len(sorted[i]) > len(sorted[j]) })
	for _, v := range sorted {
		text = strings.ReplaceAll(text, v, Masked)
	}
	return text
}

// maskConfig masks the values of every service's environment in a
// rendered configuration, and known values anywhere, keeping its order.
func maskConfig(raw []byte, values []string) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return "", err
	}
	var walk func(n *yaml.Node, inEnvironment bool)
	walk = func(n *yaml.Node, inEnvironment bool) {
		// Rendered as JSON; kept as block YAML, quoted only where needed.
		n.Style = 0
		switch n.Kind {
		case yaml.DocumentNode, yaml.SequenceNode:
			for _, c := range n.Content {
				if inEnvironment && c.Kind == yaml.ScalarNode {
					// A list environment: KEY=value.
					c.Style = 0
					if key, _, ok := strings.Cut(c.Value, "="); ok {
						c.Value = key + "=" + Masked
					}
					continue
				}
				walk(c, inEnvironment)
			}
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				key, value := n.Content[i], n.Content[i+1]
				key.Style = 0
				// Named without a value: nothing to mask, and Compose does not set it.
				if inEnvironment && value.Tag == "!!null" {
					continue
				}
				if inEnvironment && value.Kind == yaml.ScalarNode {
					value.Value, value.Tag, value.Style = Masked, "!!str", 0
					continue
				}
				walk(value, inEnvironment || key.Value == "environment")
			}
		case yaml.ScalarNode:
			n.Value = maskText(n.Value, values)
		}
	}
	walk(&doc, false)
	var out bytes.Buffer
	e := yaml.NewEncoder(&out)
	e.SetIndent(2)
	if err := e.Encode(&doc); err != nil {
		return "", err
	}
	return out.String(), nil
}

// renderConfig runs `docker compose config` with a deploy's arguments and
// writes the masked result to out on a marker line for Core to keep.
func (m *Module) renderConfig(ctx context.Context, base []string, dir string, env []string, values []string, out io.Writer) {
	command := m.command
	if command == nil {
		command = exec.CommandContext
	}
	// Values in the env files Compose reads are masked too.
	for i := 0; i+1 < len(base); i++ {
		if base[i] == "--env-file" {
			if b, err := os.ReadFile(base[i+1]); err == nil {
				for _, v := range parseEnv(string(b)) {
					values = append(values, v)
				}
			}
		}
	}
	cmd := command(ctx, "docker", append(append([]string{}, base...), "config", "--format", "json")...)
	platform.IsolateCommand(cmd)
	cmd.Dir, cmd.Env, cmd.Stderr = dir, env, io.Discard
	raw, err := cmd.Output()
	if err != nil {
		fmt.Fprintf(out, "Could not render the configuration to keep with this deploy: %v\n", err)
		return
	}
	text, err := maskConfig(raw, values)
	if err != nil {
		fmt.Fprintf(out, "Could not read the rendered configuration: %v\n", err)
		return
	}
	fmt.Fprintf(out, "%s%s\n", configMarker, base64.StdEncoding.EncodeToString([]byte(text)))
}

// configCapture passes output through, keeping a rendered configuration's
// marker line out of it.
type configCapture struct {
	w      io.Writer
	mu     sync.Mutex
	line   []byte
	config string
	found  bool
}

func (c *configCapture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(p)
	for len(p) > 0 {
		// Outside a line that may be the marker, pass bytes straight on.
		if len(c.line) == 0 {
			i := bytes.IndexByte(p, configMarker[0])
			if i < 0 {
				_, err := c.w.Write(p)
				return n, err
			}
			if i > 0 {
				if _, err := c.w.Write(p[:i]); err != nil {
					return n, err
				}
			}
			p = p[i:]
		}
		end := bytes.IndexByte(p, '\n')
		if end < 0 {
			c.line = append(c.line, p...)
			if len(c.line) >= len(configMarker) && !bytes.HasPrefix(c.line, []byte(configMarker)) {
				_, err := c.w.Write(c.line)
				c.line = c.line[:0]
				if err != nil {
					return n, err
				}
			}
			return n, nil
		}
		c.line = append(c.line, p[:end+1]...)
		p = p[end+1:]
		if rest, ok := bytes.CutPrefix(bytes.TrimRight(c.line, "\r\n"), []byte(configMarker)); ok {
			if b, err := base64.StdEncoding.DecodeString(string(rest)); err == nil {
				c.config, c.found = string(b), true
			}
		} else if _, err := c.w.Write(c.line); err != nil {
			return n, err
		}
		c.line = c.line[:0]
	}
	return n, nil
}

// flush passes on what is left of an unfinished line.
func (c *configCapture) flush() {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.line) > 0 {
		_, _ = c.w.Write(c.line)
		c.line = nil
	}
}

// recordDeployment keeps a successful Git Stack deploy's record.
func (m *Module) recordDeployment(ctx context.Context, in execution, checkout *GitCheckout, capture *configCapture) {
	if inAgent || m.DB == nil || in.StackID == "" {
		return
	}
	ctx = context.WithoutCancel(ctx)
	c := in.Options.Configuration
	r := DeployRecord{Files: []RecordFile{}, Env: []RecordFile{}, Config: capture.config, Rendered: capture.found}
	for i, f := range c.Git.Files() {
		if i < len(checkout.Files) {
			r.Files = append(r.Files, RecordFile{Path: f, Content: checkout.Files[i]})
		}
	}
	r.Env = append(r.Env, checkout.EnvFiles...)
	if c.EnvFile != "" {
		r.Env = append(r.Env, RecordFile{Path: "Stack environment (" + c.envFilePath() + ")", Content: MaskEnv(c.EnvFile)})
	}
	var actor string
	if job := jobs.Current(ctx); job != "" {
		_ = m.DB.QueryRow(ctx, `SELECT actor FROM jobs WHERE id::text=$1`, job).Scan(&actor)
	}
	raw, _ := json.Marshal(r)
	_, _ = m.DB.Exec(ctx, `INSERT INTO stack_deployments(stack_id,commit,branch,actor,record) VALUES($1,$2,$3,$4,$5)`, in.StackID, checkout.Commit, checkout.Branch, actor, m.Vault.Seal(string(raw)))
	_, _ = m.DB.Exec(ctx, `DELETE FROM stack_deployments WHERE stack_id=$1 AND id NOT IN (SELECT id FROM stack_deployments WHERE stack_id=$1 ORDER BY id DESC LIMIT $2)`, in.StackID, KeptDeployments)
}

// Deployments returns a Stack's deploy records, newest first; only the
// newest carries its files and configuration.
func (m *Module) Deployments(ctx context.Context, stackID string) ([]DeployRecord, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,commit,branch,actor,deployed_at,record FROM stack_deployments WHERE stack_id::text=$1 ORDER BY id DESC LIMIT $2`, stackID, KeptDeployments)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DeployRecord{}
	for rows.Next() {
		var r DeployRecord
		var sealed string
		if err = rows.Scan(&r.ID, &r.Commit, &r.Branch, &r.Actor, &r.DeployedAt, &sealed); err != nil {
			return nil, err
		}
		var body DeployRecord
		if raw, err := m.Vault.Open(sealed); err == nil {
			_ = json.Unmarshal([]byte(raw), &body)
		}
		r.Rendered = body.Rendered
		if len(out) == 0 {
			r.Files, r.Env, r.Config = body.Files, body.Env, body.Config
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
