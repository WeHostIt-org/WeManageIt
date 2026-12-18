package work

// Webhooks (WK5). A project's administrators add hooks:
//   - gitlab: GitLab sends pipeline, deployment, merge request and push
//     events; issue keys of the project in branch names, titles and commit
//     messages get those as links (refs) on the issue.
//   - generic: any system creates issues or comments, signed with
//     HMAC-SHA256 of the body (X-WMI-Signature: sha256=<hex>).
//   - outbound: the project's issue events are posted, signed the same way,
//     to an https address on the public internet.
//
// Inbound hooks never take identity from the payload: everything is done
// through Core's API as the hook's person, with their rights now. Bodies
// are bounded, each hook takes at most 60 deliveries a minute, and an
// unknown hook, a disabled one and a bad signature all answer alike.
// Secrets are sealed in the database and shown once, when made.

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

const (
	maxHooks         = 20
	maxHookBody      = 256 << 10
	hookPerMinute    = 60
	hookSecretPrefix = "wmiwh_"
)

// HookKinds are the kinds of webhook.
var HookKinds = []string{"gitlab", "generic", "outbound"}

// Hook is a project's webhook. Secret is set only in the answer that made
// or rotated it.
type Hook struct {
	ID             string     `json:"id"`
	Name           string     `json:"name"`
	Kind           string     `json:"kind"`
	URL            string     `json:"url"`
	Events         []string   `json:"events"`
	ActorID        string     `json:"actorId"`
	Enabled        bool       `json:"enabled"`
	Endpoint       string     `json:"endpoint"`
	Secret         string     `json:"secret,omitempty"`
	LastDeliveryAt *time.Time `json:"lastDeliveryAt"`
	LastStatus     string     `json:"lastStatus"`
	CreatedBy      string     `json:"createdBy"`
	CreatedAt      time.Time  `json:"createdAt"`
}

// HookInput makes or changes a hook.
type HookInput struct {
	Name    string   `json:"name"`
	Kind    string   `json:"kind"`
	URL     string   `json:"url"`
	Events  []string `json:"events"`
	ActorID string   `json:"actorId"`
	Enabled bool     `json:"enabled"`
	// Rotate makes a new secret (changes only).
	Rotate bool `json:"rotate"`
}

const hookColumns = `id::text,name,kind,url,events,actor_id,enabled,last_delivery_at,last_status,created_by,created_at`

func scanHook(row pgx.Row) (Hook, error) {
	var h Hook
	err := row.Scan(&h.ID, &h.Name, &h.Kind, &h.URL, &h.Events, &h.ActorID, &h.Enabled, &h.LastDeliveryAt, &h.LastStatus, &h.CreatedBy, &h.CreatedAt)
	if h.Events == nil {
		h.Events = []string{}
	}
	if h.Kind != "outbound" {
		h.Endpoint = "/api/work/hooks/" + h.ID
	}
	return h, err
}

func (m *Module) hookAdmin(w http.ResponseWriter, r *http.Request) (projectRow, bool) {
	p, can, err := m.project(r.Context(), m.viewer(r), r.PathValue("project"))
	if err != nil {
		fail(w, err, "Project")
		return p, false
	}
	if !can["administer"] {
		platform.Error(w, 403, "Only project administrators manage its webhooks")
		return p, false
	}
	return p, true
}

func (m *Module) listHooks(w http.ResponseWriter, r *http.Request) {
	p, ok := m.hookAdmin(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT `+hookColumns+` FROM work_hooks WHERE tenant_id=$1 AND project_id::text=$2 ORDER BY lower(name)`, tenantOf(ctx), p.ID)
	if err != nil {
		fail(w, err, "Webhooks")
		return
	}
	list, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (Hook, error) { return scanHook(row) })
	if err != nil {
		fail(w, err, "Webhooks")
		return
	}
	if list == nil {
		list = []Hook{}
	}
	platform.JSON(w, 200, list)
}

func (m *Module) checkHook(ctx context.Context, p projectRow, in HookInput) (HookInput, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "name"); err != nil || in.Name == "" {
		return in, refuse(400, "Give the webhook a name of up to 80 characters")
	}
	if !slices.Contains(HookKinds, in.Kind) {
		return in, refuse(400, "kind is gitlab, generic or outbound")
	}
	if in.Kind == "outbound" {
		u, err := url.Parse(in.URL)
		if err != nil || u.Scheme != "https" || u.Host == "" || len(in.URL) > 2000 || u.User != nil {
			return in, refuse(400, "An outbound webhook posts to an https address")
		}
		if len(in.Events) == 0 {
			return in, refuse(400, "Choose the events it posts")
		}
		for _, e := range in.Events {
			if !slices.Contains(NotifyEvents, e) {
				return in, refuse(400, "Events are "+strings.Join(NotifyEvents, ", "))
			}
		}
		in.ActorID = ""
		return in, nil
	}
	in.URL, in.Events = "", []string{}
	u, ok := m.principal(ctx, in.ActorID)
	if !ok || !Evaluate(m.viewerOf(ctx, u), p.LeadID, p.rules)["create"] {
		return in, refuse(400, "Choose a person who may create issues in this project; the webhook acts as them")
	}
	return in, nil
}

func newHookSecret() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hookSecretPrefix + hex.EncodeToString(b)
}

func (m *Module) createHook(w http.ResponseWriter, r *http.Request) {
	p, ok := m.hookAdmin(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	var in HookInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if in.Kind != "outbound" && in.ActorID == "" {
		// Nobody chosen: the administrator adding it.
		in.ActorID = m.viewer(r).UserID
	}
	in, err := m.checkHook(ctx, p, in)
	if err != nil {
		fail(w, err, "Webhook")
		return
	}
	if m.Vault == nil {
		platform.Error(w, 503, "Webhooks need the secret store")
		return
	}
	secret, id := newHookSecret(), platform.ID()
	v := m.viewer(r)
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM work_hooks WHERE tenant_id=$1 AND project_id::text=$2`, tenantOf(ctx), p.ID).Scan(&n); err != nil {
			return err
		}
		if n >= maxHooks {
			return refuse(409, fmt.Sprintf("A project has at most %d webhooks", maxHooks))
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_hooks(tenant_id,id,project_id,name,kind,url,events,actor_id,enabled,secret,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`,
			tenantOf(ctx), id, p.ID, in.Name, in.Kind, in.URL, in.Events, in.ActorID, in.Enabled, m.Vault.Seal(secret), v.Name); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.hook.create", p.Key+" "+in.Name, "success", nil, map[string]any{"kind": in.Kind, "enabled": in.Enabled})
	})
	if err != nil {
		fail(w, err, "Webhook")
		return
	}
	h, _ := scanHook(m.DB.QueryRow(ctx, `SELECT `+hookColumns+` FROM work_hooks WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id))
	h.Secret = secret
	platform.JSON(w, 201, h)
}

func (m *Module) updateHook(w http.ResponseWriter, r *http.Request) {
	p, ok := m.hookAdmin(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	cur, err := scanHook(m.DB.QueryRow(ctx, `SELECT `+hookColumns+` FROM work_hooks WHERE tenant_id=$1 AND project_id::text=$2 AND id::text=$3`, tenantOf(ctx), p.ID, r.PathValue("id")))
	if err != nil {
		fail(w, errNotFound, "Webhook")
		return
	}
	var in HookInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Kind = cur.Kind
	if in, err = m.checkHook(ctx, p, in); err != nil {
		fail(w, err, "Webhook")
		return
	}
	secret := ""
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE work_hooks SET name=$3,url=$4,events=$5,actor_id=$6,enabled=$7 WHERE tenant_id=$1 AND id::text=$2`,
			tenantOf(ctx), cur.ID, in.Name, in.URL, in.Events, in.ActorID, in.Enabled); err != nil {
			return err
		}
		if in.Rotate && m.Vault != nil {
			secret = newHookSecret()
			if _, err := tx.Exec(ctx, `UPDATE work_hooks SET secret=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), cur.ID, m.Vault.Seal(secret)); err != nil {
				return err
			}
		}
		return platform.AuditTx(ctx, tx, r, "work.hook.update", p.Key+" "+in.Name, "success", map[string]any{"enabled": cur.Enabled}, map[string]any{"enabled": in.Enabled, "rotated": in.Rotate})
	})
	if err != nil {
		fail(w, err, "Webhook")
		return
	}
	h, _ := scanHook(m.DB.QueryRow(ctx, `SELECT `+hookColumns+` FROM work_hooks WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), cur.ID))
	h.Secret = secret
	platform.JSON(w, 200, h)
}

// deleteHook removes a webhook: a connection's settings, not a document.
func (m *Module) deleteHook(w http.ResponseWriter, r *http.Request) {
	p, ok := m.hookAdmin(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		var name string
		if err := tx.QueryRow(ctx, `DELETE FROM work_hooks WHERE tenant_id=$1 AND project_id::text=$2 AND id::text=$3 RETURNING name`, tenantOf(ctx), p.ID, r.PathValue("id")).Scan(&name); err != nil {
			return errNotFound
		}
		return platform.AuditTx(ctx, tx, r, "work.hook.delete", p.Key+" "+name, "success", nil, nil)
	})
	if err != nil {
		fail(w, err, "Webhook")
		return
	}
	w.WriteHeader(204)
}

func sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// receiveHook takes a delivery to an inbound hook. It is public: the
// secret is the only credential.
func (m *Module) receiveHook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	refused := func() { platform.Error(w, 404, "Not found") }
	id := r.PathValue("id")
	if !uuidPattern.MatchString(id) || m.Vault == nil {
		refused()
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxHookBody+1))
	if err != nil || len(body) > maxHookBody {
		platform.Error(w, 413, "A delivery is at most 256 KB")
		return
	}
	var h Hook
	var sealed, projectID string
	err = m.DB.QueryRow(ctx, `SELECT `+hookColumns+`,secret,project_id::text FROM work_hooks WHERE tenant_id=$1 AND id::text=$2 AND enabled AND kind<>'outbound'`, tenantOf(ctx), id).
		Scan(&h.ID, &h.Name, &h.Kind, &h.URL, &h.Events, &h.ActorID, &h.Enabled, &h.LastDeliveryAt, &h.LastStatus, &h.CreatedBy, &h.CreatedAt, &sealed, &projectID)
	if err != nil {
		refused()
		return
	}
	secret, err := m.Vault.Open(sealed)
	if err != nil {
		refused()
		return
	}
	switch h.Kind {
	case "gitlab":
		if !hmac.Equal([]byte(r.Header.Get("X-Gitlab-Token")), []byte(secret)) {
			refused()
			return
		}
	default:
		if !hmac.Equal([]byte(r.Header.Get("X-WMI-Signature")), []byte(sign(secret, body))) {
			refused()
			return
		}
	}
	if err := m.allow(ctx, "hook:"+h.ID, "hook", hookPerMinute); err != nil {
		fail(w, err, "Webhook")
		return
	}
	status, answer := m.deliverHook(ctx, h, projectID, r.Header.Get("X-Gitlab-Event"), body)
	_, _ = m.DB.Exec(ctx, `UPDATE work_hooks SET last_delivery_at=now(),last_status=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), h.ID, Cut(answer, 200))
	if status >= 300 {
		platform.Error(w, status, answer)
		return
	}
	platform.JSON(w, status, map[string]string{"result": answer})
}

// asPerson is a request that calls Core's API as a person.
func (m *Module) asPerson(ctx context.Context, userID string) (*http.Request, bool) {
	u, ok := m.principal(ctx, userID)
	if !ok {
		return nil, false
	}
	actx := platform.WithUser(platform.WithoutFlowRun(context.WithoutCancel(ctx)), u)
	r, _ := http.NewRequestWithContext(actx, "POST", "http://core/api/work", nil)
	return r, true
}

// GenericDelivery is what a generic hook takes.
type GenericDelivery struct {
	// Action is create or comment.
	Action      string   `json:"action"`
	Issue       string   `json:"issue"`
	TypeID      string   `json:"typeId"`
	Summary     string   `json:"summary"`
	Description string   `json:"description"`
	Priority    string   `json:"priority"`
	Labels      []string `json:"labels"`
	Body        string   `json:"body"`
}

func (m *Module) deliverHook(ctx context.Context, h Hook, projectID, gitlabEvent string, body []byte) (int, string) {
	r, ok := m.asPerson(ctx, h.ActorID)
	if !ok {
		return 409, "The webhook's person may no longer act here"
	}
	var key string
	_ = m.DB.QueryRow(ctx, `SELECT key FROM work_projects WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), projectID).Scan(&key)
	if h.Kind == "gitlab" {
		n, err := m.gitlabEvent(r.Context(), r, key, gitlabEvent, body)
		if err != nil {
			return 400, err.Error()
		}
		return 200, fmt.Sprintf("linked %d issues", n)
	}
	var d GenericDelivery
	if err := json.Unmarshal(body, &d); err != nil {
		return 400, "The body is JSON: action create or comment"
	}
	switch d.Action {
	case "create":
		in := map[string]any{"projectId": projectID, "typeId": d.TypeID, "summary": d.Summary, "description": d.Description, "labels": d.Labels}
		if d.Priority != "" {
			in["priority"] = d.Priority
		}
		if d.TypeID == "" {
			var typeID string
			_ = m.DB.QueryRow(ctx, `SELECT id::text FROM work_issue_types WHERE tenant_id=$1 AND level=0 AND NOT archived ORDER BY position LIMIT 1`, tenantOf(ctx)).Scan(&typeID)
			in["typeId"] = typeID
		}
		code, b, err := m.callJSON(r.Context(), r, "POST", "/api/work/issues", in)
		if err != nil || code >= 300 {
			return 400, "The issue was not created: " + apiMessage(b)
		}
		var out struct {
			Key string `json:"key"`
		}
		_ = json.Unmarshal(b, &out)
		return 201, "created " + out.Key
	case "comment":
		if !strings.HasPrefix(strings.ToUpper(d.Issue), key+"-") {
			return 400, "comment names an issue of this project, such as " + key + "-1"
		}
		code, b, err := m.callJSON(r.Context(), r, "POST", "/api/work/issues/"+url.PathEscape(d.Issue)+"/comments", map[string]any{"body": d.Body, "visibility": "internal"})
		if err != nil || code >= 300 {
			return 400, "The comment was not added: " + apiMessage(b)
		}
		return 201, "commented on " + strings.ToUpper(d.Issue)
	}
	return 400, "action is create or comment"
}

func apiMessage(b []byte) string {
	var e struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(b, &e)
	return Cut(e.Error, 200)
}

// gitlabEvent links a GitLab event to the project's issues it names.
func (m *Module) gitlabEvent(ctx context.Context, r *http.Request, key, event string, body []byte) (int, error) {
	var e struct {
		ObjectKind string `json:"object_kind"`
		Ref        string `json:"ref"`
		Project    struct {
			WebURL string `json:"web_url"`
		} `json:"project"`
		ObjectAttributes struct {
			ID     int64  `json:"id"`
			IID    int64  `json:"iid"`
			Title  string `json:"title"`
			Ref    string `json:"ref"`
			Status string `json:"status"`
			URL    string `json:"url"`
			Source string `json:"source_branch"`
		} `json:"object_attributes"`
		Commits []struct {
			ID      string `json:"id"`
			Message string `json:"message"`
			URL     string `json:"url"`
		} `json:"commits"`
		// Deployment events.
		DeploymentID  int64  `json:"deployment_id"`
		Status        string `json:"status"`
		Environment   string `json:"environment"`
		DeployableURL string `json:"deployable_url"`
		CommitTitle   string `json:"commit_title"`
		Commit        struct {
			Message string `json:"message"`
		} `json:"commit"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return 0, fmt.Errorf("the body is not a GitLab event")
	}
	keys := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(key) + `-[0-9]{1,9}\b`)
	type ref struct{ kind, ref, title, url, text string }
	var refs []ref
	a := e.ObjectAttributes
	switch e.ObjectKind {
	case "pipeline":
		refs = append(refs, ref{"pipeline", strconv.FormatInt(a.ID, 10), "Pipeline " + strconv.FormatInt(a.ID, 10) + " " + a.Status, e.Project.WebURL + "/-/pipelines/" + strconv.FormatInt(a.ID, 10), a.Ref + " " + e.Commit.Message})
	case "deployment":
		refs = append(refs, ref{"deployment", strconv.FormatInt(e.DeploymentID, 10), "Deployment to " + e.Environment + " " + e.Status, e.DeployableURL, e.Ref + " " + e.CommitTitle})
	case "merge_request":
		refs = append(refs, ref{"merge_request", strconv.FormatInt(a.IID, 10), "!" + strconv.FormatInt(a.IID, 10) + " " + a.Title, a.URL, a.Title + " " + a.Source})
	case "push":
		branch := strings.TrimPrefix(e.Ref, "refs/heads/")
		refs = append(refs, ref{"branch", branch, branch, e.Project.WebURL + "/-/tree/" + url.PathEscape(branch), branch})
		for i, c := range e.Commits {
			if i >= 20 {
				break
			}
			first, _, _ := strings.Cut(c.Message, "\n")
			refs = append(refs, ref{"commit", Cut(c.ID, 40), Cut(c.ID, 8) + " " + first, c.URL, c.Message})
		}
	default:
		return 0, nil
	}
	linked := map[string]bool{}
	for _, x := range refs {
		u, err := url.Parse(x.url)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
			x.url = ""
		}
		for _, k := range keys.FindAllString(Cut(x.text, 5000), 20) {
			k = strings.ToUpper(k)
			code, _, err := m.callJSON(ctx, r, "POST", "/api/work/issues/"+url.PathEscape(k)+"/refs",
				map[string]any{"kind": x.kind, "ref": Cut(x.ref, 300), "title": Cut(x.title, 300), "url": Cut(x.url, 2000)})
			if err == nil && code < 300 {
				linked[k] = true
			}
		}
	}
	return len(linked), nil
}

// postHooks posts an issue event to the project's outbound hooks that
// take it, signed, after the change committed.
func (m *Module) postHooks(ctx context.Context, projectID, event string, data map[string]any) {
	if m.Vault == nil {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text,url,secret FROM work_hooks WHERE tenant_id=$1 AND project_id::text=$2 AND kind='outbound' AND enabled AND $3=ANY(events)`,
		tenantOf(ctx), projectID, event)
	if err != nil {
		return
	}
	type out struct{ id, url, secret string }
	var list []out
	for rows.Next() {
		var o out
		if rows.Scan(&o.id, &o.url, &o.secret) == nil {
			list = append(list, o)
		}
	}
	rows.Close()
	if len(list) == 0 {
		return
	}
	payload := map[string]any{"event": "work.issue." + event, "at": m.now().UTC().Format(time.RFC3339), "issue": data}
	body, _ := json.Marshal(payload)
	t := tenantOf(ctx)
	go func() {
		c := context.WithoutCancel(ctx)
		for _, o := range list {
			secret, err := m.Vault.Open(o.secret)
			status := "sent"
			if err == nil {
				err = postBody(c, o.url, body, map[string]string{"X-WMI-Signature": sign(secret, body), "X-WMI-Event": "work.issue." + event})
			}
			if err != nil {
				status = Cut(err.Error(), 200)
				slog.Warn("work: outbound webhook failed", "hook", o.id, "error", err)
			}
			_, _ = m.DB.Exec(c, `UPDATE work_hooks SET last_delivery_at=now(),last_status=$3 WHERE tenant_id=$1 AND id::text=$2`, t, o.id, status)
		}
	}()
}
