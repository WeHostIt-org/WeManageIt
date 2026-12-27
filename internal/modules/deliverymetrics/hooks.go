package deliverymetrics

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
	"wemanageit/internal/platform/intake"
)

// Source is another pipeline that reports its deployments.
type Source struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// Kind is gitlab, github or generic.
	Kind    string `json:"kind"`
	Enabled bool   `json:"enabled"`
	// Path is where its webhook is received on this Core.
	Path        string     `json:"path"`
	LastAt      *time.Time `json:"lastAt"`
	LastResult  string     `json:"lastResult"`
	Deployments int        `json:"deployments"`
	Revision    int        `json:"revision"`
	CreatedAt   time.Time  `json:"createdAt"`
}

// SourceInput creates or changes a source.
type SourceInput struct {
	Name     string `json:"name"`
	Kind     string `json:"kind"`
	Enabled  bool   `json:"enabled"`
	Revision int    `json:"revision"`
}

// SourceSecret is a source's new secret, shown once.
type SourceSecret struct {
	ID     string `json:"id"`
	Path   string `json:"path"`
	Secret string `json:"secret"`
}

const (
	maxSources    = 100
	maxHookBody   = 1 << 20
	hookPerMinute = 120
	// One address may hold several sources, as a Git server does.
	hookPerAddress = 300
	// Bodies held at a time, from everywhere and from one address.
	hooksAtOnce, hooksPerAddressAtOnce = 32, 8
	// sealPurpose binds a sealed secret to its source.
	sealPurpose = "deliverymetrics.source"
)

// hookPath is outside /api, whose browser protection refuses requests
// without WeManageIt's own header, as GitLab's and GitHub's are.
func hookPath(id string) string { return "/hooks/delivery-metrics/" + id }

const sourceColumns = `SELECT s.id::text,s.name,s.kind,s.enabled,s.last_at,s.last_result,(SELECT count(*) FROM delivery_metric_deployments d WHERE d.source_id=s.id),s.revision,s.created_at FROM delivery_metric_sources s `

func scanSource(row pgx.CollectableRow) (Source, error) {
	var s Source
	err := row.Scan(&s.ID, &s.Name, &s.Kind, &s.Enabled, &s.LastAt, &s.LastResult, &s.Deployments, &s.Revision, &s.CreatedAt)
	s.Path = hookPath(s.ID)
	return s, err
}

// sources are for those who manage them: a name may say more than a reader
// of one service should know.
func (m *Module) listSources(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), sourceColumns+`ORDER BY lower(s.name),s.id`)
	if err != nil {
		platform.Error(w, 500, "Could not load the sources")
		return
	}
	list, err := pgx.CollectRows(rows, scanSource)
	if err != nil {
		platform.Error(w, 500, "Could not load the sources")
		return
	}
	platform.JSON(w, 200, append([]Source{}, list...))
}

// GitSources are the sources for the modules that take their events on.
func (m *Module) GitSources(ctx context.Context) ([]Source, error) {
	rows, err := m.DB.Query(ctx, sourceColumns+`WHERE s.kind IN ('gitlab','github') ORDER BY lower(s.name),s.id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scanSource)
}

func (in *SourceInput) check() string {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" || len([]rune(in.Name)) > 80 {
		return "Give the source a name of up to 80 characters"
	}
	if in.Kind != "gitlab" && in.Kind != "github" && in.Kind != "generic" {
		return "Choose the kind: gitlab, github or generic"
	}
	return ""
}

func newSecret() (string, error) {
	b := make([]byte, 32)
	_, err := rand.Read(b)
	return hex.EncodeToString(b), err
}

func (m *Module) createSource(w http.ResponseWriter, r *http.Request) {
	var in SourceInput
	if !platform.RequireRole(w, r, "admin") || !platform.Decode(w, r, &in) {
		return
	}
	if msg := in.check(); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	ctx := r.Context()
	fail := func() { platform.Error(w, 500, "Could not add the source") }
	secret, err := newSecret()
	if err != nil {
		fail()
		return
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail()
		return
	}
	defer tx.Rollback(ctx)
	var n int
	if tx.QueryRow(ctx, `SELECT count(*) FROM delivery_metric_sources`).Scan(&n) != nil {
		fail()
		return
	}
	if n >= maxSources {
		platform.Error(w, 409, "There are already 100 sources; remove one first")
		return
	}
	id := platform.ID()
	if _, err = tx.Exec(ctx, `INSERT INTO delivery_metric_sources(id,name,kind,secret,enabled) VALUES($1,$2,$3,$4,$5)`, id, in.Name, in.Kind, m.Vault.SealBytesFor(sealPurpose, id, []byte(secret)), in.Enabled); err != nil ||
		platform.AuditTx(ctx, tx, r, "deliverymetrics.source.create", id, "success", nil, in) != nil || tx.Commit(ctx) != nil {
		fail()
		return
	}
	platform.JSON(w, 201, SourceSecret{id, hookPath(id), secret})
}

func (m *Module) oneSource(ctx context.Context, tx pgx.Tx, id string) (Source, error) {
	rows, err := tx.Query(ctx, sourceColumns+`WHERE s.id::text=$1`, id)
	if err != nil {
		return Source{}, err
	}
	return pgx.CollectExactlyOneRow(rows, scanSource)
}

// changeSource runs one change of a source in a transaction, with its audit
// entry.
func (m *Module) changeSource(w http.ResponseWriter, r *http.Request, action string, change func(ctx context.Context, tx pgx.Tx, before Source) (after any, status int, msg string)) (any, bool) {
	ctx := r.Context()
	fail := func() (any, bool) { platform.Error(w, 500, "Could not change the source"); return nil, false }
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return fail()
	}
	defer tx.Rollback(ctx)
	before, err := m.oneSource(ctx, tx, r.PathValue("id"))
	if errors.Is(err, pgx.ErrNoRows) {
		platform.Error(w, 404, "Source not found")
		return nil, false
	}
	if err != nil {
		return fail()
	}
	after, status, msg := change(ctx, tx, before)
	if status != 0 {
		platform.Error(w, status, msg)
		return nil, false
	}
	audited := after
	if _, ok := after.(SourceSecret); ok {
		audited = nil // never in the audit
	}
	if platform.AuditTx(ctx, tx, r, action, before.ID, "success", before, audited) != nil || tx.Commit(ctx) != nil {
		return fail()
	}
	return after, true
}

func (m *Module) updateSource(w http.ResponseWriter, r *http.Request) {
	var in SourceInput
	if !platform.RequireRole(w, r, "admin") || !platform.Decode(w, r, &in) {
		return
	}
	if msg := in.check(); msg != "" {
		platform.Error(w, 400, msg)
		return
	}
	if out, ok := m.changeSource(w, r, "deliverymetrics.source.update", func(ctx context.Context, tx pgx.Tx, before Source) (any, int, string) {
		if in.Kind != before.Kind {
			return nil, 400, "A source keeps its kind; add another one"
		}
		tag, err := tx.Exec(ctx, `UPDATE delivery_metric_sources SET name=$3,enabled=$4,revision=revision+1 WHERE id=$1 AND revision=$2`, before.ID, in.Revision, in.Name, in.Enabled)
		if err != nil {
			return nil, 500, "Could not change the source"
		}
		if tag.RowsAffected() == 0 {
			return nil, 409, "This source changed since you opened it; reload it"
		}
		after, err := m.oneSource(ctx, tx, before.ID)
		if err != nil {
			return nil, 500, "Could not change the source"
		}
		return after, 0, ""
	}); ok {
		platform.JSON(w, 200, out)
	}
}

func (m *Module) rotateSource(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if out, ok := m.changeSource(w, r, "deliverymetrics.source.rotate", func(ctx context.Context, tx pgx.Tx, before Source) (any, int, string) {
		secret, err := newSecret()
		if err == nil {
			_, err = tx.Exec(ctx, `UPDATE delivery_metric_sources SET secret=$2,revision=revision+1 WHERE id=$1`, before.ID, m.Vault.SealBytesFor(sealPurpose, before.ID, []byte(secret)))
		}
		if err != nil {
			return nil, 500, "Could not rotate the secret"
		}
		return SourceSecret{before.ID, before.Path, secret}, 0, ""
	}); ok {
		platform.JSON(w, 200, out)
	}
}

// deleteSource removes a source. Its deployments stay, without a source to
// change them, unless the caller asks for them to go too.
func (m *Module) deleteSource(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	what := r.URL.Query().Get("deployments")
	if what == "" {
		what = "keep"
	}
	if what != "keep" && what != "remove" {
		platform.Error(w, 400, "deployments is keep or remove")
		return
	}
	if _, ok := m.changeSource(w, r, "deliverymetrics.source.delete", func(ctx context.Context, tx pgx.Tx, before Source) (any, int, string) {
		if what == "keep" {
			// They keep the source's name, and no longer go with its row.
			if _, err := tx.Exec(ctx, `UPDATE delivery_metric_deployments SET source_name=$2,source_id=NULL WHERE source_id=$1`, before.ID, before.Name); err != nil {
				return nil, 500, "Could not remove the source"
			}
		}
		if _, err := tx.Exec(ctx, `DELETE FROM delivery_metric_sources WHERE id=$1`, before.ID); err != nil {
			return nil, 500, "Could not remove the source"
		}
		return map[string]string{"deployments": what}, 0, ""
	}); ok {
		platform.JSON(w, 200, map[string]bool{"ok": true})
	}
}

// credentialed reports whether a delivery carries the credential its kind of
// source sends at all.
func credentialed(kind string, h http.Header) bool {
	switch kind {
	case "github":
		return h.Get("X-Hub-Signature-256") != ""
	case "gitlab":
		return h.Get("X-Gitlab-Token") != ""
	}
	return h.Get("X-WMI-Token") != "" || h.Get("Authorization") != ""
}

// signed checks a delivery's credential in constant time: GitLab's secret
// token, GitHub's signature of the body, or a bearer token.
func signed(kind, secret string, h http.Header, body []byte) bool {
	if secret == "" {
		return false
	}
	token := ""
	switch kind {
	case "github":
		sig, ok := strings.CutPrefix(h.Get("X-Hub-Signature-256"), "sha256=")
		got, err := hex.DecodeString(sig)
		if !ok || err != nil {
			return false
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		return hmac.Equal(got, mac.Sum(nil))
	case "gitlab":
		token = h.Get("X-Gitlab-Token")
	default:
		token = h.Get("X-WMI-Token")
		if a := h.Get("Authorization"); len(a) > 7 && strings.EqualFold(a[:7], "bearer ") {
			token = strings.TrimSpace(a[7:])
		}
	}
	return subtle.ConstantTimeCompare([]byte(token), []byte(secret)) == 1
}

// HookResult says what became of a delivery.
type HookResult struct {
	Result string `json:"result"`
}

// receive takes a source's webhook. An unknown source, a disabled one and a
// wrong secret all answer alike. What costs least is checked first: the
// address and the source before the body is read, and the secret opened last.
func (m *Module) receive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	ctx := r.Context()
	refused := func() { platform.Error(w, 401, "Unknown source or wrong secret") }
	tooMany := func() {
		w.Header().Set("Retry-After", "60")
		platform.Error(w, 429, "Too many deliveries; try again in a minute")
	}
	id := r.PathValue("id")
	if !uuidText.MatchString(id) {
		refused()
		return
	}
	if !m.rate.Address("hook:", platform.ClientIP(r), hookPerAddress, m.now()) {
		tooMany()
		return
	}
	var kind, sealed string
	if err := m.DB.QueryRow(ctx, `SELECT kind,secret FROM delivery_metric_sources WHERE id=$1 AND enabled`, id).Scan(&kind, &sealed); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			refused()
		} else {
			platform.Error(w, 503, "Try again shortly")
		}
		return
	}
	if !credentialed(kind, r.Header) {
		refused()
		return
	}
	leave, ok := m.taking.Enter(intake.Seat{Key: "", Most: hooksAtOnce}, intake.Seat{Key: "a:" + intake.Network(platform.ClientIP(r)), Most: hooksPerAddressAtOnce})
	if !ok {
		w.Header().Set("Retry-After", "5")
		platform.Error(w, 429, "Too many deliveries at once; try again shortly")
		return
	}
	defer leave()
	// One delivery cannot be held open for long. Not every writer has a
	// deadline (tests), and then the server's own limits hold.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(20 * time.Second))
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHookBody))
	if err != nil {
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			platform.Error(w, 413, "A delivery is at most 1 MiB")
		} else {
			platform.Error(w, 400, "The delivery did not arrive completely")
		}
		return
	}
	secret, err := m.Vault.OpenBytesFor(sealPurpose, id, sealed)
	if err != nil || !signed(kind, string(secret), r.Header, body) {
		refused()
		return
	}
	if !m.rate.Key(id, hookPerMinute, m.now()) {
		tooMany()
		return
	}
	d, commits, msg := parse(kind, r.Header, body, m.now())
	status, result := 200, "Ignored: "+msg
	switch {
	case d == nil && commits == nil && msg == "":
		status, result = 400, "The delivery is not valid"
	case d != nil || len(commits) > 0:
		if err := m.store(ctx, id, d, commits); err != nil {
			platform.Error(w, 503, "Could not record the delivery; try again shortly")
			return
		}
		result = "Recorded"
	}
	_, _ = m.DB.Exec(ctx, `UPDATE delivery_metric_sources SET last_at=$2,last_result=$3 WHERE id=$1`, id, m.now(), clip(result, 200))
	if status != 200 {
		platform.Error(w, status, result)
		return
	}
	if m.Delivered != nil && kind != "generic" {
		event, delivery := r.Header.Get("X-GitHub-Event"), r.Header.Get("X-GitHub-Delivery")
		if kind == "gitlab" {
			event, delivery = r.Header.Get("X-Gitlab-Event"), r.Header.Get("X-Gitlab-Event-UUID")
		}
		m.Delivered(ctx, id, event, delivery, body)
	}
	platform.JSON(w, 200, HookResult{result})
}

// reported is a deployment a webhook names.
type reported struct {
	key, service, environment, label, state, commit, url string
	at                                                   time.Time
	committed                                            *time.Time
	rollback, hotfix                                     bool
}

type commit struct {
	sha string
	at  time.Time
}

func (m *Module) store(ctx context.Context, source string, d *reported, commits []commit) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for _, c := range commits {
		if _, err = tx.Exec(ctx, `INSERT INTO delivery_metric_commits(source_id,sha,at) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, source, c.sha, c.at); err != nil {
			return err
		}
		if _, err = tx.Exec(ctx, `UPDATE delivery_metric_deployments SET committed_at=$3 WHERE source_id=$1 AND commit=$2 AND committed_at IS NULL`, source, c.sha, c.at); err != nil {
			return err
		}
	}
	if d != nil {
		if d.committed == nil && d.commit != "" {
			if err = tx.QueryRow(ctx, `SELECT at FROM delivery_metric_commits WHERE source_id=$1 AND sha=$2`, source, d.commit).Scan(&d.committed); err != nil && !errors.Is(err, pgx.ErrNoRows) {
				return err
			}
		}
		id, err := service(ctx, tx, "source:"+source+":"+d.service, d.service, "", "")
		if err != nil {
			return err
		}
		// A deployment's later state wins, whatever order they arrive in.
		if _, err = tx.Exec(ctx, `INSERT INTO delivery_metric_deployments AS o(id,service_id,source_id,key,environment,kind,label,at,state,commit,committed_at,rollback,hotfix,url)
 VALUES($1,$2,$3,$4,$5,'external',$6,$7,$8,$9,$10,$11,$12,$13)
 ON CONFLICT(key) DO UPDATE SET at=EXCLUDED.at,state=EXCLUDED.state,commit=EXCLUDED.commit,committed_at=COALESCE(EXCLUDED.committed_at,o.committed_at) WHERE EXCLUDED.at>o.at`,
			platform.ID(), id, source, "source:"+source+":"+d.key, d.environment, d.label, d.at, d.state, d.commit, d.committed, d.rollback, d.hotfix, d.url); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

var shaText = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

func sha(s string) string {
	if s = strings.ToLower(strings.TrimSpace(s)); shaText.MatchString(s) {
		return s
	}
	return ""
}

// link keeps only addresses a browser may open safely.
func link(s string) string {
	if u, err := url.Parse(strings.TrimSpace(s)); err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.User == nil && len(s) <= 1000 {
		return u.String()
	}
	return ""
}

// when reads a time a pipeline wrote. One in the future, or years back, is
// a wrong clock.
func when(s string, now time.Time) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05 -0700", "2006-01-02 15:04:05 MST"} {
		if t, err := time.Parse(layout, strings.TrimSpace(s)); err == nil {
			if t.After(now) && t.Before(now.Add(10*time.Minute)) {
				t = now
			}
			return t.UTC(), !t.After(now) && t.After(now.AddDate(-10, 0, 0))
		}
	}
	return time.Time{}, false
}

type hookCommit struct {
	ID        string `json:"id"`
	Timestamp string `json:"timestamp"`
}

func pushed(list []hookCommit, now time.Time) []commit {
	out := []commit{}
	for _, c := range list[:min(len(list), 200)] {
		if at, ok := when(c.Timestamp, now); ok && sha(c.ID) != "" {
			out = append(out, commit{sha(c.ID), at})
		}
	}
	return out
}

// parse reads a delivery: a deployment, commits, or neither with the reason
// it is ignored. An empty reason means the delivery is not valid.
func parse(kind string, h http.Header, body []byte, now time.Time) (*reported, []commit, string) {
	switch kind {
	case "gitlab":
		return parseGitLab(body, now)
	case "github":
		return parseGitHub(h.Get("X-GitHub-Event"), body, now)
	}
	return parseGeneric(body, now)
}

func parseGitLab(body []byte, now time.Time) (*reported, []commit, string) {
	var in struct {
		Kind            string `json:"object_kind"`
		Status          string `json:"status"`
		ChangedAt       string `json:"status_changed_at"`
		DeploymentID    int64  `json:"deployment_id"`
		DeployableURL   string `json:"deployable_url"`
		Environment     string `json:"environment"`
		EnvironmentTier string `json:"environment_tier"`
		CommitURL       string `json:"commit_url"`
		CommitTitle     string `json:"commit_title"`
		Ref             string `json:"ref"`
		Project         struct {
			Path string `json:"path_with_namespace"`
		} `json:"project"`
		Commits []hookCommit `json:"commits"`
		Commit  hookCommit   `json:"commit"`
	}
	if json.Unmarshal(body, &in) != nil {
		return nil, nil, ""
	}
	switch in.Kind {
	case "push", "tag_push":
		return nil, pushed(in.Commits, now), "no commits"
	case "pipeline":
		return nil, pushed([]hookCommit{in.Commit}, now), "no commit"
	case "deployment":
	default:
		return nil, nil, "not a deployment, push or pipeline event"
	}
	state := map[string]string{"success": "succeeded", "failed": "failed"}[in.Status]
	if state == "" {
		return nil, nil, "the deployment is not finished"
	}
	at, ok := when(in.ChangedAt, now)
	if !ok || in.DeploymentID == 0 || in.Project.Path == "" {
		return nil, nil, ""
	}
	env := in.EnvironmentTier
	if env == "" || env == "other" {
		env = in.Environment
	}
	return &reported{key: strconv.FormatInt(in.DeploymentID, 10), service: clip(in.Project.Path, 150), environment: clip(env, 60), label: clip(strings.Trim(in.Ref+": "+in.CommitTitle, ": "), 300),
		state: state, commit: sha(path.Base(in.CommitURL)), url: link(in.DeployableURL), at: at}, nil, ""
}

func parseGitHub(event string, body []byte, now time.Time) (*reported, []commit, string) {
	var in struct {
		Commits    []hookCommit `json:"commits"`
		Head       *hookCommit  `json:"head_commit"`
		Deployment struct {
			ID          int64  `json:"id"`
			SHA         string `json:"sha"`
			Ref         string `json:"ref"`
			Task        string `json:"task"`
			Description string `json:"description"`
			Environment string `json:"environment"`
		} `json:"deployment"`
		Status struct {
			State       string `json:"state"`
			CreatedAt   string `json:"created_at"`
			TargetURL   string `json:"target_url"`
			LogURL      string `json:"log_url"`
			Environment string `json:"environment"`
		} `json:"deployment_status"`
		Repository struct {
			FullName string `json:"full_name"`
		} `json:"repository"`
	}
	if json.Unmarshal(body, &in) != nil {
		return nil, nil, ""
	}
	switch event {
	case "push":
		if in.Head != nil {
			in.Commits = append([]hookCommit{*in.Head}, in.Commits...)
		}
		return nil, pushed(in.Commits, now), "no commits"
	case "deployment_status":
	default:
		return nil, nil, "not a deployment status or push event"
	}
	state := map[string]string{"success": "succeeded", "failure": "failed", "error": "failed"}[in.Status.State]
	if state == "" {
		return nil, nil, "the deployment is not finished"
	}
	at, ok := when(in.Status.CreatedAt, now)
	if !ok || in.Deployment.ID == 0 || in.Repository.FullName == "" {
		return nil, nil, ""
	}
	env := in.Status.Environment
	if env == "" {
		env = in.Deployment.Environment
	}
	address := link(in.Status.LogURL)
	if address == "" {
		address = link(in.Status.TargetURL)
	}
	return &reported{key: strconv.FormatInt(in.Deployment.ID, 10), service: clip(in.Repository.FullName, 150), environment: clip(env, 60), label: clip(strings.Trim(in.Deployment.Ref+": "+in.Deployment.Description, ": "), 300),
		state: state, commit: sha(in.Deployment.SHA), url: address, at: at, rollback: strings.EqualFold(in.Deployment.Task, "deploy:rollback")}, nil, ""
}

// GenericDelivery is what any other pipeline sends.
type GenericDelivery struct {
	// ID names the deployment in the pipeline: sending it again changes it.
	ID          string `json:"id"`
	Service     string `json:"service"`
	Environment string `json:"environment"`
	// State is succeeded or failed.
	State string `json:"state"`
	// At is when it ended; now when left out.
	At          string `json:"at"`
	Label       string `json:"label"`
	Commit      string `json:"commit"`
	CommittedAt string `json:"committedAt"`
	URL         string `json:"url"`
	Rollback    bool   `json:"rollback"`
	Hotfix      bool   `json:"hotfix"`
}

func parseGeneric(body []byte, now time.Time) (*reported, []commit, string) {
	var in GenericDelivery
	if json.Unmarshal(body, &in) != nil || strings.TrimSpace(in.ID) == "" || strings.TrimSpace(in.Service) == "" || (in.State != "succeeded" && in.State != "failed") {
		return nil, nil, ""
	}
	at := now.UTC()
	if in.At != "" {
		var ok bool
		if at, ok = when(in.At, now); !ok {
			return nil, nil, ""
		}
	}
	d := &reported{key: clip(in.ID, 200), service: clip(in.Service, 150), environment: clip(in.Environment, 60), label: clip(in.Label, 300), state: in.State, commit: sha(in.Commit), url: link(in.URL),
		at: at, rollback: in.Rollback, hotfix: in.Hotfix}
	if in.CommittedAt != "" {
		c, ok := when(in.CommittedAt, now)
		if !ok {
			return nil, nil, ""
		}
		d.committed = &c
	}
	return d, nil, ""
}
