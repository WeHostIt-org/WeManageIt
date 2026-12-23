package supplychain

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/imageref"
	"wemanageit/internal/platform"
)

// VEX states and justifications, as OpenVEX names them.
var (
	vexStates         = []string{"not_affected", "affected", "fixed", "under_investigation"}
	vexJustifications = []string{"component_not_present", "vulnerable_code_not_present", "vulnerable_code_not_in_execute_path", "vulnerable_code_cannot_be_controlled_by_adversary", "inline_mitigations_already_exist"}
)

// VEX says whether a vulnerability affects a product, and why.
type VEX struct {
	ID            string `json:"id"`
	Vulnerability string `json:"vulnerability"`
	// Product is an image, by name (every version) or by name and digest.
	Product string `json:"product"`
	// Package narrows it to one component: a name, or a package URL.
	Package       string    `json:"package"`
	Status        string    `json:"status"`
	Justification string    `json:"justification"`
	Detail        string    `json:"detail"`
	Author        string    `json:"author"`
	StatedAt      time.Time `json:"statedAt"`
	// ExpiresAt is when a person must look at it again.
	ExpiresAt time.Time `json:"expiresAt"`
	CreatedAt time.Time `json:"createdAt"`
	CreatedBy string    `json:"createdBy"`
	// Current is false when a newer statement about the same replaced it.
	Current bool `json:"current"`
	// Applied and Pending count the images whose findings it covers, and
	// those whose exception waits for an approval.
	Applied int `json:"applied"`
	Pending int `json:"pending"`

	// Lapsed is a statement whose author may not make it any more: it stays
	// listed and suppresses nothing.
	Lapsed bool `json:"lapsed"`

	createdByID, grant string
	// exceptions are the vulnerability exceptions made of it, by SBOM.
	exceptions map[string]string
}

func (v VEX) suppresses() bool { return v.Status == "not_affected" || v.Status == "fixed" }
func (v VEX) about() string {
	return strings.ToUpper(v.Vulnerability) + "\x00" + v.Product + "\x00" + v.Package
}

func (v *VEX) validate(now time.Time) error {
	for _, s := range []*string{&v.Vulnerability, &v.Product, &v.Package, &v.Detail, &v.Author} {
		*s = strings.TrimSpace(*s)
	}
	bad := func(s string, most int) bool {
		return len(s) > most || strings.ContainsFunc(s, func(r rune) bool { return (r < 32 && r != '\n') || r == 127 })
	}
	if v.Vulnerability == "" || bad(v.Vulnerability, 128) || strings.ContainsAny(v.Vulnerability, " \n") {
		return errors.New("Name the vulnerability, such as CVE-2026-1234")
	}
	if !imageref.Valid(v.Product) {
		return errors.New("Name the image, such as registry.example.com/team/web, with a digest for one version only")
	}
	name, _, digest := imageref.Split(v.Product)
	v.Product = imageref.Join(imageref.Full(name), "", digest)
	if bad(v.Package, 500) || bad(v.Detail, 2000) || bad(v.Author, 300) {
		return errors.New("The statement is too long")
	}
	if !slices.Contains(vexStates, v.Status) {
		return errors.New("The status is not_affected, affected, fixed or under_investigation")
	}
	if v.Status != "not_affected" {
		v.Justification = ""
	} else if v.Justification != "" && !slices.Contains(vexJustifications, v.Justification) {
		return errors.New("The justification is not one of the known ones")
	} else if v.Justification == "" && v.Detail == "" {
		return errors.New("Say why it is not affected")
	}
	if v.StatedAt.IsZero() || v.StatedAt.After(now.Add(time.Hour)) {
		v.StatedAt = now
	}
	if v.ExpiresAt.IsZero() {
		v.ExpiresAt = now.AddDate(1, 0, 0)
	}
	if !v.ExpiresAt.After(now) || v.ExpiresAt.After(now.AddDate(1, 0, 1)) {
		return errors.New("Look at it again within a year")
	}
	return nil
}

// PURL is a package URL's parts.
type PURL struct {
	Type, Namespace, Name, Version string
	Qualifiers                     url.Values
}

// ParsePURL reads a package URL.
func ParsePURL(text string) (PURL, bool) {
	rest, ok := strings.CutPrefix(text, "pkg:")
	if !ok || len(text) > 2000 {
		return PURL{}, false
	}
	var p PURL
	rest, _, _ = strings.Cut(rest, "#")
	rest, query, _ := strings.Cut(rest, "?")
	p.Qualifiers, _ = url.ParseQuery(query)
	if i := strings.LastIndex(rest, "@"); i > strings.LastIndex(rest, "/") {
		p.Version, _ = url.PathUnescape(rest[i+1:])
		rest = rest[:i]
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) < 2 {
		return PURL{}, false
	}
	for i := range parts {
		s, err := url.PathUnescape(parts[i])
		if err != nil || s == "" {
			return PURL{}, false
		}
		parts[i] = s
	}
	p.Type = strings.ToLower(parts[0])
	p.Namespace, p.Name = strings.Join(parts[1:len(parts)-1], "/"), parts[len(parts)-1]
	switch p.Type {
	case "pypi":
		p.Name = strings.ReplaceAll(strings.ToLower(p.Name), "_", "-")
	case "deb", "apk", "rpm", "github", "bitbucket", "composer", "oci":
		p.Namespace, p.Name = strings.ToLower(p.Namespace), strings.ToLower(p.Name)
	}
	return p, true
}

// String writes it in its one normal form, without qualifiers.
func (p PURL) String() string {
	out := "pkg:" + p.Type + "/"
	if p.Namespace != "" {
		for _, s := range strings.Split(p.Namespace, "/") {
			out += url.PathEscape(s) + "/"
		}
	}
	out = strings.ReplaceAll(out, "@", "%40") + strings.ReplaceAll(url.PathEscape(p.Name), "@", "%40")
	if p.Version != "" {
		out += "@" + url.PathEscape(p.Version)
	}
	return out
}

// Package is the name scanners report the package under.
func (p PURL) Package() string {
	switch p.Type {
	case "deb", "apk", "rpm", "pypi", "nuget", "gem", "cargo":
		return p.Name
	case "maven":
		return p.Namespace + ":" + p.Name
	}
	return strings.TrimPrefix(p.Namespace+"/"+p.Name, "/")
}

// image reads a VEX document's product as an image reference.
func image(product string) string {
	p, ok := ParsePURL(product)
	if !ok {
		return strings.TrimPrefix(product, "docker://")
	}
	if p.Type != "oci" && p.Type != "docker" {
		return ""
	}
	name := p.Qualifiers.Get("repository_url")
	if name == "" {
		name = strings.TrimPrefix(p.Namespace+"/"+p.Name, "/")
	}
	digest := ""
	if imageref.ValidDigest(p.Version) {
		digest = p.Version
	}
	return imageref.Join(name, "", digest)
}

// maxStatements bounds one document.
const maxStatements = 5000

// readVEX reads an OpenVEX or CycloneDX document. skipped counts what names
// no image.
func readVEX(raw []byte) (list []VEX, skipped int, err error) {
	var head struct {
		Context   string `json:"@context"`
		BOMFormat string `json:"bomFormat"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return nil, 0, errors.New("The document is not JSON")
	}
	add := func(v VEX, product string) {
		if v.Product = image(product); v.Product == "" || !imageref.Valid(v.Product) {
			skipped++
			return
		}
		list = append(list, v)
	}
	switch {
	case strings.HasPrefix(head.Context, "https://openvex.dev/ns"):
		var doc struct {
			Author     string    `json:"author"`
			Timestamp  time.Time `json:"timestamp"`
			Statements []struct {
				Vulnerability json.RawMessage   `json:"vulnerability"`
				Products      []json.RawMessage `json:"products"`
				Status        string            `json:"status"`
				Justification string            `json:"justification"`
				Impact        string            `json:"impact_statement"`
				Action        string            `json:"action_statement"`
				Timestamp     time.Time         `json:"timestamp"`
			} `json:"statements"`
		}
		if json.Unmarshal(raw, &doc) != nil {
			return nil, 0, errors.New("The OpenVEX document could not be read")
		}
		for _, s := range doc.Statements {
			var name string
			if json.Unmarshal(s.Vulnerability, &name) != nil {
				var v struct {
					Name string `json:"name"`
				}
				_ = json.Unmarshal(s.Vulnerability, &v)
				name = v.Name
			}
			v := VEX{Vulnerability: name, Status: s.Status, Justification: s.Justification, Detail: strings.TrimSpace(s.Impact + " " + s.Action), Author: doc.Author, StatedAt: s.Timestamp}
			if v.StatedAt.IsZero() {
				v.StatedAt = doc.Timestamp
			}
			for _, raw := range s.Products {
				var p struct {
					ID         string `json:"@id"`
					Components []struct {
						ID string `json:"@id"`
					} `json:"subcomponents"`
				}
				if json.Unmarshal(raw, &p.ID) != nil && json.Unmarshal(raw, &p) != nil {
					skipped++
					continue
				}
				if len(p.Components) == 0 {
					add(v, p.ID)
				}
				for _, c := range p.Components {
					v.Package = c.ID
					add(v, p.ID)
				}
			}
			if len(list)+skipped > maxStatements {
				return nil, 0, errors.New("The document has too many statements")
			}
		}
	case head.BOMFormat == "CycloneDX":
		var doc struct {
			Metadata struct {
				Timestamp time.Time `json:"timestamp"`
				Component struct {
					Ref  string `json:"bom-ref"`
					PURL string `json:"purl"`
				} `json:"component"`
			} `json:"metadata"`
			Components []struct {
				Ref  string `json:"bom-ref"`
				PURL string `json:"purl"`
			} `json:"components"`
			Vulnerabilities []struct {
				ID       string `json:"id"`
				Analysis struct {
					State         string `json:"state"`
					Justification string `json:"justification"`
					Detail        string `json:"detail"`
				} `json:"analysis"`
				Affects []struct {
					Ref string `json:"ref"`
				} `json:"affects"`
			} `json:"vulnerabilities"`
		}
		if json.Unmarshal(raw, &doc) != nil {
			return nil, 0, errors.New("The CycloneDX document could not be read")
		}
		states := map[string]string{"not_affected": "not_affected", "false_positive": "not_affected", "exploitable": "affected", "resolved": "fixed", "resolved_with_pedigree": "fixed", "in_triage": "under_investigation"}
		whys := map[string]string{"code_not_present": "vulnerable_code_not_present", "code_not_reachable": "vulnerable_code_not_in_execute_path", "protected_by_mitigating_control": "inline_mitigations_already_exist", "protected_at_runtime": "inline_mitigations_already_exist", "protected_at_perimeter": "inline_mitigations_already_exist", "protected_by_compiler": "inline_mitigations_already_exist"}
		names := map[string]string{}
		for _, c := range doc.Components {
			names[c.Ref] = c.PURL
		}
		product := doc.Metadata.Component.PURL
		for _, x := range doc.Vulnerabilities {
			if x.Analysis.State == "" {
				continue
			}
			v := VEX{Vulnerability: x.ID, Status: states[x.Analysis.State], Justification: whys[x.Analysis.Justification], Detail: x.Analysis.Detail, StatedAt: doc.Metadata.Timestamp}
			if v.Status == "not_affected" && v.Justification == "" && v.Detail == "" {
				v.Detail = "Stated as " + strings.ReplaceAll(x.Analysis.State, "_", " ") + "."
			}
			for _, a := range x.Affects {
				if a.Ref == doc.Metadata.Component.Ref {
					v.Package = ""
					add(v, product)
				} else if v.Package = names[a.Ref]; v.Package == "" {
					// An unknown reference must not widen to the whole image.
					skipped++
				} else {
					add(v, product)
				}
			}
			if len(list)+skipped > maxStatements {
				return nil, 0, errors.New("The document has too many statements")
			}
		}
	default:
		return nil, 0, errors.New("Use an OpenVEX or CycloneDX JSON document")
	}
	return list, skipped, nil
}

func (m *Module) vex(ctx context.Context) ([]VEX, error) {
	rows, err := m.DB.Query(ctx, `SELECT v.id::text,v.vulnerability,v.product,v.package,v.status,v.justification,v.detail,v.author,v.stated_at,v.expires_at,v.created_at,v.created_by,v.created_by_id,v.created_grant,v.exceptions,
 (SELECT count(*) FROM vuln_exceptions x WHERE x.status='approved' AND x.id::text IN (SELECT value FROM jsonb_each_text(v.exceptions))),
 (SELECT count(*) FROM vuln_exceptions x WHERE x.status='pending' AND x.id::text IN (SELECT value FROM jsonb_each_text(v.exceptions)))
 FROM supply_vex v ORDER BY v.stated_at DESC,v.created_at DESC,v.id`)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (VEX, error) {
		var v VEX
		err := r.Scan(&v.ID, &v.Vulnerability, &v.Product, &v.Package, &v.Status, &v.Justification, &v.Detail, &v.Author, &v.StatedAt, &v.ExpiresAt, &v.CreatedAt, &v.CreatedBy, &v.createdByID, &v.grant, &v.exceptions, &v.Applied, &v.Pending)
		return v, err
	})
	if err != nil {
		return nil, err
	}
	current(list)
	// A statement counts as long as its author could still make it: someone
	// who lost the role, was suspended or is gone suppresses nothing.
	allowed := map[[2]string]bool{}
	for i := range list {
		who := [2]string{list[i].createdByID, list[i].grant}
		ok, known := allowed[who]
		if !known {
			ok = m.Permits != nil && m.Permits(ctx, who[0], who[1])
			allowed[who] = ok
		}
		list[i].Lapsed = !ok
	}
	return list, nil
}

// current marks the newest statement about each vulnerability and product:
// the list is newest first.
func current(list []VEX) {
	seen := map[string]bool{}
	for i := range list {
		if key := list[i].about(); !seen[key] {
			seen[key], list[i].Current = true, true
		}
	}
}

// settle makes the vulnerability exceptions say what the current statements
// do: new ones for images they cover now, none for statements that were
// replaced, removed or have run out.
func (m *Module) settle(ctx context.Context) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var mine bool
	if err = tx.QueryRow(ctx, `SELECT pg_try_advisory_xact_lock(hashtext(current_schema() || ':wmi.supplychain.vex'))`).Scan(&mine); err != nil || !mine {
		return err
	}
	list, err := m.vex(ctx)
	if err != nil {
		return err
	}
	applies := func(v VEX) bool { return v.Current && v.suppresses() && !v.Lapsed && v.ExpiresAt.After(m.now()) }
	var failed error
	for _, v := range list {
		if applies(v) {
			continue
		}
		for artifact, id := range v.exceptions {
			if err = m.Withdraw(ctx, id); err == nil {
				_, err = m.DB.Exec(ctx, `UPDATE supply_vex SET exceptions=exceptions-$2::text WHERE id::text=$1`, v.ID, artifact)
			}
			if err != nil {
				failed = err
			}
		}
	}
	for _, v := range list {
		if !applies(v) {
			continue
		}
		name, _, digest := imageref.Split(v.Product)
		rows, err := m.DB.Query(ctx, `SELECT DISTINCT a.id::text,a.digests FROM vuln_artifacts a WHERE a.kind IN ('image','sbom') AND a.digests<>'[]'
 AND EXISTS(SELECT 1 FROM vuln_findings f WHERE f.artifact_id=a.id AND f.resolved_at IS NULL AND (lower(f.advisory)=lower($1) OR lower($1) IN (SELECT lower(x) FROM unnest(f.aliases) x)))`, v.Vulnerability)
		if err != nil {
			return err
		}
		type artifact struct {
			ID      string
			Digests []string
		}
		found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[artifact])
		if err != nil {
			return err
		}
		pkg, version := v.Package, ""
		if p, ok := ParsePURL(v.Package); ok {
			pkg, version = p.Package(), p.Version
		}
		for _, a := range found {
			// One that people rejected or revoked is not asked for again.
			if v.exceptions[a.ID] != "" || !slices.ContainsFunc(a.Digests, func(d string) bool {
				return repositoryOf(d) == name && (digest == "" || strings.HasSuffix(d, "@"+digest))
			}) {
				continue
			}
			why := strings.ReplaceAll(v.Justification, "_", " ")
			if v.Status == "fixed" {
				why = "fixed in this image"
			}
			reason := "VEX statement"
			if v.Author != "" {
				reason += " by " + v.Author
			}
			reason += ": " + strings.Trim(why+". "+v.Detail, ". ") + "."
			id, err := m.Suppress(ctx, Suppression{Advisory: v.Vulnerability, Package: pkg, Version: version, Artifact: a.ID, Reason: reason, Until: v.ExpiresAt, Actor: platform.User{ID: v.createdByID, Username: v.CreatedBy}})
			if err != nil {
				failed = err
				continue
			}
			if id == "" {
				continue
			}
			if _, err = m.DB.Exec(ctx, `UPDATE supply_vex SET exceptions=exceptions||jsonb_build_object($2::text,$3::text) WHERE id::text=$1`, v.ID, a.ID, id); err != nil {
				_ = m.Withdraw(ctx, id)
				failed = err
			}
		}
	}
	return failed
}

func (m *Module) settleQuietly(ctx context.Context) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Minute)
	defer cancel()
	if err := m.settle(ctx); err != nil {
		slog.ErrorContext(ctx, "Supply chain: VEX statements could not be applied", "error", err)
	}
}

// openVEX writes the current statements as an OpenVEX document.
func openVEX(list []VEX, id string, now time.Time, out io.Writer) error {
	type product struct {
		ID         string              `json:"@id"`
		Components []map[string]string `json:"subcomponents,omitempty"`
	}
	type statement struct {
		Vulnerability map[string]string `json:"vulnerability"`
		Timestamp     time.Time         `json:"timestamp"`
		Products      []product         `json:"products"`
		Status        string            `json:"status"`
		Justification string            `json:"justification,omitempty"`
		Impact        string            `json:"impact_statement,omitempty"`
		Action        string            `json:"action_statement,omitempty"`
	}
	statements := []statement{}
	for _, v := range list {
		if !v.Current {
			continue
		}
		name, _, digest := imageref.Split(v.Product)
		p := product{ID: "pkg:oci/" + url.PathEscape(name[strings.LastIndex(name, "/")+1:])}
		if digest != "" {
			p.ID += "@" + url.QueryEscape(digest)
		}
		p.ID += "?repository_url=" + url.QueryEscape(name)
		if v.Package != "" {
			p.Components = []map[string]string{{"@id": v.Package}}
		}
		s := statement{Vulnerability: map[string]string{"name": v.Vulnerability}, Timestamp: v.StatedAt, Products: []product{p}, Status: v.Status, Justification: v.Justification}
		if v.Status == "affected" {
			if s.Action = v.Detail; s.Action == "" {
				s.Action = "No action stated."
			}
		} else {
			s.Impact = v.Detail
		}
		statements = append(statements, s)
	}
	e := json.NewEncoder(out)
	e.SetIndent("", "  ")
	return e.Encode(map[string]any{"@context": "https://openvex.dev/ns/v0.2.0", "@id": "urn:uuid:" + id, "author": "WeManageIt", "timestamp": now, "version": 1, "statements": statements})
}
