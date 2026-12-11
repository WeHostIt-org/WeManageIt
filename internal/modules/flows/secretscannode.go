package flows

import (
	"bytes"
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/modules/search"
	"wemanageit/internal/secretscan"
)

func init() { registerNode(secretScanNode{}) }

// secretScanNode looks for credentials in the files of its items, such as
// the files the Git node reads from a GitOps repository, with the same
// detector as Security analytics' log scanner (docs/SECRET-SCANNING.md). It
// reads only the run's own files: it never fetches, runs or changes
// anything, and it never outputs a secret, only where it is, its kind and
// a masked line.
type secretScanNode struct{}

// Limits of one Secret Scan step; a flow cannot raise them.
const (
	secretScanFiles    = 2000
	secretScanFileSize = 2 << 20
	secretScanTotal    = 64 << 20
	secretScanFindings = 1000
	secretScanTime     = 60 * time.Second
)

var secretScanOutputs = []string{"findings", "summary"}

func (secretScanNode) Spec() NodeSpec {
	return NodeSpec{Type: "core.secretScan", Version: 1, Title: "Secret Scan", Group: "files", Mode: "once", Icon: "shield", Docs: "flow-nodes/secret-scan.md",
		Description: "Looks for passwords, keys and tokens in the items' files, such as a repository's files from the Git node. It outputs where each secret is, never the secret.",
		Parameters: []ParamSpec{
			binaryPropertyParam,
			{Name: "output", Label: "Output", Type: "options", Options: secretScanOutputs, Default: "findings", Description: "One item per secret found, or one item that counts them."},
			{Name: "ignore", Label: "Ignore paths", Type: "string", Description: "Comma-separated patterns of paths to skip, such as *.lock, test/*. Matched against the item's path, or its file name."},
			{Name: "failWhenFound", Label: "Fail when found", Type: "boolean", Default: false, Description: "Stop the run with an error when a secret is found, for example before a deployment step."},
		}}
}

func (secretScanNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (secretScanNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "output", secretScanOutputs, problem)
	for _, p := range secretScanIgnore(paramString(n, "ignore")) {
		if _, err := path.Match(p, "x"); err != nil {
			problem("%q is not a valid pattern", p)
		}
	}
}

func secretScanIgnore(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ignoredPath says whether a path matches one of the patterns, as a whole
// or by its file name.
func ignoredPath(p string, patterns []string) bool {
	for _, pat := range patterns {
		if ok, _ := path.Match(pat, p); ok {
			return true
		}
		if ok, _ := path.Match(pat, path.Base(p)); ok {
			return true
		}
		if strings.HasSuffix(pat, "/*") && strings.HasPrefix(p, strings.TrimSuffix(pat, "*")) {
			return true
		}
	}
	return false
}

// secretFinding is a secret found in a file, without the secret.
type secretFinding struct {
	Path, Kind, Line string
	LineNo           int
}

// scanFile finds the secrets of a file, line by line, with each line
// masked. Binary files are skipped.
func scanFile(name string, body []byte) ([]secretFinding, bool) {
	if bytes.IndexByte(body[:min(len(body), 8000)], 0) >= 0 {
		return nil, false
	}
	var out []secretFinding
	text := string(body)
	lineNo := 1
	for start := 0; start < len(text); {
		end := strings.IndexByte(text[start:], '\n')
		if end < 0 {
			end = len(text)
		} else {
			end += start
		}
		line := text[start:end]
		for _, m := range secretscan.Find(line) {
			masked := search.RedactText(secretscan.Mask(line, true))
			out = append(out, secretFinding{Path: name, Kind: m.Kind, LineNo: lineNo, Line: strings.TrimSpace(truncate(masked, 300))})
		}
		lineNo++
		start = end + 1
	}
	// A private key spans lines: Find sees it only in the whole text.
	if strings.Contains(text, "PRIVATE KEY-----") && !slices.ContainsFunc(out, func(f secretFinding) bool { return f.Kind == secretscan.PrivateKey }) {
		for _, m := range secretscan.Find(text) {
			if m.Kind == secretscan.PrivateKey {
				out = append(out, secretFinding{Path: name, Kind: m.Kind, LineNo: strings.Count(text[:m.Start], "\n") + 1, Line: "[redacted:private_key]"})
			}
		}
	}
	return out, true
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !isRuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

func isRuneStart(b byte) bool { return b&0xC0 != 0x80 }

func (secretScanNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	ctx, cancel := context.WithTimeout(ctx, secretScanTime)
	defer cancel()
	prop := optionOr(c.Node, "binaryProperty", "data")
	ignore := secretScanIgnore(paramString(c.Node, "ignore"))
	in := c.input0()
	if len(in) > secretScanFiles {
		return nil, fmt.Errorf("Secret Scan reads at most %d files in one step; %d arrived", secretScanFiles, len(in))
	}
	var found []Item
	var total int64
	files, skipped, binary, count := 0, 0, 0, 0
	kinds := map[string]int{}
	paths := map[string]bool{}
	for i, it := range in {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("Secret Scan took longer than %s; scan fewer files at a time", secretScanTime)
		}
		ref, err := itemFile(it, i, prop)
		if err != nil {
			return nil, err
		}
		name, _ := it.JSON["path"].(string)
		if name == "" {
			name = ref.FileName
		}
		if ignoredPath(name, ignore) {
			skipped++
			continue
		}
		if ref.Size > secretScanFileSize {
			skipped++
			continue
		}
		// The item's own size may be wrong (an earlier node can write it):
		// the bytes actually read count toward the total.
		if total+max(ref.Size, 0) > secretScanTotal {
			return nil, fmt.Errorf("the files are over %d MiB in all; scan fewer at a time", secretScanTotal>>20)
		}
		body, err := c.ReadFile(ctx, ref, secretScanFileSize)
		if err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		if total += int64(len(body)); total > secretScanTotal {
			return nil, fmt.Errorf("the files are over %d MiB in all; scan fewer at a time", secretScanTotal>>20)
		}
		fs, text := scanFile(name, body)
		if !text {
			binary++
			continue
		}
		files++
		for _, f := range fs {
			count++
			kinds[f.Kind]++
			paths[f.Path] = true
			if len(found) >= secretScanFindings {
				continue
			}
			j := map[string]any{"path": f.Path, "line": f.LineNo, "kind": f.Kind, "kindLabel": secretscan.Label(f.Kind), "excerpt": f.Line}
			if commit, ok := it.JSON["commit"].(string); ok {
				j["commit"] = commit
			}
			found = append(found, Item{JSON: j, PairedItem: []Pair{{Item: i}}})
		}
	}
	if b, _ := c.Node.Parameters["failWhenFound"].(bool); b && count > 0 {
		names := make([]string, 0, len(paths))
		for p := range paths {
			names = append(names, p)
		}
		slices.Sort(names)
		if len(names) > 5 {
			names = append(names[:5], fmt.Sprintf("and %d more", len(paths)-5))
		}
		return nil, fmt.Errorf("Secret Scan found %d secrets in %s", count, strings.Join(names, ", "))
	}
	if optionOr(c.Node, "output", "findings") == "summary" {
		byKind := map[string]any{}
		for k, n := range kinds {
			byKind[k] = n
		}
		return one([]Item{{JSON: map[string]any{"found": count, "files": files, "filesWithSecrets": len(paths), "skipped": skipped, "binary": binary,
			"byKind": byKind, "truncated": count > secretScanFindings}}}), nil
	}
	if found == nil {
		found = []Item{}
	}
	return one(found), nil
}
