package business

import (
	"net/http"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
)

// Asset is something in the inventory that a company's work runs on: a
// server, a website or a monitor. It stays in the inventory.
type Asset struct {
	ID       string `json:"id"`
	Key      string `json:"key"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Health   string `json:"health"`
	Location string `json:"location"`
}

// Links are a company's assets.
type Links struct {
	Assets []Asset `json:"assets"`
	// Hidden counts those the caller may not see, or that are gone.
	Hidden int `json:"hidden"`
}

// AllLinks are the assets of every company, once each, with whose they are.
type AllLinks struct {
	Links
	// Companies are the companies of each asset, by its ID.
	Companies map[string][]Ref `json:"companies"`
}

const maxLinks = 500

func (m *Module) allLinks(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	rows, err := m.DB.Query(ctx, `SELECT l.asset_id::text,c.id::text,c.name FROM business_links l JOIN business_companies c ON c.id=l.company_id WHERE l.tenant_id=$1 AND c.archived_at IS NULL ORDER BY lower(c.name),c.id LIMIT 20000`, owner(ctx))
	if err != nil {
		return nil, err
	}
	whose, ids := map[string][]Ref{}, []string{}
	var id string
	var c Ref
	if _, err = pgx.ForEachRow(rows, []any{&id, &c.ID, &c.Name}, func() error {
		if whose[id] == nil {
			ids = append(ids, id)
		}
		whose[id] = append(whose[id], c)
		return nil
	}); err != nil {
		return nil, err
	}
	out := AllLinks{Links: Links{Assets: []Asset{}, Hidden: len(ids)}, Companies: map[string][]Ref{}}
	if len(ids) == 0 || m.Assets == nil {
		return out, nil
	}
	list, err := m.Assets(r, ids)
	if err != nil {
		return nil, err
	}
	for _, a := range list {
		out.Assets, out.Companies[a.ID] = append(out.Assets, a), whose[a.ID]
	}
	out.Hidden = max(0, len(ids)-len(list))
	return out, nil
}

func (m *Module) listLinks(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx := r.Context()
	c, err := companyByID(ctx, m.DB, r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	rows, err := m.DB.Query(ctx, `SELECT asset_id::text FROM business_links WHERE tenant_id=$1 AND company_id=$2`, owner(ctx), c.ID)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	out := Links{Assets: []Asset{}, Hidden: len(ids)}
	if len(ids) == 0 || m.Assets == nil {
		return out, nil
	}
	list, err := m.Assets(r, ids)
	if err != nil {
		return nil, err
	}
	if list != nil {
		out.Assets = list
	}
	out.Hidden = max(0, len(ids)-len(list))
	return out, nil
}

func (m *Module) addLink(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("asset")
	if !uuidText.MatchString(id) || m.Assets == nil {
		return nil, &refusal{404, "Not found in the inventory"}
	}
	// Only what the person can see, so that nobody learns of the rest.
	list, err := m.Assets(r, []string{id})
	if err != nil {
		return nil, err
	}
	if len(list) == 0 {
		return nil, &refusal{404, "Not found in the inventory"}
	}
	a := list[0]
	return a, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		c, err := companyByID(ctx, tx, r.PathValue("id"))
		if err != nil {
			return err
		}
		var n int
		if err = tx.QueryRow(ctx, `SELECT count(*) FROM business_links WHERE company_id=$1`, c.ID).Scan(&n); err != nil {
			return err
		}
		if n >= maxLinks {
			return conflict("A company has at most %d linked servers and monitors", maxLinks)
		}
		tag, err := tx.Exec(ctx, `INSERT INTO business_links(tenant_id,company_id,asset_id,created_by) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, owner(ctx), c.ID, a.ID, who(r))
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return audit(ctx, tx, r, "business.company.link", c.Name+"/"+a.Name, nil, a)
	})
}

func (m *Module) removeLink(_ http.ResponseWriter, r *http.Request) (any, error) {
	ctx, id := r.Context(), r.PathValue("asset")
	return nil, pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		c, err := companyByID(ctx, tx, r.PathValue("id"))
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM business_links WHERE tenant_id=$1 AND company_id=$2 AND asset_id::text=$3`, owner(ctx), c.ID, id)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		return audit(ctx, tx, r, "business.company.unlink", c.Name+"/"+id, nil, nil)
	})
}

// incidents lists those of one company's servers and monitors, or of every
// company's. They stay in Incidents, which decides who may read them.
func (m *Module) incidents(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, q := r.Context(), r.URL.Query()
	rows, err := m.DB.Query(ctx, `SELECT DISTINCT l.asset_id::text FROM business_links l JOIN business_companies c ON c.id=l.company_id WHERE l.tenant_id=$1 AND ($2='' AND c.archived_at IS NULL OR c.id::text=$2) LIMIT 20000`, owner(ctx), q.Get("company"))
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 || m.Incidents == nil {
		return map[string]any{"items": []any{}, "next": 0}, nil
	}
	ask := r.Clone(ctx)
	ask.URL.RawQuery = url.Values{"on": {strings.Join(ids, ",")}, "state": {"all"}, "limit": {"100"}, "before": {q.Get("before")}}.Encode()
	m.Incidents(w, ask)
	return answered{}, nil
}
