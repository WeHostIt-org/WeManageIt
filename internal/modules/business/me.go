package business

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"wemanageit/internal/platform"
)

// Me is the reader's own page. It needs no right: everyone whose account is
// in the directory has one.
type Me struct {
	Person    Person     `json:"person"`
	Jobs      []Job      `json:"jobs"`
	Documents []Document `json:"documents"`
	// Views are the times someone else opened their private details.
	Views []View `json:"views"`
	// Team are the people below them, however far down, who have not left.
	Team    []Person `json:"team"`
	StandIn StandIn  `json:"standIn"`
	// For are those the reader stands in for today.
	For []string `json:"for"`
	// Policies still to accept, and News for them.
	Policies []Policy `json:"policies"`
	News     []News   `json:"news"`
}

// Managed is what a manager sees about someone below them, as the
// settings allow.
type Managed struct {
	Person Person `json:"person"`
	Jobs   []Job  `json:"jobs"`
	// Documents are only names and last days: HR reads the files.
	Documents []Document     `json:"documents"`
	Pay       map[string]Pay `json:"pay"`
	// SeesDocuments and SeesPay say what the settings allow.
	SeesDocuments bool `json:"seesDocuments"`
	SeesPay       bool `json:"seesPay"`
}

func (m *Module) readMe(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	p, err := m.myself(ctx, m.DB, r)
	if err != nil {
		return nil, err
	}
	out := Me{Person: p, Team: []Person{}, For: []string{}}
	if out.Jobs, err = m.jobs(ctx, m.DB, p); err != nil {
		return nil, err
	}
	for i := range out.Jobs { // notes on jobs are HR's
		out.Jobs[i].Note = ""
	}
	if out.Documents, err = m.documents(ctx, m.DB, `AND d.person_id=$2 AND d.visible ORDER BY d.signing AND d.signed_at IS NULL DESC,d.created_at DESC`, p.ID); err != nil {
		return nil, err
	}
	v, err := m.views(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	out.Views = v.Views
	if out.StandIn, err = m.standInOf(ctx, m.DB, p.ID); err != nil {
		return nil, err
	}
	if out.Policies, err = m.toAccept(ctx, m.DB, p); err != nil {
		return nil, err
	}
	if out.News, err = m.newsFor(ctx, p); err != nil {
		return nil, err
	}
	under, err := below(ctx, m.DB, p.ID)
	if err != nil {
		return nil, err
	}
	if len(under) > 0 {
		in := map[string]bool{}
		for _, id := range under {
			in[id] = true
		}
		all, err := m.people(ctx, m.DB, "")
		if err != nil {
			return nil, err
		}
		for _, x := range all {
			if in[x.ID] && x.State != "left" {
				out.Team = append(out.Team, x)
			}
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT p.name FROM business_standins s JOIN business_people p ON p.id=s.person_id WHERE s.tenant_id=$1 AND s.standin_id=$2 AND $3::date BETWEEN s.from_on AND s.until_on ORDER BY p.name`, owner(ctx), p.ID, m.today())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		out.For = append(out.For, name)
	}
	return out, rows.Err()
}

func (m *Module) readManaged(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	self, err := m.myself(ctx, m.DB, r)
	if err != nil {
		return nil, err
	}
	up, err := overs(ctx, m.DB, r.PathValue("id"))
	if err != nil || !uuidText.MatchString(r.PathValue("id")) {
		return nil, &refusal{404, "Person not found"}
	}
	above := false
	for _, id := range up {
		above = above || id == self.ID
	}
	if !above {
		return nil, &refusal{404, "Person not found"}
	}
	s, err := m.peopleSettings(ctx, m.DB)
	if err != nil {
		return nil, err
	}
	out := Managed{Documents: []Document{}, Pay: map[string]Pay{}, SeesDocuments: s.Managers.Documents, SeesPay: s.Managers.Pay}
	if out.Person, err = m.personByID(ctx, m.DB, r.PathValue("id")); err != nil {
		return nil, err
	}
	if out.Jobs, err = m.jobs(ctx, m.DB, out.Person); err != nil {
		return nil, err
	}
	if s.Managers.Documents {
		if out.Documents, err = m.documents(ctx, m.DB, `AND d.person_id=$2 AND d.visible ORDER BY d.created_at DESC`, out.Person.ID); err != nil {
			return nil, err
		}
	}
	if s.Managers.Pay {
		d, err := m.readPrivate(ctx, m.DB, out.Person.ID)
		if err != nil {
			return nil, err
		}
		out.Pay = d.Pay
	}
	return out, nil
}

// feedOwner checks a calendar address: whose key it is, while they may
// still read what path answers with. It answers itself when not.
func (m *Module) feedOwner(w http.ResponseWriter, r *http.Request, path string) (string, bool) {
	h := w.Header()
	h.Set("Cache-Control", "private, max-age=300")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	if m.Calendar == nil {
		platform.Error(w, 404, "Not found")
		return "", false
	}
	account, err := m.Calendar.Owner(r.Context(), r.URL.Query().Get("token"), path)
	if err == nil {
		return account, true
	}
	var wait interface{ RetryAfter() time.Duration }
	if errors.As(err, &wait) {
		h.Set("Retry-After", strconv.Itoa(int(wait.RetryAfter().Seconds())+1))
		platform.Error(w, 429, err.Error())
		return "", false
	}
	platform.Error(w, 401, "This calendar address is not valid or was revoked")
	return "", false
}
