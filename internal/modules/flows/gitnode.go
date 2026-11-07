package flows

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/connresources"
	"wemanageit/internal/modules/credentials"
	"wemanageit/internal/modules/git"
)

// The Git node reads and changes Git repositories, such as config repos:
// Clone or Pull gets a branch's head commit and its files, Read Files
// reads files into items' files, and Commit and Push writes items' files
// (and deletes paths) as one commit on a branch. It is stateless: each
// run fetches what it needs into a temporary bare repository, through
// internal/modules/git's hardened git (no hooks, filters, submodules or
// LFS), and removes it afterwards. HTTPS remotes take a Basic Auth (user
// and token) or Bearer Token Credential, or none for a public
// repository; SSH remotes take an SSH Credential. Every connection
// follows the node egress rules (gittransport.go, sshconn.go). Commit and
// Push asks for an Approval unless the SSH Credential runs unattended.

func init() { registerNode(gitNode{}) }

type gitNode struct{}

var gitOperations = []string{"clone", "readFiles", "commit"}

const (
	maxGitFile      = 16 << 20
	maxGitRead      = 64 << 20
	maxGitReadFiles = 1000
	maxGitList      = 5000
	defaultGitWait  = 120
	maxGitWait      = 900
)

var fullCommit = regexp.MustCompile(`^[0-9a-f]{40}$`)

// gitTestCA trusts a test HTTPS server's certificate, in tests.
var gitTestCA string

func (gitNode) Spec() NodeSpec {
	ops := func(o ...string) map[string][]any {
		v := make([]any, len(o))
		for i, x := range o {
			v[i] = x
		}
		return map[string][]any{"operation": v}
	}
	return NodeSpec{Type: "core.git", Version: 1, Title: "Git", Group: "core", Mode: "once", Icon: "git-commit", Docs: "flow-nodes/git.md",
		Description: "Clones or pulls a Git repository, reads its files, or commits and pushes items' files, over HTTPS or SSH with a Credential.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "Credential", Types: []string{"ssh", "basic_auth", "bearer_token"}}},
		Parameters: withGate(
			ParamSpec{Name: "operation", Label: "Operation", Type: "options", Options: gitOperations, Default: "clone", Required: true,
				Choices: []Choice{{Value: "clone", Label: "Clone or Pull"}, {Value: "readFiles", Label: "Read Files"}, {Value: "commit", Label: "Commit and Push"}}},
			ParamSpec{Name: "repository", Label: "Repository", Type: "string", Required: true, Placeholder: "git@git.example.com:ops/config.git",
				Description: "An https:// address, ssh://user@host/path or user@host:path."},
			ParamSpec{Name: "branch", Label: "Branch", Type: "string", Default: "main"},
			ParamSpec{Name: "commit", Label: "Commit", Type: "string", ShowWhen: ops("clone", "readFiles"), Advanced: true,
				Description: "A full commit SHA to read instead of the branch's head."},
			ParamSpec{Name: "folder", Label: "Folder", Type: "string", ShowWhen: ops("clone"), Description: "List only the files under this folder."},
			ParamSpec{Name: "paths", Label: "Paths", Type: "string", ShowWhen: ops("readFiles"), Required: true, Placeholder: "nginx/*.conf, compose.yaml",
				Description: "Files to read, separated by commas or lines; * and ? match within one folder."},
			ParamSpec{Name: "filePath", Label: "File path", Type: "string", ShowWhen: ops("commit"), Placeholder: "{{ $json.path }}",
				Description: "Where each item's file goes in the repository. Empty commits no file for the item."},
			ParamSpec{Name: "content", Label: "Content", Type: "string", ShowWhen: ops("commit"),
				Description: "The file's text. Empty uses the item's file under the binary property."},
			binaryPropertyParamFor(ops("readFiles", "commit")),
			ParamSpec{Name: "deletePaths", Label: "Delete paths", Type: "string", ShowWhen: ops("commit"),
				Description: "Files or folders to remove in the same commit, separated by commas."},
			ParamSpec{Name: "message", Label: "Commit message", Type: "string", ShowWhen: ops("commit"), Required: true},
			ParamSpec{Name: "authorName", Label: "Author name", Type: "string", ShowWhen: ops("commit"), Description: "Empty is the user the run acts as."},
			ParamSpec{Name: "authorEmail", Label: "Author email", Type: "string", ShowWhen: ops("commit")},
			ParamSpec{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: defaultGitWait, Advanced: true, Description: "For the whole operation, up to 900."},
		)}
}

func (gitNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (gitNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "operation", gitOperations, problem)
	repo := paramString(n, "repository")
	if strings.TrimSpace(repo) == "" {
		problem("give the repository")
	} else if !strings.Contains(repo, "{{") {
		if r, err := parseGitRemote(repo); err != nil {
			problem("%v", err)
		} else if r.ssh && credentialRef(n, "credential") == "" {
			problem("choose an SSH Credential for an SSH repository")
		}
	}
	if b := paramString(n, "branch"); b != "" && !strings.Contains(b, "{{") && !git.ValidBranch(b) {
		problem("%q is not a branch name", b)
	}
	switch optionOr(n, "operation", "clone") {
	case "readFiles":
		required(n, problem, "paths", "give the paths to read")
	case "commit":
		required(n, problem, "message", "write the commit message")
		if paramString(n, "filePath") == "" && paramString(n, "deletePaths") == "" {
			problem("give a file path or paths to delete")
		}
	}
	if t, ok := num(n.Parameters["timeout"]); ok && (t < 1 || t > maxGitWait) {
		problem("a timeout is 1 to %d seconds", maxGitWait)
	}
	checkGate(n, problem)
}

// gitRemote is a repository address.
type gitRemote struct {
	ssh      bool
	host     string
	port     int
	user     string
	path     string
	display  string
	httpsURL *url.URL
}

var scpLike = regexp.MustCompile(`^(?:([A-Za-z0-9._-]+)@)?([A-Za-z0-9.-]+|\[[0-9a-fA-F:.]+\]):([^/].*|/.+)$`)

// parseGitRemote reads an https://, ssh:// or user@host:path address.
func parseGitRemote(raw string) (gitRemote, error) {
	raw = strings.TrimSpace(raw)
	bad := func() (gitRemote, error) {
		return gitRemote{}, fmt.Errorf("%q is not a repository address; use https://host/path, ssh://user@host/path or user@host:path", raw)
	}
	if strings.ContainsAny(raw, " \t\r\n\\\x00") || strings.HasPrefix(raw, "-") || len(raw) > 2000 {
		return bad()
	}
	if !strings.Contains(raw, "://") {
		m := scpLike.FindStringSubmatch(raw)
		if m == nil {
			return bad()
		}
		r := gitRemote{ssh: true, user: m[1], host: strings.ToLower(strings.Trim(m[2], "[]")), port: 22, path: m[3], display: raw}
		if strings.Contains(r.path, "..") {
			return bad()
		}
		return r, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.RawQuery != "" || u.Fragment != "" || u.Opaque != "" || u.Path == "" || u.Path == "/" || strings.Contains(u.Path, "..") {
		return bad()
	}
	r := gitRemote{host: strings.ToLower(u.Hostname()), display: raw}
	switch u.Scheme {
	case "https":
		if u.User != nil {
			return gitRemote{}, errors.New("put the user and token in a Credential, not in the repository address")
		}
		r.port = 443
		u.Host = strings.ToLower(u.Host)
		r.httpsURL = u
	case "ssh":
		if _, set := u.User.Password(); set {
			return gitRemote{}, errors.New("put the password in an SSH Credential, not in the repository address")
		}
		r.ssh, r.port, r.path, r.user = true, 22, u.Path, u.User.Username()
		if strings.HasPrefix(r.path, "/~") {
			r.path = r.path[1:]
		}
	default:
		return gitRemote{}, errors.New("only https:// and SSH repository addresses are supported")
	}
	if p := u.Port(); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return bad()
		}
		r.port = n
	}
	return r, nil
}

// address is the remote's host:port.
func (g gitRemote) address() string { return net.JoinHostPort(g.host, strconv.Itoa(g.port)) }

// gitSession is a remote opened for one node run: the URL git uses, its
// credential, and the proxy or bridge it goes through.
type gitSession struct {
	url    string
	cred   git.Credential
	errs   *transportErr
	closer func()
	login  *sshLogin
	res    *credentials.Resource
}

func (s *gitSession) close() {
	if s.closer != nil {
		s.closer()
	}
}

// explain prefers what the proxy or bridge saw to git's own error.
func (s *gitSession) explain(err error) error {
	if err == nil {
		return nil
	}
	if e := s.errs.get(); e != nil {
		return e
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("the Git operation timed out")
	}
	return err
}

// openGit opens the remote for git.
func (c *NodeCall) openGit(ctx context.Context, remote gitRemote) (*gitSession, error) {
	var res *credentials.Resource
	if c.HasCredential("credential") {
		r, _, err := c.Resource(ctx, "credential", "ssh", "basic_auth", "bearer_token")
		if err != nil {
			return nil, err
		}
		res = &r
	}
	if remote.ssh {
		if res == nil || res.Type != "ssh" {
			return nil, errors.New("an SSH repository needs an SSH Credential")
		}
		login, err := sshLoginOf(c.r, *res)
		if err != nil {
			return nil, err
		}
		if remote.user != "" {
			login.user = remote.user
		}
		cl, err := c.dialSSH(ctx, login, remote.host, remote.port, 30*time.Second)
		if err != nil {
			return nil, err
		}
		self, err := os.Executable()
		if err != nil {
			cl.Close()
			return nil, fmt.Errorf("could not find Core's executable for git: %w", err)
		}
		b, err := startGitBridge(cl, remote.path)
		if err != nil {
			cl.Close()
			return nil, err
		}
		c.r.addSecret(b.token)
		// git sees only the bridge's placeholder host and the path.
		return &gitSession{url: "ssh://wmi-bridge/" + strings.TrimPrefix(remote.path, "/"), cred: git.Credential{SSHProgram: self, SSHEnv: []string{b.Env()}},
			errs: b.errs, login: login, res: res, closer: func() { b.Close(); cl.Close() }}, nil
	}
	cred := git.Credential{CA: gitTestCA}
	adminSaved := false
	if res != nil {
		v := res.Values
		get := func(k string) string { s, _ := v[k].(string); return s }
		switch res.Type {
		case "basic_auth":
			cred.Username, cred.Token = get("user"), get("password")
		case "bearer_token":
			cred.Token, cred.Bearer = get("token"), true
		default:
			return nil, fmt.Errorf("an HTTPS repository takes a Basic Auth or Bearer Token Credential, not %s", res.Type)
		}
		if strings.ContainsAny(cred.Username+cred.Token, "\r\n") || strings.Contains(cred.Username, ":") {
			return nil, fmt.Errorf("the Credential %s has a user or token git cannot send", res.Name)
		}
		c.r.addSecret(cred.Token)
		hosts, err := connresources.ParseHosts(get("allowedHosts"))
		if err != nil {
			return nil, fmt.Errorf("the Credential %s has no usable allowed hosts: %w", res.Name, err)
		}
		if !connresources.HostAllowed(hosts, remote.httpsURL) {
			return nil, fmt.Errorf("the Credential %s may not be sent to %s; add the host to its allowed hosts", res.Name, remote.httpsURL.Host)
		}
		adminSaved = res.AdminSaved
	}
	dialer := c.r.egressDialer(ctx, remote.host, adminSaved, 15*time.Second)
	p, err := startGitProxy(ctx, remote.address(), dialer.DialContext)
	if err != nil {
		return nil, err
	}
	c.r.addSecret(p.token)
	cred.Proxy = p.URL()
	return &gitSession{url: remote.httpsURL.String(), cred: cred, errs: p.errs, res: res, closer: p.Close}, nil
}

func (gitNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	p, err := c.ParamsFor(0)
	if err != nil {
		return nil, err
	}
	op := optionOr(c.Node, "operation", "clone")
	remote, err := parseGitRemote(str(p["repository"]))
	if err != nil {
		return nil, err
	}
	branch := strings.TrimSpace(str(p["branch"]))
	if branch == "" {
		branch = "main"
	}
	if !git.ValidBranch(branch) {
		return nil, fmt.Errorf("%q is not a branch name", branch)
	}
	pin := strings.ToLower(strings.TrimSpace(str(p["commit"])))
	switch {
	case op == "commit":
		pin = ""
	case pin != "" && !fullCommit.MatchString(pin):
		return nil, errors.New("pin a full 40-character commit SHA, or leave Commit empty")
	}
	timeout := timeoutParam(c.Node, defaultGitWait, maxGitWait)
	var commit *gitCommit
	if op == "commit" {
		// Read everything before asking, so the Approval shows exactly it.
		if commit, err = gitCommitOf(ctx, c, in); err != nil {
			return nil, err
		}
	}
	s, err := c.openGitChecked(ctx, remote, op)
	if err != nil {
		return nil, err
	}
	defer s.close()
	repo := git.Repo{URL: s.url, Branch: branch}
	gctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	base := map[string]any{"repository": remote.display, "branch": branch}
	switch op {
	case "clone":
		return gitClone(gctx, c, s, repo, pin, strings.Trim(strings.TrimSpace(str(p["folder"])), "/"), base)
	case "readFiles":
		return gitRead(gctx, c, s, repo, pin, splitPaths(str(p["paths"])), optionOr(c.Node, "binaryProperty", "data"), base)
	case "commit":
		return gitPush(ctx, gctx, c, s, remote, repo, commit, str(p["message"]), str(p["authorName"]), str(p["authorEmail"]), base)
	}
	return nil, fmt.Errorf("%q is not a Git operation", op)
}

// openGitChecked opens the remote, refusing an SSH repository in a
// Credential-less run early with a clear message.
func (c *NodeCall) openGitChecked(ctx context.Context, remote gitRemote, op string) (*gitSession, error) {
	if op == "commit" && !remote.ssh && !c.HasCredential("credential") {
		return nil, errors.New("pushing needs a Credential")
	}
	return c.openGit(ctx, remote)
}

func splitPaths(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == '\n' || r == '\r' }) {
		if p = strings.Trim(strings.TrimSpace(p), "/"); p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

func gitClone(ctx context.Context, c *NodeCall, s *gitSession, repo git.Repo, pin, folder string, base map[string]any) ([][]Item, error) {
	if folder != "" && !git.ValidPath(folder) {
		return nil, fmt.Errorf("%q is not a repository folder", folder)
	}
	t, err := git.OpenTree(ctx, repo, s.cred, pin)
	if err != nil {
		return nil, s.explain(err)
	}
	defer t.Close()
	sizes, err := t.Sizes(folder)
	if err != nil {
		return nil, s.explain(err)
	}
	names := make([]string, 0, len(sizes))
	for n := range sizes {
		names = append(names, n)
	}
	slices.Sort(names)
	if len(names) > maxGitList {
		return nil, fmt.Errorf("the repository has over %d files there; give a folder", maxGitList)
	}
	files := make([]any, len(names))
	for i, n := range names {
		files[i] = map[string]any{"path": n, "size": sizes[n]}
	}
	j := cloneJSON(base)
	j["commit"], j["files"], j["count"] = t.Commit(), files, len(files)
	if folder != "" {
		j["folder"] = folder
	}
	c.Logf("fetched %s at %s", repo.Branch, t.Commit()[:12])
	return one([]Item{{JSON: j, PairedItem: []Pair{{Item: 0}}}}), nil
}

func gitRead(ctx context.Context, c *NodeCall, s *gitSession, repo git.Repo, pin string, patterns []string, prop string, base map[string]any) ([][]Item, error) {
	if len(patterns) == 0 {
		return nil, errors.New("give the paths to read")
	}
	t, err := git.OpenTree(ctx, repo, s.cred, pin)
	if err != nil {
		return nil, s.explain(err)
	}
	defer t.Close()
	sizes, err := t.Sizes("")
	if err != nil {
		return nil, s.explain(err)
	}
	var names []string
	for _, pat := range patterns {
		matched := false
		for n := range sizes {
			if ok, err := path.Match(pat, n); err != nil {
				return nil, fmt.Errorf("%q is not a valid pattern", pat)
			} else if ok && !slices.Contains(names, n) {
				names, matched = append(names, n), true
			}
		}
		if !matched && !strings.ContainsAny(pat, "*?[") {
			return nil, fmt.Errorf("%s is not a file in %s at %s", pat, repo.Branch, t.Commit()[:12])
		}
	}
	slices.Sort(names)
	if len(names) > maxGitReadFiles {
		return nil, fmt.Errorf("the paths match over %d files; read fewer at a time", maxGitReadFiles)
	}
	var out []Item
	var total int64
	for _, n := range names {
		if sizes[n] > maxGitFile {
			return nil, fmt.Errorf("%s is over %d MiB", n, maxGitFile>>20)
		}
		if total += sizes[n]; total > maxGitRead {
			return nil, fmt.Errorf("the files are over %d MiB in all; read fewer at a time", maxGitRead>>20)
		}
		body, err := t.ReadBytes(n, maxGitFile)
		if err != nil {
			return nil, s.explain(err)
		}
		ref, err := c.WriteFile(ctx, bytes.NewReader(body), path.Base(n), mimeTypeOf(n, body))
		if err != nil {
			return nil, err
		}
		j := cloneJSON(base)
		j["commit"], j["path"], j["size"] = t.Commit(), n, len(body)
		out = append(out, Item{JSON: j, Binary: map[string]BinaryRef{prop: ref}, PairedItem: []Pair{{Item: 0}}})
	}
	return one(out), nil
}

// gitCommit is what Commit and Push will write.
type gitCommit struct {
	files   map[string][]byte
	deletes []string
}

func gitCommitOf(ctx context.Context, c *NodeCall, in []Item) (*gitCommit, error) {
	prop := optionOr(c.Node, "binaryProperty", "data")
	g := &gitCommit{files: map[string][]byte{}}
	var total int
	for i, it := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, itemError(len(in), i, err)
		}
		for _, d := range splitPaths(str(p["deletePaths"])) {
			if !git.ValidPath(d) {
				return nil, itemError(len(in), i, fmt.Errorf("%q is not a repository path", d))
			}
			if !slices.Contains(g.deletes, d) {
				g.deletes = append(g.deletes, d)
			}
		}
		name := strings.Trim(strings.TrimSpace(str(p["filePath"])), "/")
		if name == "" {
			continue
		}
		if !git.ValidPath(name) {
			return nil, itemError(len(in), i, fmt.Errorf("%q is not a repository path: use letters, digits, _ . / and -", name))
		}
		var body []byte
		if text, set := p["content"]; set && str(text) != "" {
			body = []byte(str(text))
		} else {
			ref, err := itemFile(it, i, prop)
			if err != nil {
				return nil, err
			}
			if body, err = c.ReadFile(ctx, ref, maxGitFile); err != nil {
				return nil, itemError(len(in), i, err)
			}
		}
		if total += len(body); total > maxGitRead {
			return nil, fmt.Errorf("the files are over %d MiB in all", maxGitRead>>20)
		}
		if _, dup := g.files[name]; dup {
			return nil, itemError(len(in), i, fmt.Errorf("two items write %s", name))
		}
		g.files[name] = body
	}
	if len(g.files) == 0 && len(g.deletes) == 0 {
		return nil, errors.New("nothing to commit: no item gave a file path, and no paths to delete")
	}
	if len(g.files) > maxGitReadFiles {
		return nil, fmt.Errorf("commit at most %d files at once", maxGitReadFiles)
	}
	return g, nil
}

func gitPush(ctx, gctx context.Context, c *NodeCall, s *gitSession, remote gitRemote, repo git.Repo, g *gitCommit, message, author, email string, base map[string]any) ([][]Item, error) {
	message = strings.TrimSpace(message)
	if message == "" {
		return nil, errors.New("write the commit message")
	}
	names := make([]string, 0, len(g.files))
	for n := range g.files {
		names = append(names, n)
	}
	slices.Sort(names)
	label := fmt.Sprintf("Commit and push %d file(s) to %s on %s of %s: %s", len(names), strings.Join(names, ", "), repo.Branch, remote.display, shortText(message))
	if len(names) > 20 {
		label = fmt.Sprintf("Commit and push %d files (%s, …) to %s of %s: %s", len(names), strings.Join(names[:20], ", "), repo.Branch, remote.display, shortText(message))
	}
	if len(g.deletes) > 0 {
		label += "; delete " + strings.Join(g.deletes, ", ")
	}
	op := gateOp{Label: label, Change: &changeCheck{Kind: "git.push", Class: "automation", Resource: "git:" + remote.display + "#" + repo.Branch, Label: label}}
	unattended := s.login != nil && s.login.unattended
	u, by, err := c.reach(ctx, unattended, label, []gateOp{op})
	if err != nil {
		return nil, err
	}
	if author = strings.TrimSpace(author); author == "" {
		author = cmpOr(u.Username, "WeManageIt")
	}
	email = strings.TrimSpace(email)
	if strings.ContainsAny(author+email, "<>\n\r") {
		return nil, errors.New("the author name and email may not hold <, > or line breaks")
	}
	res, err := c.once(ctx, 0, func() (any, error) {
		commit, changed, err := git.Commit(gctx, repo, s.cred, g.deletes, g.files, message, author, email)
		if err != nil {
			if errors.Is(err, git.ErrMoved) {
				return nil, err
			}
			return nil, s.explain(err)
		}
		return map[string]any{"commit": commit, "changed": changed}, nil
	})
	credName := ""
	if s.res != nil {
		credName = s.res.Name
	}
	c.auditReach(ctx, u, "git.push", "git:"+remote.display, err, by,
		map[string]any{"repository": remote.display, "branch": repo.Branch, "files": names, "deleted": g.deletes, "credential": credName, "unattended": by.By == "unattended"})
	if err != nil {
		return nil, err
	}
	m := toMap(res)
	j := cloneJSON(base)
	j["commit"], j["changed"], j["files"], j["deleted"] = m["commit"], m["changed"], names, g.deletes
	if m["changed"] == false {
		c.Logf("nothing changed on %s", repo.Branch)
	}
	out := []Item{{JSON: j, PairedItem: []Pair{{Item: 0}}}}
	return one(out), nil
}
