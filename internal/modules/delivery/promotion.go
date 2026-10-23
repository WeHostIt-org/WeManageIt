package delivery

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strings"
	"time"
	"wemanageit/internal/tracing"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Remote is another WeManageIt instance to promote to, reached with an API
// key of an administrator there. Promotions to it need RequireApprovals
// approvals here, and passing tests when RequireCI.
type Remote struct {
	ID               string    `json:"id"`
	Name             string    `json:"name"`
	URL              string    `json:"url"`
	Token            string    `json:"token,omitempty"`
	CA               string    `json:"ca,omitempty"`
	RequireApprovals int       `json:"requireApprovals"`
	RequireCI        bool      `json:"requireCi"`
	CreatedAt        time.Time `json:"createdAt"`
}

// Ref names an item to promote.
type Ref struct {
	Kind string `json:"kind"`
	Name string `json:"name"`
}

// PromotionInput asks to promote items from a workspace to another, here
// or on a remote instance.
type PromotionInput struct {
	SourceID string `json:"sourceId"`
	TargetID string `json:"targetId"`
	RemoteID string `json:"remoteId"`
	// RemoteWorkspace is the target workspace's ID on the remote.
	RemoteWorkspace string `json:"remoteWorkspace"`
	// Items to promote; empty promotes every changed item. What they need
	// (Actions their Flows run, what Routes, Schedules and Triggers start)
	// is added when it differs in the target.
	Items []Ref `json:"items"`
	// Prune also deletes items the source no longer has.
	Message string `json:"message"`
	// RunAs is the administrator the promoted Routes, Schedules and
	// Triggers run as in the target (default: whoever applies).
	RunAs string `json:"runAs"`
}

// Review is an approval or a rejection.
type Review struct {
	Reviewer string `json:"reviewer"`
	// ReviewerID is the reviewer's account: a renamed account reviews
	// once.
	ReviewerID string    `json:"reviewerId,omitempty"`
	Approve    bool      `json:"approve"`
	Comment    string    `json:"comment"`
	At         time.Time `json:"at"`
}

// by reports whether u wrote a review, by account (by username for
// reviews from before reviewers' IDs were kept).
func (x Review) by(u platform.User) bool {
	if x.ReviewerID != "" {
		return x.ReviewerID == u.ID
	}
	return strings.EqualFold(x.Reviewer, u.Username)
}

// mayRunAs reports whether a promotion may apply as runAs: the requester,
// or the identity the target workspace's delivery settings name.
func (m *Module) mayRunAs(ctx context.Context, runAs, requesterID, targetID string) bool {
	if runAs == requesterID {
		return true
	}
	if targetID == "" {
		return false
	}
	rules, err := m.rules(ctx, targetID)
	return err == nil && rules.Git.owner != "" && rules.Git.owner == runAs
}

// authors are who changed a promotion's items in the source since it last
// matched the target (every version of a new item), from the source's
// version history.
func (m *Module) authors(ctx context.Context, p Promotion) []string {
	out := []string{}
	for _, it := range p.bundle.Items {
		var since *time.Time
		if base := p.base[it.Key()]; base != "" {
			_ = m.DB.QueryRow(ctx, `SELECT max(created_at) FROM item_versions WHERE workspace_id::text=$1 AND kind=$2 AND name=$3 AND hash=$4`,
				p.SourceID, it.Kind, it.Name, base).Scan(&since)
		}
		rows, err := m.DB.Query(ctx, `SELECT DISTINCT author FROM item_versions WHERE workspace_id::text=$1 AND kind=$2 AND name=$3 AND ($4::timestamptz IS NULL OR created_at>$4)`,
			p.SourceID, it.Kind, it.Name, since)
		if err != nil {
			continue
		}
		for rows.Next() {
			var a string
			if rows.Scan(&a) == nil && !slices.Contains(out, a) {
				out = append(out, a)
			}
		}
		rows.Close()
	}
	return out
}

// Promotion is a promotion request.
type Promotion struct {
	ID              string     `json:"id"`
	SourceID        string     `json:"sourceId"`
	SourceName      string     `json:"sourceName"`
	TargetID        *string    `json:"targetId"`
	TargetName      string     `json:"targetName"`
	RemoteID        *string    `json:"remoteId"`
	RemoteWorkspace string     `json:"remoteWorkspace"`
	Items           []Ref      `json:"items"`
	Message         string     `json:"message"`
	RunAs           string     `json:"runAs"`
	Status          string     `json:"status"`
	Reviews         []Review   `json:"reviews"`
	CreatedBy       string     `json:"createdBy"`
	CreatedAt       time.Time  `json:"createdAt"`
	AppliedAt       *time.Time `json:"appliedAt"`
	Version         int        `json:"version"`
	// Changes are what applying does now; Drift lists items the target
	// changed since the request; Gates what still blocks it.
	Changes []Change   `json:"changes,omitempty"`
	Tests   []ItemTest `json:"tests,omitempty"`
	Drift   []string   `json:"drift"`
	Gates   []string   `json:"gates"`
	Result  []Change   `json:"result,omitempty"`
	bundle  Bundle
	runAs   *string
	base    map[string]string
}

// ItemTest is an item's CI state in the source.
type ItemTest struct {
	Kind  string    `json:"kind"`
	Name  string    `json:"name"`
	State string    `json:"state"`
	Runs  []TestRun `json:"runs,omitempty"`
}

func (m *Module) registerPromotions(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/remote-instances", m.remotes)
	mux.HandleFunc("POST /api/remote-instances", m.saveRemote)
	mux.HandleFunc("DELETE /api/remote-instances/{id}", m.removeRemote)
	mux.HandleFunc("GET /api/remote-instances/{id}/workspaces", m.remoteWorkspaces)
	mux.HandleFunc("POST /api/promotions/preview", m.preview)
	mux.HandleFunc("GET /api/promotions", m.promotions)
	mux.HandleFunc("POST /api/promotions", m.request)
	mux.HandleFunc("GET /api/promotions/{id}", m.promotion)
	mux.HandleFunc("POST /api/promotions/{id}/review", m.review)
	mux.HandleFunc("POST /api/promotions/{id}/refresh", m.refresh)
	mux.HandleFunc("POST /api/promotions/{id}/apply", m.applyPromotion)
	mux.HandleFunc("POST /api/promotions/{id}/close", m.closePromotion)
}

// --- Remote instances ---

func (m *Module) remote(ctx context.Context, id string) (Remote, error) {
	var r Remote
	var sealed string
	err := m.DB.QueryRow(ctx, `SELECT id::text,name,url,token,ca,require_approvals,require_ci,created_at FROM remote_instances WHERE id::text=$1`, id).
		Scan(&r.ID, &r.Name, &r.URL, &sealed, &r.CA, &r.RequireApprovals, &r.RequireCI, &r.CreatedAt)
	if err != nil {
		return r, errors.New("Remote instance not found")
	}
	r.Token, err = m.Vault.Open(sealed)
	return r, err
}

// remoteCall calls a remote instance's API with its key.
func (m *Module) remoteCall(ctx context.Context, r Remote, method, path string, body, out any) error {
	var reader io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(r.URL, "/")+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+r.Token)
	req.Header.Set("X-WMI-Request", "1")
	req.Header.Set("Content-Type", "application/json")
	tr := tracing.CloneDefault()
	if r.CA != "" {
		pool := x509.NewCertPool()
		pool.AppendCertsFromPEM([]byte(r.CA))
		tr.TLSClientConfig = &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}
	}
	res, err := (&http.Client{Transport: tracing.Wrap(tr), Timeout: 5 * time.Minute}).Do(req)
	if err != nil {
		return fmt.Errorf("%s: %w", r.Name, err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if res.StatusCode >= 300 {
		var e struct{ Error string }
		_ = json.Unmarshal(data, &e)
		if e.Error == "" {
			e.Error = res.Status
		}
		return fmt.Errorf("%s: %s", r.Name, e.Error)
	}
	if out != nil {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (m *Module) remotes(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,name,url,ca,require_approvals,require_ci,created_at FROM remote_instances ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load remote instances")
		return
	}
	defer rows.Close()
	out := []Remote{}
	for rows.Next() {
		var x Remote
		if rows.Scan(&x.ID, &x.Name, &x.URL, &x.CA, &x.RequireApprovals, &x.RequireCI, &x.CreatedAt) == nil {
			out = append(out, x)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) saveRemote(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Remote
	if !platform.Decode(w, r, &in) {
		return
	}
	u, err := url.Parse(in.URL)
	switch {
	case strings.TrimSpace(in.Name) == "" || len(in.Name) > 80:
		platform.Error(w, 400, "Use a name of 1–80 characters")
		return
	case err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil:
		platform.Error(w, 400, "Use the instance's address, such as https://wmi.example.com")
		return
	case !strings.HasPrefix(in.Token, "wmi_"):
		platform.Error(w, 400, "Give an API key of an administrator on that instance")
		return
	case in.RequireApprovals < 0 || in.RequireApprovals > 10:
		platform.Error(w, 400, "Require up to 10 approvals")
		return
	}
	// The key must work before it is saved.
	var list []map[string]any
	if err := m.remoteCall(r.Context(), in, "GET", "/api/workspaces", nil, &list); err != nil {
		platform.Error(w, 400, "Could not reach the instance with this key: "+err.Error())
		return
	}
	in.ID = platform.ID()
	if _, err = m.DB.Exec(r.Context(), `INSERT INTO remote_instances(id,name,url,token,ca,require_approvals,require_ci) VALUES($1,$2,$3,$4,$5,$6,$7)`,
		in.ID, strings.TrimSpace(in.Name), strings.TrimRight(in.URL, "/"), m.Vault.Seal(in.Token), in.CA, in.RequireApprovals, in.RequireCI); err != nil {
		platform.Error(w, 409, "Another remote instance has this name")
		return
	}
	platform.Audit(m.DB, r, "delivery.remote.save", in.ID, in.URL)
	in.Token = ""
	platform.JSON(w, 200, in)
}

func (m *Module) removeRemote(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if _, err := m.DB.Exec(r.Context(), `DELETE FROM remote_instances WHERE id::text=$1`, r.PathValue("id")); err != nil {
		platform.Error(w, 409, "Could not remove the remote instance")
		return
	}
	platform.Audit(m.DB, r, "delivery.remote.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) remoteWorkspaces(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	x, err := m.remote(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	var list []map[string]any
	if err := m.remoteCall(r.Context(), x, "GET", "/api/workspaces", nil, &list); err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, list)
}

// --- Promotions ---

// target reads the target's definitions and its gates.
func (m *Module) target(ctx context.Context, u platform.User, in PromotionInput) (Bundle, int, bool, Rules, error) {
	if in.RemoteID != "" {
		x, err := m.remote(ctx, in.RemoteID)
		if err != nil {
			return Bundle{}, 0, false, Rules{}, err
		}
		var b Bundle
		err = m.remoteCall(ctx, x, "GET", "/api/workspaces/"+url.PathEscape(in.RemoteWorkspace)+"/definitions", nil, &b)
		return b, x.RequireApprovals, x.RequireCI, Rules{}, err
	}
	rules, err := m.rules(ctx, in.TargetID)
	if err != nil {
		return Bundle{}, 0, false, rules, errors.New("Target workspace not found")
	}
	b, err := m.Export(ctx, u, in.TargetID)
	return b, rules.RequireApprovals, rules.RequireCI, rules, err
}

// needs lists what an item refers to.
func needs(it Item) []Ref {
	var out []Ref
	for _, key := range []string{"action", "preprocessor", "checkAction", "errorHandler", "recoveryHandler"} {
		if n, _ := it.Spec[key].(string); n != "" {
			out = append(out, Ref{"action", n})
		}
	}
	if n, _ := it.Spec["flow"].(string); n != "" {
		out = append(out, Ref{"flow", n})
	}
	if it.Kind == "flow" {
		var walk func(v any)
		walk = func(v any) {
			switch x := v.(type) {
			case map[string]any:
				if t, _ := x["type"].(string); (t == "script" || t == "flow") && x["path"] != nil {
					if p, _ := x["path"].(string); p != "" {
						out = append(out, Ref{map[string]string{"script": "action", "flow": "flow"}[t], p})
					}
				}
				for _, e := range x {
					walk(e)
				}
			case []any:
				for _, e := range x {
					walk(e)
				}
			}
		}
		walk(it.Spec["definition"])
	}
	return out
}

// selection picks the items to promote with what they need, keeping only
// those that differ in the target.
func selection(source, target Bundle, refs []Ref) (Bundle, []string) {
	src := map[string]Item{}
	for _, it := range source.Items {
		src[it.Key()] = it
	}
	tgt := map[string]string{}
	for _, it := range target.Items {
		tgt[it.Key()] = it.Hash()
	}
	if len(refs) == 0 {
		for _, it := range source.Items {
			if tgt[it.Key()] != it.Hash() {
				refs = append(refs, Ref{it.Kind, it.Name})
			}
		}
	}
	var out Bundle
	var notes []string
	picked := map[string]bool{}
	var add func(r Ref, explicit bool)
	add = func(r Ref, explicit bool) {
		key := r.Kind + "/" + r.Name
		if picked[key] {
			return
		}
		it, ok := src[key]
		if !ok {
			if explicit {
				notes = append(notes, "The source has no "+r.Kind+" "+r.Name)
			}
			return
		}
		picked[key] = true
		for _, dep := range needs(it) {
			depKey := dep.Kind + "/" + dep.Name
			if _, inTarget := tgt[depKey]; inTarget && (src[depKey].Hash() == tgt[depKey] || src[depKey].Name == "") {
				continue
			}
			if !picked[depKey] {
				notes = append(notes, fmt.Sprintf("Adds the %s %s, which %s %s needs", dep.Kind, dep.Name, it.Kind, it.Name))
			}
			add(dep, false)
		}
		out.Items = append(out.Items, it)
	}
	for _, r := range refs {
		add(r, true)
	}
	return out, notes
}

// prepare computes what a promotion would do now.
func (m *Module) prepare(ctx context.Context, u platform.User, in PromotionInput) (Promotion, error) {
	p := Promotion{SourceID: in.SourceID, Message: in.Message, RunAs: in.RunAs}
	ctx = trusted(ctx)
	if in.TargetID == "" && (in.RemoteID == "" || in.RemoteWorkspace == "") {
		rules, err := m.rules(ctx, in.SourceID)
		if err != nil || rules.PromotesTo == nil {
			return p, errors.New("Choose the workspace to promote to")
		}
		in.TargetID = *rules.PromotesTo
	}
	if in.TargetID == in.SourceID {
		return p, errors.New("Promote to another workspace")
	}
	if in.TargetID != "" && in.RemoteID == "" {
		target := in.TargetID
		p.TargetID = &target
	}
	source, err := m.Export(ctx, u, in.SourceID)
	if err != nil {
		return p, err
	}
	target, approvals, needCI, rules, err := m.target(ctx, u, in)
	if err != nil {
		return p, err
	}
	b, notes := selection(source, target, in.Items)
	b.Variables = nil
	p.bundle = b
	p.base = map[string]string{}
	have := map[string]Item{}
	for _, it := range target.Items {
		have[it.Key()] = it
	}
	for _, it := range b.Items {
		p.Items = append(p.Items, Ref{it.Kind, it.Name})
		p.base[it.Key()] = have[it.Key()].Hash()
		if _, ok := have[it.Key()]; !ok {
			p.base[it.Key()] = ""
		}
		before := ""
		op := "create"
		var beforeItem *Item
		if old, ok := have[it.Key()]; ok {
			before, op = Text(old), "update"
			o := old
			beforeItem = &o
		}
		after := it
		p.Changes = append(p.Changes, Change{Kind: it.Kind, Name: it.Name, Op: op, Before: beforeItem, After: &after, Diff: Diff(before, Text(it))})
		state, runs := m.CIState(ctx, in.SourceID, it)
		p.Tests = append(p.Tests, ItemTest{Kind: it.Kind, Name: it.Name, State: state, Runs: runs})
		if s, _ := it.Spec["secret"].(string); s != "" {
			notes = append(notes, "The target needs the shared secret "+s)
		}
	}
	if len(notes) > 0 && len(p.Changes) > 0 {
		p.Changes[0].Notes = append(p.Changes[0].Notes, notes...)
	}
	p.Gates = gates(p, approvals, needCI)
	if m.Compliance != nil {
		p.Gates = append(p.Gates, m.Compliance(ctx, p)...)
	}
	_ = rules
	return p, nil
}

// gates lists what still blocks applying.
func gates(p Promotion, approvals int, needCI bool) []string {
	out := []string{}
	approved := 0
	for _, r := range p.Reviews {
		if r.Approve {
			approved++
		} else {
			out = append(out, r.Reviewer+" rejected it")
		}
	}
	if approved < approvals {
		out = append(out, fmt.Sprintf("Needs %d approval(s), has %d", approvals, approved))
	}
	if needCI {
		for _, t := range p.Tests {
			if t.State != "passed" && t.State != "none" {
				out = append(out, fmt.Sprintf("Tests of %s %s: %s", t.Kind, t.Name, t.State))
			}
		}
	}
	if len(p.Drift) > 0 {
		out = append(out, "The target changed since the request: "+strings.Join(p.Drift, ", ")+"; refresh it")
	}
	// Mocks pin a step's result in test runs, so tests of such a Flow do
	// not exercise the real step: promoting it needs the mocks off.
	for _, c := range p.Changes {
		if c.After == nil || c.After.Kind != "flow" || c.Op == "unchanged" {
			continue
		}
		if ids := MockedSteps(c.After.Spec["definition"]); len(ids) > 0 {
			out = append(out, fmt.Sprintf("Flow %s has steps mocked in tests (%s); turn the mocks off before promoting", c.Name, strings.Join(ids, ", ")))
		}
	}
	return out
}

// MockedSteps lists the IDs of a Flow definition's steps with an enabled
// mock, at any depth (branches, loops and subflow inputs included).
func MockedSteps(definition any) []string {
	var out []string
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			if mock, ok := x["mock"].(map[string]any); ok && mock["enabled"] == true {
				id, _ := x["id"].(string)
				out = append(out, id)
			}
			for _, child := range x {
				walk(child)
			}
		case []any:
			for _, child := range x {
				walk(child)
			}
		}
	}
	walk(definition)
	sort.Strings(out)
	return out
}

func (m *Module) preview(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PromotionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	p, err := m.prepare(r.Context(), platform.CurrentUser(r), in)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) request(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in PromotionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	p, err := m.prepare(r.Context(), u, in)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if len(p.Items) == 0 {
		platform.Error(w, 409, "Nothing differs from the target")
		return
	}
	if p.TargetID != nil {
		in.TargetID = *p.TargetID
	}
	if in.RunAs != "" {
		if _, err := m.user(r.Context(), in.RunAs); err != nil {
			platform.Error(w, 400, "Run as an active administrator")
			return
		}
		if !m.mayRunAs(r.Context(), in.RunAs, u.ID, in.TargetID) {
			platform.Error(w, 403, "Run as yourself or the identity the target workspace's delivery settings name")
			return
		}
	}
	p.ID = platform.ID()
	raw, _ := json.Marshal(p.bundle)
	items, _ := json.Marshal(p.Items)
	base, _ := json.Marshal(p.base)
	_, err = m.DB.Exec(r.Context(), `INSERT INTO promotions(id,source_id,target_id,remote_id,remote_workspace,items,bundle,baseline,message,run_as,created_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11)`, p.ID, in.SourceID, nullable(in.TargetID, in.RemoteID == ""), nullable(in.RemoteID, true), in.RemoteWorkspace,
		items, m.Vault.Seal(string(raw)), base, in.Message, nullable(in.RunAs, true), u.Username)
	if err != nil {
		platform.Error(w, 400, "Choose existing workspaces")
		return
	}
	platform.Audit(m.DB, r, "promotion.request", p.ID, fmt.Sprintf("%d items", len(p.Items)))
	m.writePromotion(w, r, p.ID)
}

func nullable(s string, ok bool) any {
	if s == "" || !ok {
		return nil
	}
	return s
}

const promotionColumns = `p.id::text,p.source_id::text,s.name,p.target_id::text,COALESCE(t.name,COALESCE(x.name,'')||' / '||p.remote_workspace),p.remote_id::text,
 p.remote_workspace,p.items,p.message,COALESCE(p.run_as::text,''),p.status,p.reviews,p.created_by,p.created_at,p.applied_at,p.version,p.result,p.bundle,p.baseline`

func (m *Module) scanPromotion(row pgx.Row) (Promotion, error) {
	var p Promotion
	var items, reviews, result, base []byte
	var sealed string
	err := row.Scan(&p.ID, &p.SourceID, &p.SourceName, &p.TargetID, &p.TargetName, &p.RemoteID, &p.RemoteWorkspace, &items, &p.Message, &p.RunAs,
		&p.Status, &reviews, &p.CreatedBy, &p.CreatedAt, &p.AppliedAt, &p.Version, &result, &sealed, &base)
	if err != nil {
		return p, err
	}
	_ = json.Unmarshal(items, &p.Items)
	_ = json.Unmarshal(reviews, &p.Reviews)
	_ = json.Unmarshal(result, &p.Result)
	_ = json.Unmarshal(base, &p.base)
	if raw, err := m.Vault.Open(sealed); err == nil {
		_ = json.Unmarshal([]byte(raw), &p.bundle)
	}
	return p, nil
}

const promotionFrom = ` FROM promotions p JOIN workspaces s ON s.id=p.source_id LEFT JOIN workspaces t ON t.id=p.target_id LEFT JOIN remote_instances x ON x.id=p.remote_id`

func (m *Module) promotions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	q := r.URL.Query()
	rows, err := m.DB.Query(r.Context(), `SELECT `+promotionColumns+promotionFrom+`
 WHERE ($1='' OR p.source_id::text=$1 OR p.target_id::text=$1) AND ($2='' OR p.status=$2) ORDER BY p.created_at DESC LIMIT 200`, q.Get("workspace"), q.Get("status"))
	if err != nil {
		platform.Error(w, 500, "Could not load promotions")
		return
	}
	defer rows.Close()
	out := []Promotion{}
	for rows.Next() {
		if p, err := m.scanPromotion(rows); err == nil {
			out = append(out, p)
		}
	}
	platform.JSON(w, 200, out)
}

// load reads a promotion with what applying it does now.
func (m *Module) loadPromotion(ctx context.Context, u platform.User, id string) (Promotion, error) {
	p, err := m.scanPromotion(m.DB.QueryRow(ctx, `SELECT `+promotionColumns+promotionFrom+` WHERE p.id::text=$1`, id))
	if err != nil {
		return p, errors.New("Promotion not found")
	}
	if p.Status != "open" {
		return p, nil
	}
	in := PromotionInput{SourceID: p.SourceID, RemoteWorkspace: p.RemoteWorkspace}
	if p.TargetID != nil {
		in.TargetID = *p.TargetID
	}
	if p.RemoteID != nil {
		in.RemoteID = *p.RemoteID
	}
	ctx = trusted(ctx)
	target, approvals, needCI, _, err := m.target(ctx, u, in)
	if err != nil {
		p.Gates = []string{err.Error()}
		return p, nil
	}
	have := map[string]Item{}
	for _, it := range target.Items {
		have[it.Key()] = it
	}
	p.Changes, p.Tests, p.Drift = nil, nil, []string{}
	for _, it := range p.bundle.Items {
		cur, ok := have[it.Key()]
		if (ok && cur.Hash() != p.base[it.Key()]) || (!ok && p.base[it.Key()] != "") {
			p.Drift = append(p.Drift, it.Key())
		}
		before, op := "", "create"
		var beforeItem *Item
		if ok {
			before, op = Text(cur), "update"
			if cur.Hash() == it.Hash() {
				op = "unchanged"
			}
			c := cur
			beforeItem = &c
		}
		after := it
		p.Changes = append(p.Changes, Change{Kind: it.Kind, Name: it.Name, Op: op, Before: beforeItem, After: &after, Diff: Diff(before, Text(it))})
		state, runs := m.CIState(ctx, p.SourceID, it)
		p.Tests = append(p.Tests, ItemTest{Kind: it.Kind, Name: it.Name, State: state, Runs: runs})
	}
	p.Gates = gates(p, approvals, needCI)
	if m.Compliance != nil {
		p.Gates = append(p.Gates, m.Compliance(ctx, p)...)
	}
	return p, nil
}

func (m *Module) writePromotion(w http.ResponseWriter, r *http.Request, id string) {
	p, err := m.loadPromotion(r.Context(), platform.CurrentUser(r), id)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	platform.JSON(w, 200, p)
}

func (m *Module) promotion(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	m.writePromotion(w, r, r.PathValue("id"))
}

func (m *Module) review(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Approve bool   `json:"approve"`
		Comment string `json:"comment"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	u := platform.CurrentUser(r)
	p, err := m.scanPromotion(m.DB.QueryRow(r.Context(), `SELECT `+promotionColumns+promotionFrom+` WHERE p.id::text=$1`, r.PathValue("id")))
	if err != nil {
		platform.Error(w, 404, "Promotion not found")
		return
	}
	if p.Status != "open" {
		platform.Error(w, 409, "This promotion is "+p.Status)
		return
	}
	if p.CreatedBy == u.Username {
		platform.Error(w, 403, "Someone other than the requester reviews a promotion")
		return
	}
	// The two-person rule also keeps out whoever wrote the changes.
	if slices.ContainsFunc(m.authors(r.Context(), p), func(a string) bool { return strings.EqualFold(a, u.Username) }) {
		platform.Error(w, 403, "Someone who did not change the promoted items reviews a promotion")
		return
	}
	kept := []Review{}
	for _, x := range p.Reviews {
		if !x.by(u) {
			kept = append(kept, x)
		}
	}
	kept = append(kept, Review{Reviewer: u.Username, ReviewerID: u.ID, Approve: in.Approve, Comment: strings.TrimSpace(in.Comment), At: time.Now().UTC()})
	raw, _ := json.Marshal(kept)
	if _, err := m.DB.Exec(r.Context(), `UPDATE promotions SET reviews=$2,version=version+1 WHERE id::text=$1`, r.PathValue("id"), string(raw)); err != nil {
		platform.Error(w, 500, "Could not save the review: "+err.Error())
		return
	}
	platform.Audit(m.DB, r, "promotion.review", r.PathValue("id"), fmt.Sprintf("approve=%v", in.Approve))
	m.writePromotion(w, r, r.PathValue("id"))
}

// refresh takes the source's current state and the target's as the new
// baseline; earlier reviews no longer count.
func (m *Module) refresh(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	u := platform.CurrentUser(r)
	old, err := m.loadPromotion(r.Context(), u, r.PathValue("id"))
	if err != nil || old.Status != "open" {
		platform.Error(w, 409, "Refresh an open promotion")
		return
	}
	in := PromotionInput{SourceID: old.SourceID, RemoteWorkspace: old.RemoteWorkspace, Items: old.Items, Message: old.Message, RunAs: old.RunAs}
	if old.TargetID != nil {
		in.TargetID = *old.TargetID
	}
	if old.RemoteID != nil {
		in.RemoteID = *old.RemoteID
	}
	p, err := m.prepare(r.Context(), u, in)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	raw, _ := json.Marshal(p.bundle)
	items, _ := json.Marshal(p.Items)
	base, _ := json.Marshal(p.base)
	// Whoever refreshes chose what is promoted now, so they become the
	// requester and cannot review it; runAs stays only when it still
	// may (see mayRunAs).
	runAs := any(nil)
	if old.RunAs != "" && m.mayRunAs(r.Context(), old.RunAs, u.ID, in.TargetID) {
		runAs = old.RunAs
	}
	_, _ = m.DB.Exec(r.Context(), `UPDATE promotions SET bundle=$2,items=$3,baseline=$4,reviews='[]',created_by=$5,run_as=$6,version=version+1 WHERE id::text=$1`,
		old.ID, m.Vault.Seal(string(raw)), items, base, u.Username, runAs)
	platform.Audit(m.DB, r, "promotion.refresh", old.ID, "")
	m.writePromotion(w, r, old.ID)
}

func (m *Module) closePromotion(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, _ := m.DB.Exec(r.Context(), `UPDATE promotions SET status='closed',version=version+1 WHERE id::text=$1 AND status='open'`, r.PathValue("id"))
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "Close an open promotion")
		return
	}
	platform.Audit(m.DB, r, "promotion.close", r.PathValue("id"), "")
	m.writePromotion(w, r, r.PathValue("id"))
}

// applyPromotion deploys the reviewed items to the target, as the chosen
// identity, once its gates are clear (bypass users skip approvals and
// tests, never drift).
func (m *Module) applyPromotion(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	u := platform.CurrentUser(r)
	p, err := m.loadPromotion(r.Context(), u, r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if p.Status != "open" {
		platform.Error(w, 409, "This promotion is "+p.Status)
		return
	}
	if len(p.Drift) > 0 {
		platform.Error(w, 409, "The target changed since the request ("+strings.Join(p.Drift, ", ")+"); refresh it and review again")
		return
	}
	bypass := false
	if p.TargetID != nil {
		rules, _ := m.rules(r.Context(), *p.TargetID)
		bypass = m.bypasses(r.Context(), rules, u)
	}
	if len(p.Gates) > 0 && !bypass {
		platform.Error(w, 409, strings.Join(p.Gates, "; "))
		return
	}
	// Claim it, so it applies once.
	tag, _ := m.DB.Exec(r.Context(), `UPDATE promotions SET status='applying',version=version+1 WHERE id::text=$1 AND status='open'`, p.ID)
	if tag.RowsAffected() == 0 {
		platform.Error(w, 409, "This promotion is being applied")
		return
	}
	who := u
	if p.RunAs != "" {
		var requester string
		_ = m.DB.QueryRow(r.Context(), `SELECT id::text FROM users WHERE username=$1`, p.CreatedBy).Scan(&requester)
		target := ""
		if p.TargetID != nil {
			target = *p.TargetID
		}
		if !m.mayRunAs(r.Context(), p.RunAs, requester, target) {
			_, _ = m.DB.Exec(r.Context(), `UPDATE promotions SET status='open' WHERE id::text=$1`, p.ID)
			platform.Error(w, 409, "The identity to run as is no longer the requester or the target's configured identity")
			return
		}
		if who, err = m.user(r.Context(), p.RunAs); err != nil {
			_, _ = m.DB.Exec(r.Context(), `UPDATE promotions SET status='open' WHERE id::text=$1`, p.ID)
			platform.Error(w, 409, "The identity to run as is no longer an active administrator")
			return
		}
	}
	message := p.Message
	if message == "" {
		message = "Promoted from " + p.SourceName
	}
	var result []Change
	if p.RemoteID != nil {
		x, e := m.remote(r.Context(), *p.RemoteID)
		if err = e; err == nil {
			var out struct{ Changes []Change }
			err = m.remoteCall(r.Context(), x, "POST", "/api/workspaces/"+url.PathEscape(p.RemoteWorkspace)+"/definitions",
				map[string]any{"bundle": p.bundle, "message": message}, &out)
			result = out.Changes
		}
	} else {
		ctx := context.WithoutCancel(r.Context())
		result, err = m.Apply(ctx, who, *p.TargetID, p.bundle, Options{Message: message, DeployApps: true})
	}
	status := "applied"
	if err != nil {
		result = append(result, Change{Op: "error", Error: err.Error()})
	}
	// Some items applied and others failed: the target now differs from
	// both the source and its earlier state, so say so.
	applied, failed := 0, 0
	for _, c := range result {
		if c.Error != "" {
			failed++
		} else if c.Op != "error" {
			applied++
		}
	}
	if failed > 0 {
		status = "failed"
		if applied > 0 {
			status = "partial"
		}
	}
	raw, _ := json.Marshal(result)
	_, _ = m.DB.Exec(r.Context(), `UPDATE promotions SET status=$2,result=$3,applied_at=now(),version=version+1 WHERE id::text=$1`, p.ID, status, raw)
	if bypass && len(p.Gates) > 0 {
		platform.Audit(m.DB, r, "delivery.protection.bypass", p.ID, strings.Join(p.Gates, "; "))
	}
	platform.Audit(m.DB, r, "promotion.apply", p.ID, status)
	m.writePromotion(w, r, p.ID)
}
