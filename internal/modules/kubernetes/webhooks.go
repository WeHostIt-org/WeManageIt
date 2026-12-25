package kubernetes

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Application webhooks let CI or a registry restart an application or
// roll it to a new image tag. Each webhook has its own token, shown once
// and stored hashed, and acts with the role of the person who made it,
// checked again on every delivery.

const webhookSchema = `CREATE TABLE IF NOT EXISTS kube_webhooks(id uuid PRIMARY KEY,environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,
 namespace text NOT NULL,application text NOT NULL,kind text NOT NULL,action text NOT NULL,any_image boolean NOT NULL DEFAULT false,token_hash text NOT NULL,
 created_by uuid REFERENCES users(id) ON DELETE CASCADE,created_at timestamptz NOT NULL DEFAULT now(),last_used_at timestamptz,last_result text NOT NULL DEFAULT '');`

// Webhook is an application webhook, without its token.
type Webhook struct {
	ID         string     `json:"id"`
	Action     string     `json:"action"`
	AnyImage   bool       `json:"anyImage"`
	CreatedBy  string     `json:"createdBy"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt"`
	LastResult string     `json:"lastResult"`
	Path       string     `json:"path"`
}

func (m *Module) webhooks(ctx context.Context, env, ns, app string) []Webhook {
	out := []Webhook{}
	rows, err := m.DB.Query(ctx, `SELECT h.id::text,h.action,h.any_image,coalesce(u.username,''),h.created_at,h.last_used_at,h.last_result FROM kube_webhooks h
 LEFT JOIN users u ON u.id=h.created_by WHERE h.environment_id::text=$1 AND h.namespace=$2 AND h.application=$3 ORDER BY h.created_at`, env, ns, app)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var h Webhook
		if rows.Scan(&h.ID, &h.Action, &h.AnyImage, &h.CreatedBy, &h.CreatedAt, &h.LastUsedAt, &h.LastResult) == nil {
			h.Path = "/hooks/kubernetes/" + h.ID
			out = append(out, h)
		}
	}
	return out
}

func hashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

// WebhookInput makes a webhook: action restart, or image (roll to the
// image a delivery names; with AnyImage from any repository).
type WebhookInput struct {
	Action   string `json:"action"`
	AnyImage bool   `json:"anyImage"`
}

func (m *Module) createWebhook(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	ns, name := r.PathValue("ns"), r.PathValue("name")
	if !dnsLabel.MatchString(ns) || !dnsName.MatchString(name) {
		platform.Error(w, 400, "Invalid namespace or name")
		return
	}
	var in WebhookInput
	if !platform.Decode(w, r, &in) {
		return
	}
	verb := VerbOperate
	switch in.Action {
	case "restart":
	case "image":
		verb = VerbDeploy
	default:
		platform.Error(w, 400, "action is restart or image")
		return
	}
	if _, ok := m.allow(w, r, e.ID, verb, ns); !ok {
		return
	}
	_, kind, err := m.findApp(r.Context(), e, c, ns, name)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	token := "wmik_" + strings.ReplaceAll(platform.ID()+platform.ID(), "-", "")
	id := platform.ID()
	u := platform.CurrentUser(r)
	if _, err := m.DB.Exec(r.Context(), `INSERT INTO kube_webhooks(id,environment_id,namespace,application,kind,action,any_image,token_hash,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,NULLIF($9,'')::uuid)`,
		id, e.ID, ns, name, kind, in.Action, in.AnyImage, hashToken(token), u.ID); err != nil {
		platform.Error(w, 500, "Could not save the webhook")
		return
	}
	m.auditDetails(r, "kubernetes.webhook.create", e.ID, map[string]any{"namespace": ns, "application": name, "action": in.Action, "anyImage": in.AnyImage})
	platform.JSON(w, 200, map[string]string{"id": id, "token": token, "path": "/hooks/kubernetes/" + id})
}

func (m *Module) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	e, _, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	ns := r.PathValue("ns")
	if !dnsLabel.MatchString(ns) {
		platform.Error(w, 400, "Invalid namespace")
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbOperate, ns); !ok {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM kube_webhooks WHERE id::text=$1 AND environment_id=$2 AND namespace=$3 AND application=$4`, r.PathValue("hook"), e.ID, ns, r.PathValue("name"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Webhook not found")
		return
	}
	platform.Audit(m.DB, r, "kubernetes.webhook.delete", e.ID, "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// repository is an image reference without its tag or digest.
func repository(image string) string {
	if i := strings.Index(image, "@"); i >= 0 {
		image = image[:i]
	}
	if i := strings.LastIndex(image, ":"); i > strings.LastIndex(image, "/") {
		image = image[:i]
	}
	return image
}

// deliver receives a webhook: "Authorization: Bearer <token>" or
// X-WMI-Token authenticates it (?token= only when neither header is sent),
// and an optional JSON body {"image": "..."} names the image to roll to.
func (m *Module) deliver(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	token := hookToken(r.Header, r.URL.Query().Get("token"), false)
	var env, ns, app, kind, action, hash, creator string
	var anyImage bool
	err := m.DB.QueryRow(r.Context(), `SELECT environment_id::text,namespace,application,kind,action,any_image,token_hash,coalesce(created_by::text,'') FROM kube_webhooks WHERE id::text=$1`, id).
		Scan(&env, &ns, &app, &kind, &action, &anyImage, &hash, &creator)
	if err != nil || token == "" || subtle.ConstantTimeCompare([]byte(hashToken(token)), []byte(hash)) != 1 {
		platform.Error(w, 404, "Webhook not found")
		return
	}
	if claimed, err := m.claimHook(r.Context(), "kube_webhooks", id); err != nil {
		platform.Error(w, 503, "Webhook storage unavailable")
		return
	} else if !claimed {
		platform.Error(w, 429, "This webhook ran less than 5 seconds ago")
		return
	}
	var in struct {
		Image string `json:"image"`
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
	if len(strings.TrimSpace(string(body))) > 0 && json.Unmarshal(body, &in) != nil {
		platform.Error(w, 400, "The body is JSON, such as {\"image\": \"registry.example.com/app:2.1\"}")
		return
	}
	result := m.runWebhook(r.Context(), env, ns, app, kind, action, anyImage, creator, in.Image)
	outcome := "success"
	if result != nil {
		outcome = "failure"
	}
	msg := "ok"
	if result != nil {
		msg = result.Error()
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE kube_webhooks SET last_result=$2 WHERE id::text=$1`, id, msg)
	entry := platform.Entry(r, "kubernetes.webhook.deliver", env, outcome, map[string]any{"webhook": id, "namespace": ns, "application": app, "action": action, "image": in.Image, "result": msg})
	entry.Actor = "webhook"
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = platform.WriteAudit(ctx, m.DB, entry)
	if result != nil {
		platform.Error(w, 409, msg)
		return
	}
	platform.JSON(w, 200, map[string]string{"result": "accepted"})
}

func (m *Module) runWebhook(ctx context.Context, env, ns, app, kind, action string, anyImage bool, creator, image string) error {
	var u platform.User
	if err := m.DB.QueryRow(ctx, `SELECT id::text,username,role FROM users WHERE id::text=$1 AND status='active' AND (expires_at IS NULL OR expires_at>now())`, creator).Scan(&u.ID, &u.Username, &u.Role); err != nil {
		return errors.New("The person who made this webhook can no longer act")
	}
	a := m.AccessFor(ctx, u, env)
	e, c, err := m.Environments.Get(ctx, env)
	if err != nil {
		return errors.New("The cluster is no longer connected")
	}
	switch action {
	case "restart":
		if !a.Can(VerbOperate, ns) {
			return errors.New("The webhook's owner may no longer operate workloads in " + ns)
		}
		return m.operate(ctx, e, c, ns, kind, app, "restart", 0, "")
	case "image":
		if !a.Can(VerbDeploy, ns) {
			return errors.New("The webhook's owner may no longer deploy in " + ns)
		}
		if !imageRef.MatchString(image) {
			return errors.New("Name the image to roll to")
		}
		o, _, err := m.readObject(ctx, e, c, "apps/v1", kind, ns, app)
		if err != nil {
			return errors.New("The application no longer exists")
		}
		containers := list(templateOf(o)["containers"])
		if len(containers) == 0 {
			return errors.New("The application has no containers")
		}
		current := str(obj(containers[0])["image"])
		if !anyImage && repository(current) != repository(image) {
			return errors.New("This webhook only rolls to new tags of " + repository(current))
		}
		// The image goes through the same checks as any change.
		next := clean(o)
		obj(list(templateOf(next)["containers"])[0])["image"] = image
		if err := m.checkWrite(platform.WithUser(ctx, u), env, a, []map[string]any{next}); err != nil {
			return err
		}
		return m.operate(ctx, e, c, ns, kind, app, "image", 0, image)
	}
	return errors.New("Unknown webhook action")
}
