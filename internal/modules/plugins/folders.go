package plugins

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
	"wemanageit/internal/secretscan"
)

// ServerFiles reads and writes a server's files for the folders an API 20
// plugin's connection names (pluginkit/folders.go). The files module
// answers it, checking the server's own switches.
type ServerFiles interface {
	PluginList(ctx context.Context, server, dir string) ([]hostinfo.Entry, error)
	PluginRead(ctx context.Context, server, path string) (content []byte, sha256 string, err error)
	PluginWrite(ctx context.Context, server, path string, content []byte, expect, mode, backup string) error
}

// FolderFile is a file in a plugin's folder.
type FolderFile struct {
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

var (
	fileSHA   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	fileModes = []string{"", "0600", "0640", "0644"}
)

// folderAllowed says whether a run may use the connection's folders: an
// administrator calling, or background work of an instance connection.
// Reading a server's files is an administrator's, so scopes, workspaces'
// connections and public requests never do.
func folderAllowed(inv invocation) error {
	switch {
	case inv.Hook != nil || inv.Nobody || inv.Purpose == "work" || inv.Purpose == "webhook":
		return errors.New("files are not for public requests")
	case inv.Owner != "":
		return errors.New("a workspace's connection may not use a server's files")
	case inv.Scope != nil:
		return errors.New("files are not for a workspace's view of a connection")
	case inv.Login || inv.Console || inv.Contribution != "":
		return errors.New("files need an administrator calling")
	case inv.Caller != nil:
		if inv.Caller.Role != "admin" {
			return fmt.Errorf("files need an administrator; this call is for a %s", inv.Caller.Role)
		}
		return nil
	case inv.ForCore, inv.Background == "schedule", inv.Background == "poll", inv.Background == "job":
		return nil
	}
	return errors.New("files need an administrator calling, or a schedule, poll or job")
}

// folderFiles answers files.list, files.read and files.write (API 20).
func (m *Module) folderFiles(ctx context.Context, inv invocation, c hostCall, need func(string) error) (any, error) {
	if inv.Plugin.API < 20 {
		return nil, fmt.Errorf("%s needs plugin API 20", c.Fn)
	}
	if err := need("files"); err != nil {
		return nil, err
	}
	f, ok := inv.Plugin.FolderOf(c.str(0))
	if !ok {
		return nil, fmt.Errorf("%s: %q is not one of the connection's folders", c.Fn, c.str(0))
	}
	if err := folderAllowed(inv); err != nil {
		return nil, fmt.Errorf("%s: %w", c.Fn, err)
	}
	if m.Host.Files == nil {
		return nil, errors.New("Server files are unavailable")
	}
	p, values, err := m.Plugin(ctx, inv.Plugin.ID)
	if err != nil {
		return nil, err
	}
	if p.Manifest.Connection.Multiple {
		if values, _, err = m.connectionValues(ctx, &p, inv.Connection); err != nil {
			return nil, err
		}
	}
	server, raw := strings.TrimSpace(values[f.Server]), strings.TrimSpace(values[f.Path])
	if server == "" || raw == "" {
		return nil, fmt.Errorf("%s is not set for this connection", f.Label)
	}
	at, err := pluginkit.CleanFolderPath(f, raw)
	if err != nil {
		return nil, err
	}
	switch c.Fn {
	case "files.list":
		if f.File {
			return nil, fmt.Errorf("%s is one file; read it", f.Label)
		}
		list, err := m.Host.Files.PluginList(ctx, server, at)
		if err != nil {
			return nil, err
		}
		out := []FolderFile{}
		for _, e := range list {
			if _, err := f.FileIn(at, e.Name, false); err == nil {
				out = append(out, FolderFile{Name: e.Name, Size: e.Size, Modified: e.Modified.UTC().Format("2006-01-02T15:04:05Z")})
			}
		}
		return out, nil
	case "files.read":
		full, err := f.FileIn(at, c.str(1), false)
		if err != nil {
			return nil, err
		}
		content, sum, err := m.Host.Files.PluginRead(ctx, server, full)
		var h *hostinfo.Error
		if errors.As(err, &h) && h.Status == 404 {
			return nil, nil
		}
		if err != nil {
			return nil, err
		}
		if !utf8.Valid(content) {
			return nil, fmt.Errorf("%s is not text", full)
		}
		return map[string]any{"content": string(content), "sha256": sum}, nil
	}
	full, err := f.FileIn(at, c.str(1), true)
	if err != nil {
		return nil, err
	}
	// A write runs only inside an action whose guards Core checked for the
	// person calling, and who holds the folder's own right as well.
	if !inv.Holds || inv.Caller == nil || inv.Caller.ID == "" {
		return nil, errors.New("files.write is for guarded actions a person calls")
	}
	right, _ := inv.Plugin.RightOf(f.Write)
	if m.Host.HoldsRight == nil || !m.Host.HoldsRight(ctx, inv.Caller.ID, pluginkit.RightName(inv.Plugin.ID, f.Write)) {
		return nil, fmt.Errorf("Writing %s needs the %s right (%s)", f.Label, right.Label, pluginkit.RightName(inv.Plugin.ID, f.Write))
	}
	var content *string
	if err := c.arg(2, &content); err != nil || content == nil {
		return nil, errors.New("files.write needs the file's content as text")
	}
	var o struct {
		Expect string `json:"expect"`
		Mode   string `json:"mode"`
		Backup bool   `json:"backup"`
	}
	if err := c.arg(3, &o); err != nil {
		return nil, err
	}
	if o.Expect != "" && !fileSHA.MatchString(o.Expect) {
		return nil, errors.New("files.write: expect is the SHA-256 files.read returned")
	}
	if !slices.Contains(fileModes, o.Mode) {
		return nil, errors.New("files.write: mode is 0600, 0640 or 0644")
	}
	if o.Mode == "" {
		o.Mode = "0640"
	}
	backup := ""
	if o.Backup {
		backup = path.Join(path.Dir(full), path.Base(full)+".wmi-backup")
	}
	h := sha256.Sum256([]byte(*content))
	sum := hex.EncodeToString(h[:])
	err = m.Host.Files.PluginWrite(ctx, server, full, []byte(*content), o.Expect, o.Mode, backup)
	// Core records the write itself, with digests only: a plugin's own
	// audit entry could leave it out, and content may hold secrets.
	entry := platform.AuditEntry{Actor: inv.Caller.Username, ActorID: inv.Caller.ID, Action: "plugin." + inv.Plugin.ID + ".files.write",
		Resource: server + ":" + full, Outcome: "success", Details: map[string]any{"folder": f.ID, "connection": inv.Connection, "before": o.Expect, "after": sum, "backup": backup}}
	if err != nil {
		entry.Outcome = truncate("failure: "+err.Error(), 300)
	}
	if aerr := platform.WriteAudit(context.WithoutCancel(ctx), m.DB, entry); aerr != nil && err == nil {
		return nil, fmt.Errorf("The file was written, but the audit trail could not record it: %w", aerr)
	}
	if err != nil {
		return nil, err
	}
	return map[string]string{"sha256": sum}, nil
}

// PluginTool is a tool of an installed plugin (pluginkit/tools.go), with
// the connections it can answer for.
type PluginTool struct {
	Plugin      string            `json:"plugin"`
	PluginName  string            `json:"pluginName"`
	ID          string            `json:"id"`
	Label       string            `json:"label"`
	Description string            `json:"description"`
	Inputs      []pluginkit.Field `json:"inputs"`
	Connections []ConnectionRef   `json:"connections"`
}

// ToolInput runs a tool: its inputs, and for a plugin with several
// connections which one.
type ToolInput struct {
	Args       map[string]any `json:"args"`
	Connection string         `json:"connection,omitempty"`
	Scope      string         `json:"scope,omitempty"`
}

func (m *Module) registerTools(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/plugins/tools", m.listTools)
	mux.HandleFunc("POST /api/plugins/{id}/tools/{tool}", m.runTool)
}

func (m *Module) listTools(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	list, conns, err := m.extended(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not load the plugins' tools")
		return
	}
	out := []PluginTool{}
	for _, p := range list {
		for _, t := range p.Manifest.Tools() {
			in := t.Inputs
			if in == nil {
				in = []pluginkit.Field{}
			}
			out = append(out, PluginTool{Plugin: p.ID, PluginName: p.Manifest.Name, ID: t.ID, Label: t.Label, Description: t.Description, Inputs: in, Connections: conns[p.ID]})
		}
	}
	platform.JSON(w, 200, out)
}

// toolLimit is how many tools one person may run in any minute, by whatever
// client and on whichever Core (AI clients have their own limit as well),
// and toolAnswer how much one may answer: each run starts a plugin and asks
// its service.
const (
	toolLimit  = 60
	toolAnswer = 1 << 20
)

const toolSchema = `CREATE TABLE IF NOT EXISTS plugin_tool_runs(user_id text NOT NULL,at timestamptz NOT NULL DEFAULT clock_timestamp());
CREATE INDEX IF NOT EXISTS plugin_tool_runs_user ON plugin_tool_runs(user_id,at);`

// allowTool counts a person's run and says whether it is within the limit.
// The runs of the last minute are kept in the database, which every Core
// shares.
func (m *Module) allowTool(ctx context.Context, user string) (ok bool, err error) {
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext(current_schema() || ':wmi.plugins.tools:' || $1))`, user); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM plugin_tool_runs WHERE user_id=$1 AND at<=clock_timestamp()-interval '1 minute'`, user); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO plugin_tool_runs(user_id) SELECT $1::text WHERE (SELECT count(*) FROM plugin_tool_runs WHERE user_id=$1)<$2`, user, toolLimit)
		ok = err == nil && tag.RowsAffected() == 1
		return err
	})
	return ok, err
}

// maskTool hides secrets in a tool's answer, its error and its logs: its
// readers may be AI clients, and an error may repeat what a service said.
// A tool hands out no files or revealed secrets.
func maskTool(res Result) Result {
	if res.File != nil || res.Secret != "" {
		return Result{Error: "A tool cannot hand out files or secrets"}
	}
	if len(res.Result) > toolAnswer {
		return Result{Error: "The tool answered more than 1 MiB; ask for less"}
	}
	res.Error, res.Logs = secretscan.Mask(res.Error, true), secretscan.Mask(res.Logs, true)
	if len(res.Result) > 0 {
		clean := json.RawMessage(secretscan.Mask(string(res.Result), true))
		if !json.Valid(clean) {
			return Result{Error: "The tool's answer could not be read safely"}
		}
		res.Result = clean
	}
	return res
}

// toolKey marks a request call serves for runTool.
type toolKey struct{}

func isTool(ctx context.Context) bool { on, _ := ctx.Value(toolKey{}).(bool); return on }

// runTool runs a tool's read handler as the plugin's page would: call checks
// who asks, the connection and the handler's guards. Only the tool's declared
// inputs reach it, and the run is held to reading (invocation.Tool).
func (m *Module) runTool(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if ok, err := m.allowTool(r.Context(), platform.CurrentUser(r).ID); err != nil {
		platform.Error(w, 503, "Could not check how many tools you ran; try again")
		return
	} else if !ok {
		platform.Error(w, http.StatusTooManyRequests, "That is more than 60 tool runs in a minute; try again shortly")
		return
	}
	var in ToolInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, _, err := m.Plugin(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	t, ok := p.Manifest.ToolOf(r.PathValue("tool"))
	if !ok {
		platform.Error(w, 404, fmt.Sprintf("%s has no tool %q", p.Manifest.Name, r.PathValue("tool")))
		return
	}
	args, err := t.CheckInput(in.Args)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	raw, err := json.Marshal(CallInput{Args: args, Connection: in.Connection, Scope: in.Scope})
	if err != nil {
		platform.Error(w, 400, "The inputs are not valid")
		return
	}
	call := r.Clone(context.WithValue(r.Context(), toolKey{}, true))
	call.Body, call.ContentLength = io.NopCloser(bytes.NewReader(raw)), int64(len(raw))
	call.SetPathValue("id", p.ID)
	call.SetPathValue("handler", t.Handler)
	m.call(w, call)
}
