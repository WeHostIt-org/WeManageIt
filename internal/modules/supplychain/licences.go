package supplychain

import (
	"context"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/imageref"
	"wemanageit/internal/platform"
)

// Verdicts on a licence, from best to worst.
const (
	Allowed  = "allowed"
	Excepted = "excepted"
	Unlisted = "unlisted" // on neither list, while there is an allow list
	NoData   = "unknown"  // the component list names no licence
	Denied   = "denied"
)

var verdicts = []string{Allowed, Excepted, Unlisted, NoData, Denied}

func rank(v string) int {
	for i, x := range verdicts {
		if x == v {
			return i
		}
	}
	return len(verdicts)
}

func matches(list []string, licence string) bool {
	for _, p := range list {
		if imageref.Glob(strings.ToLower(p), strings.ToLower(licence)) {
			return true
		}
	}
	return false
}

// one judges a single licence. Deny wins over allow.
func (s Settings) one(licence string) string {
	switch {
	case licence == "" || strings.EqualFold(licence, "NOASSERTION") || strings.EqualFold(licence, "NONE"):
		return NoData
	case matches(s.DenyLicences, licence):
		return Denied
	case len(s.AllowLicences) == 0 || matches(s.AllowLicences, licence):
		return Allowed
	}
	return Unlisted
}

// judge judges what a component list says about one component: every entry
// counts, and each may be an SPDX expression. With OR the best choice
// counts, with AND the worst part.
func (s Settings) judge(licences []string) string {
	if len(licences) == 0 {
		return NoData
	}
	worst := Allowed
	for _, l := range licences {
		if v := s.expression(l); rank(v) > rank(worst) {
			worst = v
		}
	}
	return worst
}

func (s Settings) expression(text string) string {
	if len(text) > 5000 {
		return NoData
	}
	p := parser{s: s, tokens: strings.Fields(strings.NewReplacer("(", " ( ", ")", " ) ").Replace(text))}
	if len(p.tokens) == 0 {
		return NoData
	}
	v, ok := p.or(0)
	if !ok || p.at != len(p.tokens) {
		// Not an expression, such as "GNU General Public License": one name.
		return s.one(strings.TrimSpace(text))
	}
	return v
}

type parser struct {
	s      Settings
	tokens []string
	at     int
}

func (p *parser) next(word string) bool {
	if p.at < len(p.tokens) && strings.EqualFold(p.tokens[p.at], word) {
		p.at++
		return true
	}
	return false
}

func (p *parser) or(depth int) (string, bool) {
	best, ok := p.and(depth)
	for ok && p.next("OR") {
		var v string
		if v, ok = p.and(depth); ok && rank(v) < rank(best) {
			best = v
		}
	}
	return best, ok
}

func (p *parser) and(depth int) (string, bool) {
	worst, ok := p.term(depth)
	for ok && p.next("AND") {
		var v string
		if v, ok = p.term(depth); ok && rank(v) > rank(worst) {
			worst = v
		}
	}
	return worst, ok
}

func (p *parser) term(depth int) (string, bool) {
	if depth > 50 || p.at >= len(p.tokens) {
		return "", false
	}
	if p.next("(") {
		v, ok := p.or(depth + 1)
		return v, ok && p.next(")")
	}
	word := p.tokens[p.at]
	switch strings.ToUpper(word) {
	case ")", "AND", "OR", "WITH":
		return "", false
	}
	p.at++
	if p.next("WITH") {
		if p.at >= len(p.tokens) {
			return "", false
		}
		// "GPL-2.0-only WITH Classpath-exception-2.0" may be listed as it
		// is, which wins over a pattern for the licence; if not, the licence
		// counts.
		whole := word + " WITH " + p.tokens[p.at]
		p.at++
		if matches(combined(p.s.DenyLicences), whole) {
			return Denied, true
		}
		if matches(combined(p.s.AllowLicences), whole) {
			return Allowed, true
		}
	}
	return p.s.one(word), true
}

// combined are the patterns that name a licence with an exception.
func combined(list []string) []string {
	out := []string{}
	for _, p := range list {
		if strings.Contains(strings.ToUpper(p), " WITH ") {
			out = append(out, p)
		}
	}
	return out
}

// LicenceException allows a licence for some components until a day.
type LicenceException struct {
	ID string `json:"id"`
	// Component and Licence are patterns.
	Component string    `json:"component"`
	Licence   string    `json:"licence"`
	Reason    string    `json:"reason"`
	ExpiresAt time.Time `json:"expiresAt"`
	Expired   bool      `json:"expired"`
	CreatedAt time.Time `json:"createdAt"`
	CreatedBy string    `json:"createdBy"`
}

func (m *Module) licenceExceptions(ctx context.Context) ([]LicenceException, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,component,licence,reason,expires_at,expires_at<=$1,created_at,created_by FROM supply_licence_exceptions ORDER BY expires_at,id`, m.now())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (LicenceException, error) {
		var x LicenceException
		err := r.Scan(&x.ID, &x.Component, &x.Licence, &x.Reason, &x.ExpiresAt, &x.Expired, &x.CreatedAt, &x.CreatedBy)
		return x, err
	})
}

// LicenceRow is one component with the licences its image's component list
// names, and the verdict on them.
type LicenceRow struct {
	Name     string   `json:"name"`
	Version  string   `json:"version"`
	PURL     string   `json:"purl"`
	Licences []string `json:"licences"`
	Verdict  string   `json:"verdict"`
	// Until is the end of the exception that allows it.
	Until   *time.Time `json:"until"`
	Servers int        `json:"servers"`
	// Uses are up to ten containers it runs in.
	Uses []string `json:"uses"`
}

// LicenceReport is what runs, by verdict, with the rows of one or of all
// that need attention.
type LicenceReport struct {
	Counts map[string]int `json:"counts"`
	Rows   []LicenceRow   `json:"rows"`
	// More is how many rows were left out.
	More int `json:"more"`
}

// except applies the exceptions to a row that is not allowed.
func (r *LicenceRow) except(list []LicenceException) {
	if r.Verdict == Allowed {
		return
	}
	text := strings.Join(r.Licences, " AND ")
	for _, x := range list {
		if x.Expired || !imageref.Glob(strings.ToLower(x.Component), strings.ToLower(r.Name)) || !imageref.Glob(strings.ToLower(x.Licence), strings.ToLower(text)) {
			continue
		}
		if until := x.ExpiresAt; r.Until == nil || until.After(*r.Until) {
			r.Verdict, r.Until = Excepted, &until
		}
	}
}

// licenceReport judges every component that runs where u may look.
func (m *Module) licenceReport(ctx context.Context, u platform.User, verdict string, most int) (LicenceReport, error) {
	out := LicenceReport{Counts: map[string]int{}, Rows: []LicenceRow{}}
	for _, v := range verdicts {
		out.Counts[v] = 0
	}
	settings, err := m.settings(ctx)
	if err != nil {
		return out, err
	}
	exceptions, err := m.licenceExceptions(ctx)
	if err != nil {
		return out, err
	}
	all, envs, err := m.Scope(ctx, u)
	if err != nil {
		return out, err
	}
	rows, err := m.DB.Query(ctx, `SELECT min(c.name),c.version,min(c.purl),c.licenses,count(DISTINCT l.environment_id),(array_agg(DISTINCT CASE WHEN a.kind='host' THEN 'operating system' ELSE l.resource END))[1:10]
 FROM software_components c JOIN vuln_links l ON l.artifact_id=c.artifact_id JOIN vuln_artifacts a ON a.id=c.artifact_id WHERE $1 OR l.environment_id::text=ANY($2)
 GROUP BY lower(c.name),c.version,c.ecosystem,c.licenses ORDER BY lower(min(c.name)),c.version`, all, envs)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	known := map[string]string{}
	for rows.Next() {
		var r LicenceRow
		if err = rows.Scan(&r.Name, &r.Version, &r.PURL, &r.Licences, &r.Servers, &r.Uses); err != nil {
			return out, err
		}
		key := strings.Join(r.Licences, "\x00")
		v, ok := known[key]
		if !ok {
			v = settings.judge(r.Licences)
			known[key] = v
		}
		r.Verdict = v
		r.except(exceptions)
		out.Counts[r.Verdict]++
		if r.Verdict != verdict && (verdict != "" || r.Verdict == Allowed) {
			continue
		}
		if len(out.Rows) >= most {
			out.More++
			continue
		}
		out.Rows = append(out.Rows, r)
	}
	return out, rows.Err()
}
