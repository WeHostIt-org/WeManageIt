package supplychain

import (
	"bytes"
	"context"
	"encoding/csv"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/imageref"
	"wemanageit/internal/modules/software"
	"wemanageit/internal/platform"
)

// Overview is the numbers and settings of the page.
type Overview struct {
	Settings Settings `json:"settings"`
	Images   int      `json:"images"`
	// Verified, Unverified and Unsigned count images by their signatures;
	// the rest was not checked.
	Verified   int `json:"verified"`
	Unverified int `json:"unverified"`
	Unsigned   int `json:"unsigned"`
	// WithSBOM counts images with a component list, and Bases those on an
	// outdated or retired base.
	WithSBOM int `json:"withSbom"`
	Bases    int `json:"bases"`
	// Denied and Unlisted count components by their licences.
	Denied     int `json:"denied"`
	Unlisted   int `json:"unlisted"`
	Roots      int `json:"roots"`
	Rules      int `json:"rules"`
	Statements int `json:"statements"`
}

// Decision is what the rules said about a deployment.
type Decision struct {
	ID          string    `json:"id"`
	At          time.Time `json:"at"`
	Environment string    `json:"environment"`
	Subject     string    `json:"subject"`
	Outcome     string    `json:"outcome"`
	Reasons     []string  `json:"reasons"`
}

// SBOMInput is a component list from a build pipeline.
type SBOMInput struct {
	// Image is the image with its digest, as it was pushed.
	Image   string `json:"image"`
	StackID string `json:"stackId"`
	// Content is a CycloneDX or SPDX JSON document.
	Content string `json:"content"`
}

// VEXDocument is an OpenVEX or CycloneDX document to take in.
type VEXDocument struct {
	Content string `json:"content"`
}

// VEXImport says what became of a document.
type VEXImport struct {
	Added int `json:"added"`
	// Known were there before; Skipped name no image.
	Known   int `json:"known"`
	Skipped int `json:"skipped"`
}

// CheckRequest asks to check an image's signatures now.
type CheckRequest struct {
	Reference string `json:"reference"`
	Digest    string `json:"digest"`
}

// RulesInput are the deploy rules, in order.
type RulesInput struct {
	Rules []Rule `json:"rules"`
}

// Register adds the routes. Everyone who reads vulnerabilities reads this;
// operators and pipelines hand in component lists; administrators decide.
func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/supply-chain", m.overview)
	mux.HandleFunc("PUT /api/supply-chain/settings", m.saveSettings)
	mux.HandleFunc("GET /api/supply-chain/components", m.components)
	mux.HandleFunc("GET /api/supply-chain/images", m.listImages)
	mux.HandleFunc("POST /api/supply-chain/images/check", m.checkImage)
	mux.HandleFunc("GET /api/supply-chain/sboms", m.listDocuments)
	mux.HandleFunc("POST /api/supply-chain/sboms", m.addDocument)
	mux.HandleFunc("GET /api/supply-chain/roots", m.listRoots)
	mux.HandleFunc("POST /api/supply-chain/roots", m.saveRoot)
	mux.HandleFunc("PUT /api/supply-chain/roots/{id}", m.saveRoot)
	mux.HandleFunc("DELETE /api/supply-chain/roots/{id}", m.removeRoot)
	mux.HandleFunc("GET /api/supply-chain/rules", m.listRules)
	mux.HandleFunc("PUT /api/supply-chain/rules", m.saveRules)
	mux.HandleFunc("GET /api/supply-chain/decisions", m.decisions)
	mux.HandleFunc("GET /api/supply-chain/licences", m.licences)
	mux.HandleFunc("GET /api/supply-chain/licences/export", m.exportLicences)
	mux.HandleFunc("GET /api/supply-chain/licence-exceptions", m.listLicenceExceptions)
	mux.HandleFunc("POST /api/supply-chain/licence-exceptions", m.addLicenceException)
	mux.HandleFunc("DELETE /api/supply-chain/licence-exceptions/{id}", m.removeLicenceException)
	mux.HandleFunc("GET /api/supply-chain/vex", m.listVEX)
	mux.HandleFunc("POST /api/supply-chain/vex", m.addVEX)
	mux.HandleFunc("POST /api/supply-chain/vex/import", m.importVEX)
	mux.HandleFunc("GET /api/supply-chain/vex/export", m.exportVEX)
	mux.HandleFunc("DELETE /api/supply-chain/vex/{id}", m.removeVEX)
}

func reader(w http.ResponseWriter, r *http.Request) bool {
	return platform.RequireRole(w, r, "viewer", "operator", "admin")
}

func admin(w http.ResponseWriter, r *http.Request) bool {
	return platform.RequireRole(w, r, "admin")
}

func fail(w http.ResponseWriter, what string) { platform.Error(w, 500, "Could not "+what) }

// everywhere reports whether the person may see every Server; what names no
// Server they may see is then kept from them.
func (m *Module) everywhere(w http.ResponseWriter, r *http.Request) (bool, []string, bool) {
	all, envs, err := m.Scope(r.Context(), platform.CurrentUser(r))
	if err != nil {
		fail(w, "read what you may see")
		return false, nil, false
	}
	if envs == nil {
		envs = []string{}
	}
	return all, envs, true
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	var o Overview
	var err error
	if o.Settings, err = m.settings(ctx); err != nil {
		fail(w, "load the supply chain")
		return
	}
	images, err := m.images(ctx, u)
	if err == nil {
		o.Images = len(images)
		for _, i := range images {
			if i.Check != nil {
				switch i.Check.State {
				case Verified:
					o.Verified++
				case Unverified:
					o.Unverified++
				case Unsigned:
					o.Unsigned++
				}
			}
			if i.SBOMID != "" || len(i.Documents) > 0 {
				o.WithSBOM++
			}
			if i.Base.Outdated || i.Base.Retired {
				o.Bases++
			}
		}
		var report LicenceReport
		if report, err = m.licenceReport(ctx, u, Denied, 0); err == nil {
			o.Denied, o.Unlisted = report.Counts[Denied], report.Counts[Unlisted]
			err = m.DB.QueryRow(ctx, `SELECT (SELECT count(*) FROM supply_roots),(SELECT count(*) FROM supply_rules WHERE enabled),(SELECT count(*) FROM supply_vex)`).Scan(&o.Roots, &o.Rules, &o.Statements)
		}
	}
	if err != nil {
		fail(w, "load the supply chain")
		return
	}
	platform.JSON(w, 200, o)
}

func (m *Module) saveSettings(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var in Settings
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	before, err := m.settings(ctx)
	if err != nil {
		fail(w, "save the settings")
		return
	}
	if !m.change(w, r, "supply-chain.settings", "supply-chain", before, in, func(tx pgx.Tx) (int64, error) {
		tag, err := tx.Exec(ctx, `UPDATE supply_settings SET public_hosts=$1,recheck_hours=$2,allow_licences=$3,deny_licences=$4,releases=$5,version=version+1 WHERE version=$6`, in.PublicHosts, in.RecheckHours, in.AllowLicences, in.DenyLicences, jsonOf(in.Releases), in.Version)
		return tag.RowsAffected(), err
	}) {
		return
	}
	in.Version++
	platform.JSON(w, 200, in)
}

// change saves something and its audit entry together. No row changed means
// that someone else was first, or that it is gone.
func (m *Module) change(w http.ResponseWriter, r *http.Request, action, resource string, before, after any, do func(tx pgx.Tx) (int64, error)) bool {
	ctx := r.Context()
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		fail(w, "save it")
		return false
	}
	defer tx.Rollback(ctx)
	n, err := do(tx)
	if err == nil && n == 0 {
		platform.Error(w, 409, "Someone else changed or removed it; reload and try again")
		return false
	}
	if err == nil {
		err = platform.AuditTx(ctx, tx, r, action, resource, "success", before, after)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		fail(w, "save it")
		return false
	}
	return true
}

// ---- components and images --------------------------------------------------------

func (m *Module) components(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	q := r.URL.Query()
	f := software.Filter{Query: strings.TrimSpace(q.Get("q")), Name: strings.TrimSpace(q.Get("name")), Version: strings.TrimSpace(q.Get("version")), License: strings.TrimSpace(q.Get("licence")), Documents: true}
	if text := strings.TrimSpace(q.Get("purl")); text != "" {
		p, ok := ParsePURL(text)
		if !ok {
			platform.Error(w, 400, "A package URL looks like pkg:npm/lodash@4.17.21")
			return
		}
		f.PURL = p.String()
	}
	limit, offset := 100, 0
	if n, err := strconv.Atoi(q.Get("limit")); err == nil && n > 0 && n <= 500 {
		limit = n
	}
	if n, err := strconv.Atoi(q.Get("offset")); err == nil && n > 0 {
		offset = n
	}
	page, err := m.Software.Fleet(r.Context(), platform.CurrentUser(r), f, limit, offset)
	if err != nil {
		var pe interface{ SQLState() string }
		if errors.As(err, &pe) || errors.Is(err, context.Canceled) {
			fail(w, "search the components")
		} else {
			platform.Error(w, 400, err.Error())
		}
		return
	}
	platform.JSON(w, 200, page)
}

func (m *Module) listImages(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	list, err := m.images(r.Context(), platform.CurrentUser(r))
	if err != nil {
		fail(w, "load the images")
		return
	}
	platform.JSON(w, 200, list)
}

// checkImage checks an image that runs; another one is not looked up, so
// this cannot make Core ask a registry about anything.
func (m *Module) checkImage(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	var in CheckRequest
	if !platform.Decode(w, r, &in) {
		return
	}
	list, err := m.images(r.Context(), platform.CurrentUser(r))
	if err != nil {
		fail(w, "load the images")
		return
	}
	at := slices.IndexFunc(list, func(i ImageRow) bool { return i.Reference == in.Reference && i.Digest == in.Digest })
	if at < 0 {
		platform.Error(w, 404, "No Server runs this image")
		return
	}
	if in.Digest == "" {
		platform.Error(w, 400, "This image was not pulled from a registry, so nothing shows who made it")
		return
	}
	c, err := m.checked(r.Context(), list[at].environment, repositoryOf(in.Reference), in.Digest, true)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, c)
}

func (m *Module) listDocuments(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	all, _, ok := m.everywhere(w, r)
	if !ok {
		return
	}
	list, err := m.documents(r.Context())
	if err != nil {
		fail(w, "load the component lists")
		return
	}
	if !all {
		// Someone limited to some Servers sees those of the images there.
		images, err := m.images(r.Context(), platform.CurrentUser(r))
		if err != nil {
			fail(w, "load the component lists")
			return
		}
		list = slices.DeleteFunc(list, func(d Document) bool {
			return !slices.ContainsFunc(images, func(i ImageRow) bool { return i.Digest == d.Digest })
		})
	}
	platform.JSON(w, 200, list)
}

func (m *Module) addDocument(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "operator", "admin") {
		return
	}
	var in SBOMInput
	if !platform.DecodeLimit(w, r, &in, 48<<20) {
		return
	}
	in.Image = strings.TrimSpace(in.Image)
	name, _, digest := imageref.Split(in.Image)
	if !imageref.Valid(in.Image) || !imageref.ValidDigest(digest) {
		platform.Error(w, 400, "Name the image with its digest, such as registry.example.com/team/web@sha256:…")
		return
	}
	if len(in.Content) > 32<<20 {
		platform.Error(w, 400, "Component lists are limited to 32 MiB")
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	if in.StackID != "" {
		all, envs, ok := m.everywhere(w, r)
		if !ok {
			return
		}
		var found bool
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM stacks WHERE id::text=$1 AND ($2 OR environment_id::text=ANY($3)))`, in.StackID, all, envs).Scan(&found) != nil || !found {
			platform.Error(w, 400, "The Stack was not found")
			return
		}
	}
	if _, err := software.Parse([]byte(in.Content)); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	repository := imageref.Full(name)
	artifact, format, err := m.SaveSBOM(ctx, u, repository, []string{repository + "@" + digest}, []byte(in.Content))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	d := Document{ID: platform.ID(), SBOMID: artifact, Repository: repository, Digest: digest, StackID: in.StackID, Format: format, CreatedAt: m.now(), CreatedBy: u.Username}
	if !m.change(w, r, "supply-chain.sbom.add", repository+"@"+digest, nil, map[string]any{"format": format, "sbom": artifact}, func(tx pgx.Tx) (int64, error) {
		var stack any
		if in.StackID != "" {
			stack = in.StackID
		}
		err := tx.QueryRow(ctx, `INSERT INTO supply_documents(id,artifact_id,repository,digest,stack_id,format,created_at,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT(repository,digest,format) DO UPDATE SET artifact_id=EXCLUDED.artifact_id,stack_id=EXCLUDED.stack_id,created_at=EXCLUDED.created_at,created_by=EXCLUDED.created_by RETURNING id::text`,
			d.ID, artifact, repository, digest, stack, format, d.CreatedAt, d.CreatedBy).Scan(&d.ID)
		return 1, err
	}) {
		return
	}
	_ = m.DB.QueryRow(ctx, `SELECT components FROM vuln_artifacts WHERE id::text=$1`, artifact).Scan(&d.Components)
	platform.JSON(w, 201, d)
}

// ---- trust and rules -----------------------------------------------------------------

func (m *Module) listRoots(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	list, err := m.roots(r.Context())
	if err != nil {
		fail(w, "load what is trusted")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) saveRoot(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var in Root
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := in.validate(); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	in.CreatedAt, in.CreatedBy = m.now(), platform.CurrentUser(r).Username
	action := "supply-chain.root.save"
	if id == "" {
		id, action = platform.ID(), "supply-chain.root.add"
	}
	if !m.change(w, r, action, id, nil, map[string]string{"name": in.Name, "kind": in.Kind, "fingerprint": in.Fingerprint}, func(tx pgx.Tx) (int64, error) {
		if r.PathValue("id") == "" {
			tag, err := tx.Exec(ctx, `INSERT INTO supply_roots(id,kind,name,content,logs,fingerprint,created_at,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8)`, id, in.Kind, in.Name, in.Content, in.Logs, in.Fingerprint, in.CreatedAt, in.CreatedBy)
			return tag.RowsAffected(), err
		}
		tag, err := tx.Exec(ctx, `UPDATE supply_roots SET name=$2,content=$3,logs=$4,fingerprint=$5,version=version+1 WHERE id::text=$1 AND kind=$6 AND version=$7`, id, in.Name, in.Content, in.Logs, in.Fingerprint, in.Kind, in.Version)
		return tag.RowsAffected(), err
	}) {
		return
	}
	list, _ := m.roots(ctx)
	for _, x := range list {
		if x.ID == id {
			in = x
		}
	}
	platform.JSON(w, 200, in)
}

func (m *Module) removeRoot(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	id := r.PathValue("id")
	rules, err := m.rules(r.Context())
	if err != nil {
		fail(w, "read the rules")
		return
	}
	for _, x := range rules {
		if slices.ContainsFunc(x.Signers, func(s Signer) bool { return s.Root == id }) {
			platform.Error(w, 409, "The rule "+x.Name+" uses it. Change the rule first")
			return
		}
	}
	if m.change(w, r, "supply-chain.root.remove", id, nil, nil, func(tx pgx.Tx) (int64, error) {
		tag, err := tx.Exec(r.Context(), `DELETE FROM supply_roots WHERE id::text=$1`, id)
		return tag.RowsAffected(), err
	}) {
		platform.JSON(w, 200, map[string]bool{"ok": true})
	}
}

func (m *Module) listRules(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	list, err := m.rules(r.Context())
	if err != nil {
		fail(w, "load the rules")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) saveRules(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var in RulesInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	roots, err := m.roots(ctx)
	if err != nil {
		fail(w, "save the rules")
		return
	}
	if len(in.Rules) > 100 {
		platform.Error(w, 400, "At most 100 rules")
		return
	}
	for i := range in.Rules {
		if err = in.Rules[i].validate(roots); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
		in.Rules[i].ID = platform.ID()
	}
	before, err := m.rules(ctx)
	if err != nil {
		fail(w, "save the rules")
		return
	}
	if !m.change(w, r, "supply-chain.rules", "supply-chain", before, in.Rules, func(tx pgx.Tx) (int64, error) {
		if _, err := tx.Exec(ctx, `DELETE FROM supply_rules`); err != nil {
			return 0, err
		}
		for i, x := range in.Rules {
			if _, err := tx.Exec(ctx, `INSERT INTO supply_rules(id,position,name,enabled,mode,images,environment_ids,signers,repositories) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
				x.ID, i, x.Name, x.Enabled, x.Mode, x.Images, x.EnvironmentIDs, jsonOf(x.Signers), x.Repositories); err != nil {
				return 0, err
			}
		}
		return 1, nil
	}) {
		return
	}
	m.listRules(w, r)
}

func (m *Module) decisions(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	all, envs, ok := m.everywhere(w, r)
	if !ok {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id::text,at,environment,subject,outcome,reasons FROM supply_decisions WHERE $1 OR environment_id::text=ANY($2) ORDER BY at DESC,id LIMIT 200`, all, envs)
	if err != nil {
		fail(w, "load the decisions")
		return
	}
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Decision])
	if err != nil {
		fail(w, "load the decisions")
		return
	}
	platform.JSON(w, 200, list)
}

// ---- licences ----------------------------------------------------------------------------

func (m *Module) licences(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	verdict := r.URL.Query().Get("verdict")
	if verdict != "" && !slices.Contains(verdicts, verdict) {
		platform.Error(w, 400, "The verdict is allowed, excepted, unlisted, unknown or denied")
		return
	}
	report, err := m.licenceReport(r.Context(), platform.CurrentUser(r), verdict, 500)
	if err != nil {
		fail(w, "load the licences")
		return
	}
	platform.JSON(w, 200, report)
}

// cell keeps a spreadsheet from running what an image's publisher wrote.
func cell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

func (m *Module) exportLicences(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	report, err := m.licenceReport(r.Context(), platform.CurrentUser(r), "", 100000)
	if err != nil {
		fail(w, "load the licences")
		return
	}
	var b bytes.Buffer
	c := csv.NewWriter(&b)
	_ = c.Write([]string{"component", "version", "package_url", "licences", "verdict", "exception_until", "servers", "runs_in"})
	for _, x := range report.Rows {
		until := ""
		if x.Until != nil {
			until = x.Until.Format(time.DateOnly)
		}
		_ = c.Write([]string{cell(x.Name), cell(x.Version), cell(x.PURL), cell(strings.Join(x.Licences, "; ")), x.Verdict, until, strconv.Itoa(x.Servers), cell(strings.Join(x.Uses, "; "))})
	}
	c.Flush()
	platform.Audit(m.DB, r, "supply-chain.licences.export", "supply-chain", "success")
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="licences.csv"`)
	_, _ = w.Write(b.Bytes())
}

func (m *Module) listLicenceExceptions(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	list, err := m.licenceExceptions(r.Context())
	if err != nil {
		fail(w, "load the exceptions")
		return
	}
	platform.JSON(w, 200, list)
}

func (m *Module) addLicenceException(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var in LicenceException
	if !platform.Decode(w, r, &in) {
		return
	}
	both, err := patterns([]string{in.Component, in.Licence}, 2)
	in.Reason = strings.TrimSpace(in.Reason)
	now := m.now()
	switch {
	case err != nil || len(both) != 2:
		platform.Error(w, 400, "Name the component and the licence")
		return
	case in.Reason == "" || len(in.Reason) > 1000:
		platform.Error(w, 400, "Give a reason, in at most 1000 characters")
		return
	case !in.ExpiresAt.After(now) || in.ExpiresAt.After(now.AddDate(2, 0, 1)):
		platform.Error(w, 400, "An exception ends within two years")
		return
	}
	in.ID, in.Component, in.Licence, in.CreatedAt, in.CreatedBy, in.Expired = platform.ID(), both[0], both[1], now, platform.CurrentUser(r).Username, false
	if m.change(w, r, "supply-chain.licence-exception.add", in.ID, nil, in, func(tx pgx.Tx) (int64, error) {
		tag, err := tx.Exec(r.Context(), `INSERT INTO supply_licence_exceptions(id,component,licence,reason,expires_at,created_at,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)`, in.ID, in.Component, in.Licence, in.Reason, in.ExpiresAt, in.CreatedAt, in.CreatedBy)
		return tag.RowsAffected(), err
	}) {
		platform.JSON(w, 201, in)
	}
}

func (m *Module) removeLicenceException(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	if m.change(w, r, "supply-chain.licence-exception.remove", r.PathValue("id"), nil, nil, func(tx pgx.Tx) (int64, error) {
		tag, err := tx.Exec(r.Context(), `DELETE FROM supply_licence_exceptions WHERE id::text=$1`, r.PathValue("id"))
		return tag.RowsAffected(), err
	}) {
		platform.JSON(w, 200, map[string]bool{"ok": true})
	}
}

// ---- VEX -------------------------------------------------------------------------------------

func (m *Module) listVEX(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	list, err := m.vex(r.Context())
	if err != nil {
		fail(w, "load the statements")
		return
	}
	platform.JSON(w, 200, list)
}

// keep saves statements; those that are there already are left alone.
func (m *Module) keep(w http.ResponseWriter, r *http.Request, action, resource string, list []VEX) (int64, bool) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	var added int64
	ok := m.change(w, r, action, resource, nil, map[string]int{"statements": len(list)}, func(tx pgx.Tx) (int64, error) {
		for _, v := range list {
			tag, err := tx.Exec(ctx, `INSERT INTO supply_vex(id,vulnerability,product,package,status,justification,detail,author,stated_at,expires_at,created_at,created_by,created_by_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)
 ON CONFLICT(vulnerability,product,package,status,stated_at) DO NOTHING`, v.ID, v.Vulnerability, v.Product, v.Package, v.Status, v.Justification, v.Detail, v.Author, v.StatedAt, v.ExpiresAt, m.now(), u.Username, u.ID)
			if err != nil {
				return 0, err
			}
			added += tag.RowsAffected()
		}
		return 1, nil
	})
	if ok {
		m.settleQuietly(ctx)
	}
	return added, ok
}

func (m *Module) addVEX(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var v VEX
	if !platform.Decode(w, r, &v) {
		return
	}
	v.StatedAt, v.Author = time.Time{}, platform.CurrentUser(r).Username
	if err := v.validate(m.now()); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	v.ID = platform.ID()
	if _, ok := m.keep(w, r, "supply-chain.vex.add", v.ID, []VEX{v}); !ok {
		return
	}
	list, err := m.vex(r.Context())
	if err != nil {
		fail(w, "load the statement")
		return
	}
	for _, x := range list {
		if x.ID == v.ID {
			v = x
		}
	}
	platform.JSON(w, 201, v)
}

func (m *Module) importVEX(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	var in VEXDocument
	if !platform.DecodeLimit(w, r, &in, 12<<20) {
		return
	}
	list, skipped, err := readVEX([]byte(in.Content))
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	for i := range list {
		if err = list[i].validate(m.now()); err != nil {
			platform.Error(w, 400, "Statement "+strconv.Itoa(i+1)+": "+err.Error())
			return
		}
		list[i].ID = platform.ID()
	}
	added, ok := m.keep(w, r, "supply-chain.vex.import", "supply-chain", list)
	if ok {
		platform.JSON(w, 200, VEXImport{Added: int(added), Known: len(list) - int(added), Skipped: skipped})
	}
}

func (m *Module) exportVEX(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	list, err := m.vex(r.Context())
	if err != nil {
		fail(w, "load the statements")
		return
	}
	var b bytes.Buffer
	if err = openVEX(list, platform.ID(), m.now(), &b); err != nil {
		fail(w, "write the document")
		return
	}
	platform.Audit(m.DB, r, "supply-chain.vex.export", "supply-chain", "success")
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", `attachment; filename="vex.openvex.json"`)
	_, _ = w.Write(b.Bytes())
}

func (m *Module) removeVEX(w http.ResponseWriter, r *http.Request) {
	if !admin(w, r) {
		return
	}
	ctx, id := r.Context(), r.PathValue("id")
	list, err := m.vex(ctx)
	if err != nil {
		fail(w, "load the statement")
		return
	}
	for _, v := range list {
		if v.ID != id {
			continue
		}
		// Its exceptions end first, so none outlives the statement.
		for _, x := range v.exceptions {
			if err = m.Withdraw(ctx, x); err != nil {
				fail(w, "end what the statement covers")
				return
			}
		}
	}
	if m.change(w, r, "supply-chain.vex.remove", id, nil, nil, func(tx pgx.Tx) (int64, error) {
		tag, err := tx.Exec(ctx, `DELETE FROM supply_vex WHERE id::text=$1`, id)
		return tag.RowsAffected(), err
	}) {
		m.settleQuietly(ctx)
		platform.JSON(w, 200, map[string]bool{"ok": true})
	}
}
