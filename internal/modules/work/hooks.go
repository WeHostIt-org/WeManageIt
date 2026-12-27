package work

// Webhooks (WK5). A project's administrators add hooks:
//   - gitlab and github: the forge sends pipeline, deployment, merge
//     request and push events; issue keys of the project in branch names,
//     titles and commit messages get those as links (refs) on the issue, and
//     the project's rules may move it (dev.go).
//   - generic: any system creates issues or comments, signed with
//     HMAC-SHA256 of "<timestamp>.<body>" (X-WMI-Signature: sha256=<hex>,
//     X-WMI-Timestamp: Unix seconds, X-WMI-Delivery: a unique ID).
//     Deliveries older than 5 minutes, and repeated delivery IDs, are
//     refused.
//   - outbound: the project's issue events are posted, signed the same way,
//     to an https address on the public internet, through the queue of
//     actions with retries and back-off.
//
// Inbound hooks never take identity from the payload: everything is done
// through Core's API as the hook's person, with their rights now. Bodies
// are bounded, each hook takes at most 60 deliveries a minute, and an
// unknown hook, a disabled one and a bad signature all answer alike.
// Secrets are sealed in the database, bound to the hook and their purpose,
// and shown once, when made. A hook acts as its creator unless an
// instance administrator chose someone else; its changes are marked
// work.hook:<id> in audit and history.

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
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

const (
	maxHooks         = 20
	maxHookBody      = 256 << 10
	hookPerMinute    = 60
	hookSecretPrefix = "wmiwh_"
	// hookWindow is how old a signed delivery may be, and how long its ID
	// is remembered.
	hookWindow = 5 * time.Minute
	// maxHookKeys is how many distinct issues one GitLab delivery links.
	maxHookKeys = 20
	// hookSealPurpose binds sealed secrets to webhooks.
	hookSealPurpose = "work.hook"
)

// HookKinds are the kinds of webhook.
var HookKinds = []string{"gitlab", "github", "generic", "outbound"}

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
	// SourceID is the Git connection of Delivery Metrics whose events it
	// takes, instead of deliveries of its own; SourceName is empty when
	// the connection was removed.
	SourceID   string `json:"sourceId"`
	SourceName string `json:"sourceName"`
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
	// SourceID takes the events of a Git connection of Delivery Metrics
	// (additions only; instance administrators).
	SourceID string `json:"sourceId"`
}

const hookColumns = `id::text,name,kind,url,events,actor_id,enabled,last_delivery_at,last_status,created_by,created_at,COALESCE(source_id::text,'')`

// fields are where hookColumns are read into.
func (h *Hook) fields() []any {
	return []any{&h.ID, &h.Name, &h.Kind, &h.URL, &h.Events, &h.ActorID, &h.Enabled, &h.LastDeliveryAt, &h.LastStatus, &h.CreatedBy, &h.CreatedAt, &h.SourceID}
}

func scanHook(row pgx.Row) (Hook, error) {
	var h Hook
	err := row.Scan(h.fields()...)
	if h.Events == nil {
		h.Events = []string{}
	}
	if h.Kind != "outbound" && h.SourceID == "" {
		h.Endpoint = "/hooks/work/" + h.ID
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
	m.nameSources(ctx, list)
	platform.JSON(w, 200, list)
}

func (m *Module) checkHook(ctx context.Context, p projectRow, caller Viewer, in HookInput, current string) (HookInput, error) {
	var err error
	if in.Name, err = line(in.Name, 80, "name"); err != nil || in.Name == "" {
		return in, refuse(400, "Give the webhook a name of up to 80 characters")
	}
	if !slices.Contains(HookKinds, in.Kind) {
		return in, refuse(400, "kind is gitlab, github, generic or outbound")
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
	if in.ActorID != caller.UserID && in.ActorID != current && !caller.Admin {
		return in, refuse(403, "A webhook acts as you; only instance administrators choose someone else")
	}
	u, ok := m.principal(ctx, in.ActorID)
	if !ok {
		return in, refuse(400, "Choose a person who may create issues in this project; the webhook acts as them")
	}
	can := Evaluate(m.viewerOf(ctx, u), p.LeadID, p.rules)
	if (in.Kind == "gitlab" || in.Kind == "github") && !can["edit"] {
		return in, refuse(400, "Git events link issues: the person the webhook acts as needs to edit issues in this project")
	}
	if in.Kind == "generic" && !can["create"] {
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
	if in.SourceID != "" {
		if !m.viewer(r).Admin {
			platform.Error(w, 403, "Only instance administrators connect a project to a Git connection of Delivery Metrics")
			return
		}
		sources, err := m.gitSources(ctx)
		if err != nil {
			fail(w, err, "Git connections")
			return
		}
		s, ok := sources[in.SourceID]
		if !ok {
			platform.Error(w, 400, "Choose a GitLab or GitHub source of Delivery Metrics")
			return
		}
		in.Kind = s.Kind
	}
	in, err := m.checkHook(ctx, p, m.viewer(r), in, "")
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
		if in.SourceID != "" {
			var taken bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM work_hooks WHERE tenant_id=$1 AND project_id::text=$2 AND source_id::text=$3)`, tenantOf(ctx), p.ID, in.SourceID).Scan(&taken); err != nil {
				return err
			}
			if taken {
				return refuse(409, "This project already takes that connection's events")
			}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO work_hooks(tenant_id,id,project_id,name,kind,url,events,actor_id,enabled,secret,created_by,source_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,NULLIF($12,'')::uuid)`,
			tenantOf(ctx), id, p.ID, in.Name, in.Kind, in.URL, in.Events, in.ActorID, in.Enabled, m.Vault.SealFor(hookSealPurpose, id, secret), v.Name, in.SourceID); err != nil {
			return err
		}
		return platform.AuditTx(ctx, tx, r, "work.hook.create", p.Key+" "+in.Name, "success", nil, map[string]any{"kind": in.Kind, "enabled": in.Enabled, "source": in.SourceID})
	})
	if err != nil {
		fail(w, err, "Webhook")
		return
	}
	h, _ := scanHook(m.DB.QueryRow(ctx, `SELECT `+hookColumns+` FROM work_hooks WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), id))
	if h.SourceID == "" {
		h.Secret = secret
	}
	one := []Hook{h}
	m.nameSources(ctx, one)
	platform.JSON(w, 201, one[0])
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
	if cur.SourceID != "" && in.Rotate {
		platform.Error(w, 400, "This webhook has no secret of its own: its events come from Delivery Metrics")
		return
	}
	if in, err = m.checkHook(ctx, p, m.viewer(r), in, cur.ActorID); err != nil {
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
			if _, err := tx.Exec(ctx, `UPDATE work_hooks SET secret=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), cur.ID, m.Vault.SealFor(hookSealPurpose, cur.ID, secret)); err != nil {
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
	one := []Hook{h}
	m.nameSources(ctx, one)
	platform.JSON(w, 200, one[0])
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

// sign is the signature of a delivery made at ts (Unix seconds).
func sign(secret, ts string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(ts + "."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

// openSecret opens a hook's sealed secret, sealing it again bound to the
// hook when it was sealed before secrets were bound.
func (m *Module) openSecret(ctx context.Context, hookID, sealed string) (string, error) {
	secret, legacy, err := m.Vault.OpenFor(hookSealPurpose, hookID, sealed)
	if err == nil && legacy {
		_, _ = m.DB.Exec(ctx, `UPDATE work_hooks SET secret=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), hookID, m.Vault.SealFor(hookSealPurpose, hookID, secret))
	}
	return secret, err
}

// fresh says whether a signed delivery's timestamp is within the window.
func (m *Module) fresh(ts string) bool {
	n, err := strconv.ParseInt(ts, 10, 64)
	if err != nil {
		return false
	}
	d := m.now().Sub(time.Unix(n, 0))
	return d < hookWindow && d > -hookWindow
}

// firstDelivery remembers a delivery ID for the window and says whether
// it is new.
func (m *Module) firstDelivery(ctx context.Context, hookID, delivery string) bool {
	if delivery == "" || len(delivery) > 200 {
		return false
	}
	tag, err := m.DB.Exec(ctx, `INSERT INTO work_hook_seen(tenant_id,hook_id,delivery) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, tenantOf(ctx), hookID, delivery)
	return err == nil && tag.RowsAffected() == 1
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
	var t int64
	// The hook's own row says which tenant it is in, whatever the address.
	err = m.DB.QueryRow(tenant.With(ctx, tenant.Platform), `SELECT `+hookColumns+`,secret,project_id::text,tenant_id FROM work_hooks WHERE id::text=$1 AND enabled AND kind<>'outbound' AND source_id IS NULL`, id).
		Scan(append(h.fields(), &sealed, &projectID, &t)...)
	if err != nil {
		refused()
		return
	}
	ctx = tenant.With(ctx, tenant.ID(t))
	secret, err := m.openSecret(ctx, h.ID, sealed)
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
		// GitLab names each event; a repeated one is taken once.
		if uuid := r.Header.Get("X-Gitlab-Event-UUID"); uuid != "" && !m.firstDelivery(ctx, h.ID, "gitlab:"+uuid) {
			platform.Error(w, 409, "This delivery was already taken")
			return
		}
	case "github":
		// The body signed with the secret, as GitHub, Gitea and Forgejo do.
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		if !hmac.Equal([]byte(r.Header.Get("X-Hub-Signature-256")), []byte("sha256="+hex.EncodeToString(mac.Sum(nil)))) {
			refused()
			return
		}
		if d := r.Header.Get("X-GitHub-Delivery"); !m.firstDelivery(ctx, h.ID, "github:"+d) {
			platform.Error(w, 409, "This delivery was already taken, or has no ID")
			return
		}
	default:
		ts := r.Header.Get("X-WMI-Timestamp")
		if !hmac.Equal([]byte(r.Header.Get("X-WMI-Signature")), []byte(sign(secret, ts, body))) || !m.fresh(ts) {
			refused()
			return
		}
		delivery := r.Header.Get("X-WMI-Delivery")
		if delivery == "" {
			delivery = "sig:" + r.Header.Get("X-WMI-Signature")
		}
		if !m.firstDelivery(ctx, h.ID, delivery) {
			platform.Error(w, 409, "This delivery was already taken")
			return
		}
	}
	if err := m.allow(ctx, "hook:"+h.ID, "hook", hookPerMinute); err != nil {
		fail(w, err, "Webhook")
		return
	}
	status, answer := m.deliverHook(ctx, h, projectID, r.Header.Get("X-GitHub-Event"), body)
	_, _ = m.DB.Exec(ctx, `UPDATE work_hooks SET last_delivery_at=now(),last_status=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), h.ID, Cut(answer, 200))
	if status >= 300 {
		platform.Error(w, status, answer)
		return
	}
	platform.JSON(w, status, map[string]string{"result": answer})
}

// asPerson is a request that calls Core's API as a person, on behalf of
// an automation named in audit and history.
func (m *Module) asPerson(ctx context.Context, userID, source string) (*http.Request, bool) {
	u, ok := m.principal(ctx, userID)
	if !ok {
		return nil, false
	}
	actx := platform.WithAutomation(platform.WithUser(platform.WithoutFlowRun(context.WithoutCancel(ctx)), u), source)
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

func (m *Module) deliverHook(ctx context.Context, h Hook, projectID, event string, body []byte) (int, string) {
	r, ok := m.asPerson(ctx, h.ActorID, "work.hook:"+h.ID)
	if !ok {
		return 409, "The webhook's person may no longer act here"
	}
	var key string
	_ = m.DB.QueryRow(ctx, `SELECT key FROM work_projects WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), projectID).Scan(&key)
	if h.Kind == "gitlab" || h.Kind == "github" {
		refs, err := gitlabRefs(body)
		if h.Kind == "github" {
			refs, err = githubRefs(event, body)
		}
		if err != nil {
			return 400, err.Error()
		}
		linked, moved, err := m.devEvent(r.Context(), r, projectID, key, refs)
		if err != nil {
			slog.Warn("work: a development event was not taken", "hook", h.ID, "error", err)
			return 500, "The event could not be taken"
		}
		if moved > 0 {
			return 200, fmt.Sprintf("linked %d issues, moved %d", linked, moved)
		}
		return 200, fmt.Sprintf("linked %d issues", linked)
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

// postHooks queues an issue event for the project's outbound hooks that
// take it, after the change committed; RunActions posts them, signed, with
// retries and back-off.
func (m *Module) postHooks(ctx context.Context, projectID, event string, data map[string]any) {
	issueID, _ := data["id"].(string)
	if m.Vault == nil || issueID == "" {
		return
	}
	rows, err := m.DB.Query(ctx, `SELECT id::text FROM work_hooks WHERE tenant_id=$1 AND project_id::text=$2 AND kind='outbound' AND enabled AND $3=ANY(events)`,
		tenantOf(ctx), projectID, event)
	if err != nil {
		return
	}
	ids, _ := pgx.CollectRows(rows, pgx.RowTo[string])
	if len(ids) == 0 {
		return
	}
	payload, _ := json.Marshal(map[string]any{"event": "work.issue." + event, "at": m.now().UTC().Format(time.RFC3339), "issue": data})
	t := tenantOf(ctx)
	for _, id := range ids {
		step, _ := json.Marshal(map[string]string{"hookId": id})
		_, err := m.DB.Exec(ctx, `INSERT INTO work_actions(tenant_id,issue_id,actor_id,actor_name,kind,step,event)
 SELECT $1,$2,'','webhook','hook',$3,$4 WHERE (SELECT count(*) FROM work_actions WHERE tenant_id=$1 AND state='queued')<$5`, t, issueID, step, payload, maxQueued)
		if err != nil {
			slog.Warn("work: queueing an outbound webhook failed", "hook", id, "error", err)
		}
	}
}

// hookRetries is how often an outbound delivery is tried again, waiting
// 2, 4, 8, 16 and 32 minutes.
const hookRetries = 5

// deliverOutbound posts one queued outbound delivery. It answers done or
// failed, with a note.
func (m *Module) deliverOutbound(ctx context.Context, actionID int64, step, payload []byte) (string, string) {
	var s struct {
		HookID string `json:"hookId"`
	}
	_ = json.Unmarshal(step, &s)
	var address, sealed string
	if m.DB.QueryRow(ctx, `SELECT url,secret FROM work_hooks WHERE tenant_id=$1 AND id::text=$2 AND kind='outbound' AND enabled`, tenantOf(ctx), s.HookID).Scan(&address, &sealed) != nil {
		return "skipped", "webhook skipped: it was removed or turned off"
	}
	secret, err := m.openSecret(ctx, s.HookID, sealed)
	status := "sent"
	if err == nil {
		var event struct {
			Event string `json:"event"`
		}
		_ = json.Unmarshal(payload, &event)
		ts := strconv.FormatInt(m.now().Unix(), 10)
		err = postBody(ctx, address, payload, map[string]string{"X-WMI-Signature": sign(secret, ts, payload), "X-WMI-Timestamp": ts,
			"X-WMI-Delivery": fmt.Sprintf("work-%d", actionID), "X-WMI-Event": event.Event})
	}
	if err != nil {
		status = Cut(err.Error(), 200)
	}
	_, _ = m.DB.Exec(ctx, `UPDATE work_hooks SET last_delivery_at=now(),last_status=$3 WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), s.HookID, status)
	if err != nil {
		return "failed", "webhook failed: " + status
	}
	return "done", ""
}
