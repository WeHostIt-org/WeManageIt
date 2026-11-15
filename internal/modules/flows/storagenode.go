package flows

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"wemanageit/internal/platform"
	"wemanageit/internal/s3"
)

// The Object Storage node works with objects in an S3 bucket (Amazon S3,
// MinIO, Backblaze B2, Wasabi, OVH and other S3-compatible stores): an s3
// Connection Resource of the workspace, or an S3 backup repository the
// run's user may use.

func init() { registerNode(storageNode{}) }

type storageNode struct{}

var storageOperations = []string{"listObjects", "getObject", "putObject", "copyObject", "deleteObject", "presignUrl"}

const (
	// maxObjectRead is what Get Object reads: an item is at most 1 MiB
	// until binary data arrives, and base64 takes a third more.
	maxObjectRead = 700 << 10
	// maxObjectWrite is what Put Object writes.
	maxObjectWrite     = 16 << 20
	defaultStorageList = 100
	defaultPresign     = 3600
	maxPresign         = 7 * 24 * 3600
	defaultStorageWait = 60
	maxStorageWait     = 300
)

func (storageNode) Spec() NodeSpec {
	keyed := show("operation", []string{"getObject", "putObject", "copyObject", "deleteObject", "presignUrl"})
	list := show("operation", "listObjects")
	return NodeSpec{Type: "core.objectStorage", Version: 1, Title: "Object Storage", Group: "core", Mode: "once", Icon: "hard-drive", Docs: "flow-nodes/object-storage.md",
		Description: "Lists, reads, writes, copies and deletes objects in an S3 bucket (Amazon S3, MinIO, Backblaze B2, Wasabi, OVH and other S3-compatible stores), and makes presigned URLs.",
		Credentials: []CredentialSlot{{Name: "credential", Label: "S3 bucket", Types: []string{"s3"}}},
		Parameters: []ParamSpec{
			{Name: "source", Label: "Bucket from", Type: "options", Options: []string{"credential", "repository"}, Default: "credential", Choices: []Choice{
				{Value: "credential", Label: "An S3 bucket resource"}, {Value: "repository", Label: "An S3 backup repository"}}},
			{Name: "repository", Label: "Backup repository", Type: "options", Load: true, ShowWhen: show("source", "repository"),
				Description: "An S3 backup repository you may use. Objects under its backup prefix are read-only here."},
			{Name: "operation", Label: "Operation", Type: "options", Options: storageOperations, Default: "listObjects", Required: true, Choices: []Choice{
				{Value: "listObjects", Label: "List Objects"}, {Value: "getObject", Label: "Get Object"}, {Value: "putObject", Label: "Put Object"},
				{Value: "copyObject", Label: "Copy Object"}, {Value: "deleteObject", Label: "Delete Object"}, {Value: "presignUrl", Label: "Get Presigned URL"}}},
			{Name: "prefix", Label: "Prefix", Type: "string", ShowWhen: list, Description: "Only keys that start with it, such as reports/2026/."},
			{Name: "delimiter", Label: "Delimiter", Type: "string", ShowWhen: list, Description: "Such as /: keys below the next one are grouped into prefix items."},
			{Name: "returnAll", Label: "Return all", Type: "boolean", Default: false, ShowWhen: list, Description: "Page through every object, up to 10,000."},
			{Name: "limit", Label: "Limit", Type: "number", Default: defaultStorageList, ShowWhen: show("operation", "listObjects", "returnAll", false)},
			{Name: "sourceKey", Label: "Source key", Type: "string", ShowWhen: show("operation", "copyObject"), Description: "The object to copy, in the same bucket."},
			{Name: "key", Label: "Key", Type: "string", ShowWhen: keyed, Description: "The object's key, such as reports/today.csv; for Copy Object, the copy's."},
			{Name: "format", Label: "Read as", Type: "options", Options: []string{"text", "base64"}, Default: "text", ShowWhen: show("operation", "getObject"),
				Description: "Up to 700 KiB, as an item holds at most 1 MiB."},
			{Name: "content", Label: "Content", Type: "string", ShowWhen: show("operation", "putObject")},
			{Name: "encoding", Label: "Content is", Type: "options", Options: []string{"text", "base64"}, Default: "text", ShowWhen: show("operation", "putObject")},
			{Name: "contentType", Label: "Content type", Type: "string", ShowWhen: show("operation", "putObject"), Placeholder: "text/plain"},
			{Name: "method", Label: "Allow", Type: "options", Options: []string{"GET", "PUT"}, Default: "GET", ShowWhen: show("operation", "presignUrl"),
				Choices: []Choice{{Value: "GET", Label: "Downloading it (GET)"}, {Value: "PUT", Label: "Uploading it (PUT)"}}},
			{Name: "expiry", Label: "Expires after (seconds)", Type: "number", Default: defaultPresign, ShowWhen: show("operation", "presignUrl"), Description: "Up to 604,800 (7 days)."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Default: defaultStorageWait, Description: "For each request, up to 300.", Advanced: true},
		}}
}

func (storageNode) Ports(*Node) ([]string, []string) { return mainHandle, mainHandle }

func (storageNode) Check(n *Node, problem func(string, ...any)) {
	checkOption(n, "source", []string{"credential", "repository"}, problem)
	checkOption(n, "operation", storageOperations, problem)
	checkOption(n, "format", []string{"text", "base64"}, problem)
	checkOption(n, "encoding", []string{"text", "base64"}, problem)
	checkOption(n, "method", []string{"GET", "PUT"}, problem)
	if optionOr(n, "source", "credential") == "repository" {
		if paramString(n, "repository") == "" {
			problem("choose the backup repository")
		}
	} else if credentialRef(n, "credential") == "" {
		problem("choose the S3 bucket")
	}
	op := optionOr(n, "operation", "listObjects")
	if op != "listObjects" && strings.TrimSpace(paramString(n, "key")) == "" {
		problem("give the object's key")
	}
	if op == "copyObject" && strings.TrimSpace(paramString(n, "sourceKey")) == "" {
		problem("give the key of the object to copy")
	}
	if e, ok := n.Parameters["expiry"].(float64); ok && (e < 1 || e > maxPresign) {
		problem("a presigned URL lasts 1 to %d seconds", maxPresign)
	}
	if t, ok := n.Parameters["timeout"].(float64); ok && (t < 1 || t > maxStorageWait) {
		problem("a timeout is 1 to %d seconds", maxStorageWait)
	}
}

// options lists the S3 backup repositories the user may use.
func (storageNode) options(ctx context.Context, m *Module, u platform.User, in NodeOptionsInput) (NodeOptions, error) {
	if in.Parameter != "repository" {
		return NodeOptions{}, fmt.Errorf("%s has no choices to load", in.Parameter)
	}
	if m.Backups == nil {
		return NodeOptions{}, errors.New("backup repositories are not available")
	}
	r := &graphRun{m: m, actor: u}
	if !r.mayCall(ctx, u, "GET", "/api/backup-repositories") {
		return NodeOptions{Options: []Choice{}}, nil
	}
	list, err := m.Backups.List(ctx)
	if err != nil {
		return NodeOptions{}, err
	}
	return NodeOptions{Options: append([]Choice{}, list...)}, nil
}

// storageTarget is the bucket a node run works in.
type storageTarget struct {
	client *s3.Client
	// id and name are the resource's or repository's.
	id, name   string
	repository bool
	// private lets the client reach private networks: the resource was
	// saved by an administrator, or it is a backup repository.
	private bool
	// prefix is where restic keeps a backup repository's data, which the
	// node never writes to.
	prefix string
}

// bucket opens the node's bucket: its s3 resource, or a backup repository
// the run's user may use for op.
func (c *NodeCall) bucket(ctx context.Context, op string) (storageTarget, error) {
	if optionOr(c.Node, "source", "credential") != "repository" {
		res, _, err := c.Resource(ctx, "credential", "s3")
		if err != nil {
			return storageTarget{}, err
		}
		return storageTarget{client: s3Client(res.Values), id: res.ID, name: res.Name, private: res.AdminSaved}, nil
	}
	m := c.r.m
	if m.Backups == nil {
		return storageTarget{}, errors.New("backup repositories are not available")
	}
	p, err := c.Params()
	if err != nil {
		return storageTarget{}, err
	}
	ref := strings.TrimSpace(str(p["repository"]))
	if ref == "" {
		return storageTarget{}, errors.New("choose the backup repository")
	}
	u, err := c.r.integrationUser(ctx)
	if err != nil {
		return storageTarget{}, err
	}
	if !c.r.mayCall(ctx, u, "GET", "/api/backup-repositories") {
		return storageTarget{}, fmt.Errorf("%s may not use backup repositories", orName(u.Username, "whoever the run acts as"))
	}
	b, err := m.Backups.Open(ctx, ref)
	if err != nil {
		return storageTarget{}, err
	}
	client, id, name := b.Client, b.ID, b.Name
	if storageWrites(op, str(c.Node.Parameters["method"])) && strings.Trim(b.Prefix, "/") == "" {
		return storageTarget{}, fmt.Errorf("backup repository %s keeps its backups in the whole bucket, so Object Storage only reads from it", name)
	}
	switch op {
	case "putObject", "copyObject", "presignUrl":
		if op == "presignUrl" && str(c.Node.Parameters["method"]) != "PUT" {
			break
		}
		if !c.r.mayCall(ctx, u, "PUT", "/api/backup-repositories/"+id) {
			return storageTarget{}, fmt.Errorf("%s may not change backup repository %s", orName(u.Username, "whoever the run acts as"), name)
		}
	case "deleteObject":
		if !c.r.mayCall(ctx, u, "DELETE", "/api/backup-repositories/"+id) {
			return storageTarget{}, fmt.Errorf("%s may not delete from backup repository %s", orName(u.Username, "whoever the run acts as"), name)
		}
	}
	c.r.addSecret(client.SecretKey)
	return storageTarget{client: client, id: id, name: name, repository: true, private: true, prefix: strings.Trim(b.Prefix, "/")}, nil
}

// storageWrites reports whether an operation writes or deletes objects;
// a presigned PUT URL lets its holder write one.
func storageWrites(op, method string) bool {
	return op == "putObject" || op == "copyObject" || op == "deleteObject" || op == "presignUrl" && method == "PUT"
}

// guardBackups refuses to write or delete an object at or under a backup
// repository's restic prefix: its backups live there.
func (t storageTarget) guardBackups(op string, p map[string]any) error {
	if !t.repository || !storageWrites(op, cmpOr(str(p["method"]), "GET")) {
		return nil
	}
	if t.prefix == "" {
		return fmt.Errorf("backup repository %s keeps its backups in the whole bucket, so Object Storage only reads from it", t.name)
	}
	key := strings.TrimLeft(strings.TrimSpace(str(p["key"])), "/")
	if key == t.prefix || strings.HasPrefix(key, t.prefix+"/") {
		return fmt.Errorf("%s is inside %s/, where backup repository %s keeps its backups; Object Storage never writes or deletes there", key, t.prefix, t.name)
	}
	return nil
}

// s3Client is a client for an s3 resource's values.
func s3Client(v map[string]any) *s3.Client {
	get := func(k string) string { s, _ := v[k].(string); return strings.TrimSpace(s) }
	region := cmpOr(get("region"), "us-east-1")
	endpoint := cmpOr(get("endpoint"), "https://s3."+region+".amazonaws.com")
	if !strings.Contains(endpoint, "://") {
		endpoint = "https://" + endpoint
	}
	return &s3.Client{Endpoint: endpoint, Region: region, Bucket: get("bucket"), AccessKey: get("accessKeyId"), SecretKey: get("secretAccessKey"), PathStyle: v["pathStyle"] == true}
}

func (storageNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	op := optionOr(c.Node, "operation", "listObjects")
	if !slices.Contains(storageOperations, op) {
		return nil, fmt.Errorf("unknown operation %q", op)
	}
	t, err := c.bucket(ctx, op)
	if err != nil {
		return nil, err
	}
	t.client.HTTP = c.r.m.integrationHTTP(timeoutParam(c.Node, defaultStorageWait, maxStorageWait), c.r.egressDialer(ctx, endpointHost(t.client.Endpoint), t.private, 15*time.Second))
	in := c.input0()
	if len(in) == 0 {
		in = []Item{{JSON: map[string]any{}}}
	}
	out := []Item{}
	changes := 0
	for i := range in {
		p, err := c.ParamsFor(i)
		if err != nil {
			err = itemError(len(in), i, err)
			c.storageAudit(ctx, t, op, changes, err)
			return nil, err
		}
		if err := t.guardBackups(op, p); err != nil {
			err = itemError(len(in), i, err)
			c.storageAudit(ctx, t, op, changes, err)
			return nil, err
		}
		objs, err := storageOperation(ctx, t.client, op, p)
		if err != nil {
			err = itemError(len(in), i, scrubSecrets(err, t.client.SecretKey))
			c.storageAudit(ctx, t, op, changes, err)
			return nil, err
		}
		if op != "listObjects" && op != "getObject" {
			changes++
		}
		for _, o := range objs {
			out = append(out, Item{JSON: o, PairedItem: []Pair{{Item: i}}})
		}
		if len(out) > maxNodeItems {
			return nil, fmt.Errorf("the node would output more than %d items", maxNodeItems)
		}
	}
	c.storageAudit(ctx, t, op, changes, nil)
	return one(out), nil
}

// storageAudit records a node run that changed objects, or that used a
// backup repository at all.
func (c *NodeCall) storageAudit(ctx context.Context, t storageTarget, op string, n int, err error) {
	if op == "presignUrl" && str(c.Node.Parameters["method"]) != "PUT" && !t.repository {
		return
	}
	if (op == "listObjects" || op == "getObject") && !t.repository {
		return
	}
	source := "resource"
	if t.repository {
		source = "backupRepository"
	}
	c.r.changed(ctx, c, "storage."+op, t.id, err, map[string]any{"source": source, "name": t.name, "bucket": t.client.Bucket, "objects": n})
}

// storageOperation does one item's operation.
func storageOperation(ctx context.Context, client *s3.Client, op string, p map[string]any) ([]map[string]any, error) {
	key := strings.TrimSpace(str(p["key"]))
	if op != "listObjects" && key == "" {
		return nil, errors.New("give the object's key")
	}
	switch op {
	case "listObjects":
		limit := defaultStorageList
		if l, ok := num(p["limit"]); ok {
			limit = min(max(int(l), 1), maxNodeItems)
		}
		all := truth(p["returnAll"])
		if all {
			limit = maxNodeItems
		}
		out := []map[string]any{}
		token := ""
		for {
			l, err := client.ListObjects(ctx, s3.ListOptions{Prefix: str(p["prefix"]), Delimiter: str(p["delimiter"]), Token: token, Max: min(1000, limit-len(out))})
			if err != nil {
				return nil, err
			}
			for _, pr := range l.Prefixes {
				out = append(out, map[string]any{"prefix": pr})
			}
			for _, o := range l.Objects {
				out = append(out, map[string]any{"key": o.Key, "size": o.Size, "lastModified": o.LastModified.UTC().Format(time.RFC3339), "etag": o.ETag})
			}
			if l.Next == "" || len(out) >= limit {
				break
			}
			token = l.Next
		}
		if len(out) > limit {
			out = out[:limit]
		}
		return out, nil
	case "getObject":
		body, o, err := client.Open(ctx, key)
		if err != nil {
			return nil, err
		}
		defer body.Close()
		if o.Size > maxObjectRead {
			return nil, fmt.Errorf("%s is %d bytes; Get Object reads at most %d KiB, as an item holds at most 1 MiB", key, o.Size, maxObjectRead>>10)
		}
		b, err := io.ReadAll(io.LimitReader(body, maxObjectRead+1))
		if err != nil {
			return nil, err
		}
		if len(b) > maxObjectRead {
			return nil, fmt.Errorf("%s is larger than %d KiB, the most Get Object reads", key, maxObjectRead>>10)
		}
		out := map[string]any{"key": key, "size": len(b), "contentType": o.ContentType, "etag": o.ETag}
		if !o.LastModified.IsZero() {
			out["lastModified"] = o.LastModified.UTC().Format(time.RFC3339)
		}
		if str(p["format"]) == "base64" {
			out["data"], out["encoding"] = base64.StdEncoding.EncodeToString(b), "base64"
		} else {
			if !utf8.Valid(b) {
				return nil, fmt.Errorf("%s is not UTF-8 text; read it as base64", key)
			}
			out["data"], out["encoding"] = string(b), "text"
		}
		return []map[string]any{out}, nil
	case "putObject":
		content := str(p["content"])
		var b []byte
		if str(p["encoding"]) == "base64" {
			var err error
			if b, err = base64.StdEncoding.DecodeString(strings.TrimSpace(content)); err != nil {
				return nil, errors.New("the content is not base64")
			}
		} else {
			b = []byte(content)
		}
		if len(b) > maxObjectWrite {
			return nil, fmt.Errorf("Put Object writes at most %d MiB", maxObjectWrite>>20)
		}
		ctype := strings.TrimSpace(str(p["contentType"]))
		if ctype == "" {
			ctype = "application/octet-stream"
			if str(p["encoding"]) != "base64" {
				ctype = "text/plain; charset=utf-8"
			}
		}
		if strings.ContainsAny(ctype, "\r\n") {
			return nil, errors.New("the content type is one line")
		}
		if err := client.Put(ctx, key, bytes.NewReader(b), int64(len(b)), ctype); err != nil {
			return nil, err
		}
		return []map[string]any{{"key": key, "size": len(b), "contentType": ctype}}, nil
	case "copyObject":
		from := strings.TrimSpace(str(p["sourceKey"]))
		if from == "" {
			return nil, errors.New("give the key of the object to copy")
		}
		if err := client.Copy(ctx, from, key); err != nil {
			return nil, err
		}
		return []map[string]any{{"key": key, "sourceKey": from}}, nil
	case "deleteObject":
		if err := client.Delete(ctx, key); err != nil {
			return nil, err
		}
		return []map[string]any{{"key": key, "deleted": true}}, nil
	case "presignUrl":
		expiry := defaultPresign
		if e, ok := num(p["expiry"]); ok {
			expiry = int(e)
		}
		if expiry < 1 || expiry > maxPresign {
			return nil, fmt.Errorf("a presigned URL lasts 1 to %d seconds", maxPresign)
		}
		method := cmpOr(str(p["method"]), "GET")
		u, err := client.Presign(method, key, time.Duration(expiry)*time.Second)
		if err != nil {
			return nil, err
		}
		return []map[string]any{{"key": key, "method": method, "url": u, "expiresAt": time.Now().Add(time.Duration(expiry) * time.Second).UTC().Format(time.RFC3339)}}, nil
	}
	return nil, fmt.Errorf("unknown operation %q", op)
}

// endpointHost is an endpoint URL's host name, for the private-hosts list.
func endpointHost(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}
	return u.Hostname()
}
