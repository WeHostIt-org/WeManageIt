package flows

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/pkg/sftp"
)

// The SFTP node lists, downloads, uploads, deletes and renames files on a
// host over SFTP with an SSH Credential (sshconn.go has the rules).
// Downloads become items' files in the binary data store, and uploads
// send items' files. Uploads, deletes and renames ask for an Approval
// unless the SSH Credential runs unattended; lists and downloads do not.

func init() { registerNode(sftpNode{}) }

type sftpNode struct{}

var sftpOperations = []string{"list", "download", "upload", "delete", "rename"}

const (
	maxSFTPList  = 10000
	maxSFTPFiles = 1000
)

func (sftpNode) Spec() NodeSpec {
	ops := func(o ...string) map[string][]any {
		v := make([]any, len(o))
		for i, x := range o {
			v[i] = x
		}
		return map[string][]any{"operation": v}
	}
	return NodeSpec{Type: "core.sftp", Version: 1, Title: "SFTP", Group: "files", Mode: "once", Icon: "folder-sync", Docs: "flow-nodes/sftp.md",
		Description: "Lists, downloads, uploads, deletes and renames files on a host over SFTP, with an SSH Credential. Downloads become items' files; uploads send them.",
		Credentials: []CredentialSlot{sshCredentialSlot},
		Parameters: withForcedGate(
			ParamSpec{Name: "operation", Label: "Operation", Type: "options", Options: sftpOperations, Default: "list", Required: true},
			ParamSpec{Name: "host", Label: "Host", Type: "string", Required: true, Placeholder: "files.example.com", Description: "A host name or address, or host:port. It must be one of the SSH Credential's allowed hosts."},
			ParamSpec{Name: "port", Label: "Port", Type: "number", Default: 22},
			ParamSpec{Name: "path", Label: "Path", Type: "string", Required: true, Placeholder: "/srv/exports/report.csv",
				Description: "The remote file or folder. Relative paths start in the login's home folder."},
			ParamSpec{Name: "recursive", Label: "Include subfolders", Type: "boolean", Default: false, ShowWhen: ops("list", "delete"),
				Description: "List the whole tree; or delete a folder with everything in it."},
			ParamSpec{Name: "newPath", Label: "New path", Type: "string", ShowWhen: ops("rename")},
			binaryPropertyParamFor(ops("download", "upload")),
			ParamSpec{Name: "ifExists", Label: "If the file exists", Type: "options", Options: []string{"overwrite", "fail"}, Default: "overwrite", ShowWhen: ops("upload", "rename")},
			ParamSpec{Name: "createDirectories", Label: "Create missing folders", Type: "boolean", Default: true, ShowWhen: ops("upload", "rename")},
			ParamSpec{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: 300, Description: "For each file, up to 3600.", Advanced: true},
		)}
}

func binaryPropertyParamFor(show map[string][]any) ParamSpec {
	p := binaryPropertyParam
	p.ShowWhen = show
	return p
}

func (sftpNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (sftpNode) Check(n *Node, problem func(string, ...any)) {
	if credentialRef(n, "credential") == "" {
		problem("choose the SSH Credential")
	}
	checkOption(n, "operation", sftpOperations, problem)
	required(n, problem, "host", "give the host")
	required(n, problem, "path", "give the path")
	if optionOr(n, "operation", "list") == "rename" {
		required(n, problem, "newPath", "give the new path")
	}
	checkOption(n, "ifExists", []string{"overwrite", "fail"}, problem)
	if t, ok := num(n.Parameters["timeout"]); ok && (t < 1 || t > maxSSHWait) {
		problem("a timeout is 1 to %d seconds", maxSSHWait)
	}
	checkGate(n, problem)
}

// sftpChanges says whether an operation changes the host.
func sftpChanges(op string) bool { return op == "upload" || op == "delete" || op == "rename" }

// sftpTask is one item's operation.
type sftpTask struct {
	item       int
	host       string
	port       int
	path, to   string
	recursive  bool
	failExists bool
	mkdirs     bool
	file       BinaryRef
}

func (sftpNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	in := c.input0()
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	op := optionOr(c.Node, "operation", "list")
	prop := optionOr(c.Node, "binaryProperty", "data")
	login, err := c.openSSH(ctx, "credential")
	if err != nil {
		return nil, err
	}
	var tasks []sftpTask
	var ops []gateOp
	for i, it := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			return nil, itemError(len(in), i, err)
		}
		host, port, err := sshAddress(str(p["host"]), p["port"])
		if err != nil {
			return nil, itemError(len(in), i, err)
		}
		if err := login.Allows(host, port); err != nil {
			return nil, itemError(len(in), i, err)
		}
		t := sftpTask{item: i, host: host, port: port, path: strings.TrimSpace(str(p["path"])), to: strings.TrimSpace(str(p["newPath"])),
			recursive: p["recursive"] == true, failExists: str(p["ifExists"]) == "fail", mkdirs: p["createDirectories"] != false}
		if t.path == "" || strings.ContainsRune(t.path, 0) {
			return nil, itemError(len(in), i, errors.New("give the path"))
		}
		address := net.JoinHostPort(host, strconv.Itoa(port))
		var label string
		switch op {
		case "upload":
			if t.file, err = itemFile(it, i, prop); err != nil {
				return nil, err
			}
			label = fmt.Sprintf("Upload %s to %s on %s over SFTP", t.file.FileName, t.path, address)
		case "delete":
			label = fmt.Sprintf("Delete %s on %s over SFTP", t.path, address)
			if t.recursive {
				label = fmt.Sprintf("Delete %s and everything in it on %s over SFTP", t.path, address)
			}
		case "rename":
			if t.to == "" || strings.ContainsRune(t.to, 0) {
				return nil, itemError(len(in), i, errors.New("give the new path"))
			}
			label = fmt.Sprintf("Rename %s to %s on %s over SFTP", t.path, t.to, address)
		}
		if label != "" {
			ops = append(ops, gateOp{Label: label, Change: &changeCheck{Kind: "sftp." + op, Class: "automation", Resource: "ssh:" + address, Label: label}})
		}
		tasks = append(tasks, t)
	}
	if len(tasks) > maxSFTPFiles {
		return nil, fmt.Errorf("handle at most %d paths in one run of the node", maxSFTPFiles)
	}
	u, by := c.r.actor, approved{}
	if sftpChanges(op) {
		what := ops[0].Label
		if len(ops) > 1 {
			what = fmt.Sprintf("Change %d paths over SFTP", len(ops))
		}
		if u, by, err = c.reach(ctx, login.Unattended, what, ops); err != nil {
			return nil, err
		}
	}
	timeout := timeoutParam(c.Node, 300, maxSSHWait)
	clients := &sshClients{c: c, l: login, timeout: 30 * time.Second}
	defer clients.close()
	sessions := map[string]*sftp.Client{}
	defer func() {
		for _, s := range sessions {
			s.Close()
		}
	}()
	open := func(t sftpTask) (*sftp.Client, error) {
		key := net.JoinHostPort(t.host, strconv.Itoa(t.port))
		if s := sessions[key]; s != nil {
			return s, nil
		}
		cl, err := clients.get(ctx, t.host, t.port)
		if err != nil {
			return nil, err
		}
		s, err := sftp.NewClient(cl)
		if err != nil {
			return nil, fmt.Errorf("%s does not offer SFTP: %w", key, err)
		}
		sessions[key] = s
		return s, nil
	}
	var out []Item
	for k, t := range tasks {
		address := net.JoinHostPort(t.host, strconv.Itoa(t.port))
		tctx, cancel := context.WithTimeout(ctx, timeout)
		var items []Item
		var err error
		if sftpChanges(op) {
			var res any
			res, err = c.once(tctx, k, func() (any, error) {
				s, err := open(t)
				if err != nil {
					return nil, err
				}
				return sftpChange(tctx, c, s, op, t)
			})
			if err == nil {
				items = []Item{{JSON: toMap(res)}}
			}
			details := map[string]any{"host": address, "path": t.path, "credential": login.res.Name, "unattended": by.By == "unattended"}
			if t.to != "" {
				details["newPath"] = t.to
			}
			c.auditReach(ctx, u, "sftp."+op, "ssh:"+address, err, by, details)
		} else {
			var s *sftp.Client
			if s, err = open(t); err == nil {
				items, err = sftpRead(tctx, c, s, op, t, prop, maxSFTPList-len(out))
			}
		}
		cancel()
		if err != nil {
			return nil, itemError(len(tasks), t.item, fmt.Errorf("%s on %s: %w", t.path, address, sftpError(err)))
		}
		for j := range items {
			if items[j].JSON == nil {
				items[j].JSON = map[string]any{}
			}
			items[j].JSON["host"] = t.host
			items[j].PairedItem = []Pair{{Item: t.item}}
		}
		out = append(out, items...)
		if len(out) > maxSFTPList {
			return nil, fmt.Errorf("over %d entries; list fewer at a time", maxSFTPList)
		}
	}
	return one(out), nil
}

// sftpError says what an SFTP status means.
func sftpError(err error) error {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return errors.New("no such file or folder")
	case errors.Is(err, fs.ErrPermission):
		return errors.New("permission denied")
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("timed out")
	}
	return err
}

// entryJSON describes a remote file.
func entryJSON(p string, fi os.FileInfo) map[string]any {
	kind := "file"
	switch {
	case fi.IsDir():
		kind = "directory"
	case fi.Mode()&os.ModeSymlink != 0:
		kind = "symlink"
	case !fi.Mode().IsRegular():
		kind = "other"
	}
	return map[string]any{"path": p, "name": path.Base(p), "type": kind, "size": fi.Size(),
		"modified": fi.ModTime().UTC().Format(time.RFC3339), "mode": fmt.Sprintf("%04o", fi.Mode().Perm())}
}

// sftpRead lists or downloads.
func sftpRead(ctx context.Context, c *NodeCall, s *sftp.Client, op string, t sftpTask, prop string, room int) ([]Item, error) {
	switch op {
	case "list":
		fi, err := s.Stat(t.path)
		if err != nil {
			return nil, err
		}
		if !fi.IsDir() {
			return []Item{{JSON: entryJSON(t.path, fi)}}, nil
		}
		var out []Item
		if t.recursive {
			w := s.Walk(t.path)
			for w.Step() {
				if ctx.Err() != nil {
					return nil, ctx.Err()
				}
				if w.Err() != nil {
					return nil, w.Err()
				}
				if w.Path() == t.path {
					continue
				}
				out = append(out, Item{JSON: entryJSON(w.Path(), w.Stat())})
				if len(out) > room {
					return nil, fmt.Errorf("over %d entries; list fewer at a time", maxSFTPList)
				}
			}
			return out, nil
		}
		list, err := s.ReadDir(t.path)
		if err != nil {
			return nil, err
		}
		if len(list) > room {
			return nil, fmt.Errorf("over %d entries; list fewer at a time", maxSFTPList)
		}
		for _, fi := range list {
			out = append(out, Item{JSON: entryJSON(path.Join(t.path, fi.Name()), fi)})
		}
		return out, nil
	case "download":
		fi, err := s.Stat(t.path)
		if err != nil {
			return nil, err
		}
		if !fi.Mode().IsRegular() {
			return nil, errors.New("not a regular file")
		}
		f, err := s.Open(t.path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		br := bufio.NewReaderSize(&ctxReader{ctx: ctx, r: f}, 64<<10)
		head, _ := br.Peek(512)
		ref, err := c.WriteFile(ctx, br, path.Base(t.path), mimeTypeOf(t.path, head))
		if err != nil {
			return nil, err
		}
		j := entryJSON(t.path, fi)
		j["size"] = ref.Size
		return []Item{{JSON: j, Binary: map[string]BinaryRef{prop: ref}}}, nil
	}
	return nil, fmt.Errorf("%q is not an SFTP operation", op)
}

// sftpChange uploads, deletes or renames.
func sftpChange(ctx context.Context, c *NodeCall, s *sftp.Client, op string, t sftpTask) (map[string]any, error) {
	switch op {
	case "upload":
		if t.mkdirs {
			if dir := path.Dir(t.path); dir != "." && dir != "/" {
				if err := s.MkdirAll(dir); err != nil {
					return nil, fmt.Errorf("could not create %s: %w", dir, err)
				}
			}
		}
		flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
		if t.failExists {
			flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
			if _, err := s.Lstat(t.path); err == nil {
				return nil, errors.New("exists already")
			}
		}
		rc, f, err := c.OpenFile(ctx, t.file)
		if err != nil {
			return nil, err
		}
		defer rc.Close()
		w, err := s.OpenFile(t.path, flags)
		if err != nil {
			return nil, err
		}
		n, err := io.Copy(w, &ctxReader{ctx: ctx, r: rc})
		if cerr := w.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"path": t.path, "size": n, "fileName": f.FileName, "uploaded": true}, nil
	case "delete":
		fi, err := s.Lstat(t.path)
		if err != nil {
			return nil, err
		}
		if fi.IsDir() && t.recursive {
			err = s.RemoveAll(t.path)
		} else if fi.IsDir() {
			err = s.RemoveDirectory(t.path)
			if err != nil {
				err = fmt.Errorf("the folder is not empty; turn on Include subfolders to delete it with everything in it (%w)", err)
			}
		} else {
			err = s.Remove(t.path)
		}
		if err != nil {
			return nil, err
		}
		return map[string]any{"path": t.path, "deleted": true}, nil
	case "rename":
		if t.mkdirs {
			if dir := path.Dir(t.to); dir != "." && dir != "/" {
				if err := s.MkdirAll(dir); err != nil {
					return nil, fmt.Errorf("could not create %s: %w", dir, err)
				}
			}
		}
		if _, err := s.Lstat(t.to); err == nil {
			if t.failExists {
				return nil, fmt.Errorf("%s exists already", t.to)
			}
			if err := s.PosixRename(t.path, t.to); err != nil {
				return nil, err
			}
		} else if err := s.Rename(t.path, t.to); err != nil {
			return nil, err
		}
		return map[string]any{"path": t.to, "oldPath": t.path, "renamed": true}, nil
	}
	return nil, fmt.Errorf("%q is not an SFTP operation", op)
}

// ctxReader stops reading when its context ends.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
