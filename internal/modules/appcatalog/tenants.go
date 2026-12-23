package appcatalog

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/appmanifest"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
)

// Offer is which apps tenants may install: none, the official catalog's,
// or a list. Scope 0 is every tenant without its own.
type Offer struct {
	TenantID int64    `json:"tenantId"`
	Tenant   string   `json:"tenant"`
	Mode     string   `json:"mode"`
	Apps     []string `json:"apps"`
}

var appKey = regexp.MustCompile(`^[a-z0-9-]{1,40}/[a-z0-9][a-z0-9-]{0,47}$`)

// Offers is what every tenant may install.
type Offers struct {
	Default Offer   `json:"default"`
	Tenants []Offer `json:"tenants"`
}

func (m *Module) getTenants(w http.ResponseWriter, r *http.Request) {
	ctx := tenant.AsPlatform(r.Context())
	out := Offers{Offer{Mode: "none", Apps: []string{}}, []Offer{}}
	rows, err := m.DB.Query(ctx, `SELECT a.scope,COALESCE(t.name,''),a.mode,a.apps FROM appcat_tenants a LEFT JOIN tenants t ON t.id=a.scope WHERE a.scope=0 OR t.id IS NOT NULL ORDER BY t.name`)
	if err != nil {
		platform.Error(w, 500, "Could not load what tenants may install")
		return
	}
	defer rows.Close()
	for rows.Next() {
		var o Offer
		if err := rows.Scan(&o.TenantID, &o.Tenant, &o.Mode, &o.Apps); err != nil {
			platform.Error(w, 500, "Could not read what tenants may install")
			return
		}
		if o.TenantID == 0 {
			out.Default = o
		} else {
			out.Tenants = append(out.Tenants, o)
		}
	}
	platform.JSON(w, 200, out)
}

func (m *Module) putTenants(w http.ResponseWriter, r *http.Request) {
	var in struct {
		TenantID int64    `json:"tenantId"`
		Mode     string   `json:"mode"`
		Apps     []string `json:"apps"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := tenant.AsPlatform(r.Context())
	if in.TenantID != 0 {
		var ok bool
		if err := m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tenants WHERE id=$1)`, in.TenantID).Scan(&ok); err != nil || !ok {
			platform.Error(w, 404, "Tenant not found")
			return
		}
	}
	if in.Mode == "default" && in.TenantID != 0 {
		if _, err := m.DB.Exec(ctx, `DELETE FROM appcat_tenants WHERE scope=$1`, in.TenantID); err != nil {
			platform.Error(w, 500, "Could not save what tenants may install")
			return
		}
	} else {
		if !slices.Contains([]string{"none", "listed", "official"}, in.Mode) {
			platform.Error(w, 400, "Choose no apps, the official ones or a list")
			return
		}
		if in.Mode != "listed" || in.Apps == nil {
			in.Apps = []string{}
		}
		if len(in.Apps) > appmanifest.MaxApps || slices.ContainsFunc(in.Apps, func(s string) bool { return !appKey.MatchString(s) }) {
			platform.Error(w, 400, "Choose apps of the catalog")
			return
		}
		if _, err := m.DB.Exec(ctx, `INSERT INTO appcat_tenants(scope,mode,apps,updated_by) VALUES($1,$2,$3,$4) ON CONFLICT(scope) DO UPDATE SET mode=$2,apps=$3,updated_by=$4,updated_at=now()`,
			in.TenantID, in.Mode, in.Apps, platform.CurrentUser(r).Username); err != nil {
			platform.Error(w, 500, "Could not save what tenants may install")
			return
		}
	}
	platform.Audit(m.DB, r, "appcatalog.tenants.save", fmt.Sprintf("tenant/%d", in.TenantID), "success")
	m.getTenants(w, r)
}

// ErrNotOffered is an app a tenant may not install, or that is not there:
// the two are not told apart.
var ErrNotOffered = errors.New("App not found")

// offered reads the catalog as the platform and keeps what a tenant may
// install: apps on its list that ask for nothing beyond their containers.
func (m *Module) offered(ctx context.Context, t int64) ([]found, error) {
	ctx = tenant.AsPlatform(ctx)
	mode, list := "none", []string{}
	err := m.DB.QueryRow(ctx, `SELECT mode,apps FROM appcat_tenants WHERE scope IN (0,$1) ORDER BY scope DESC LIMIT 1`, t).Scan(&mode, &list)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}
	out := []found{}
	if mode == "none" {
		return out, nil
	}
	apps, err := m.catalog(ctx, "", "")
	if err != nil {
		return nil, err
	}
	for _, a := range apps {
		if (mode == "official" && a.source != OfficialSource) || (mode == "listed" && !slices.Contains(list, a.key())) {
			continue
		}
		if in, err := a.manifest.Preview(); err != nil || len(in.Dangers()) > 0 || len(a.manifest.Requires) > 0 {
			continue
		}
		out = append(out, a)
	}
	return out, nil
}

// TenantApp is an app as a tenant sees it.
type TenantApp struct {
	Card
	Description string                 `json:"description"`
	Notes       string                 `json:"notes"`
	Links       appmanifest.Links      `json:"links"`
	Variables   []appmanifest.Variable `json:"variables"`
	Images      []string               `json:"images"`
}

// TenantApps lists what a tenant may install.
func (m *Module) TenantApps(ctx context.Context, t int64) (any, error) {
	list, err := m.offered(ctx, t)
	if err != nil {
		return nil, err
	}
	out := []TenantApp{}
	for _, f := range list {
		c := card(f, 0)
		// A catalog's address and id are the platform's.
		a := TenantApp{Card: c, Description: f.manifest.Description, Notes: f.manifest.Notes, Links: f.manifest.Links, Variables: f.manifest.Variables, Images: []string{}}
		if in, err := f.manifest.Preview(); err == nil {
			for _, i := range in.Images {
				if !slices.Contains(a.Images, i.Image) {
					a.Images = append(a.Images, i.Image)
				}
			}
		}
		out = append(out, a)
	}
	return out, nil
}

// TenantDefinition renders an app for a tenant's own Stack: with limits on
// every service, and refused when the values make it ask for more than its
// own containers. The tenant's workload policy checks the result again.
func (m *Module) TenantDefinition(ctx context.Context, t int64, source, app, name, address string, values map[string]string) (string, error) {
	list, err := m.offered(ctx, t)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(list, func(f found) bool { return f.source == source && f.manifest.ID == app })
	if i < 0 {
		return "", ErrNotOffered
	}
	o := Options{Address: strings.TrimSpace(address)}
	a := list[i].manifest
	if err := o.check(a); err != nil {
		return "", err
	}
	resolved, _, err := a.Resolve(values)
	if err != nil {
		return "", err
	}
	host := o.Address
	if host == "" {
		host = "localhost"
	}
	url := "http://" + host
	if a.Web != nil {
		url += ":" + resolved[a.Web.PortVariable]
	}
	all := map[string]string{"APP_NAME": name, "APP_URL": url, "APP_HOST": host}
	for k, v := range resolved {
		all[k] = v
	}
	s, err := a.Render(all)
	if err != nil {
		return "", err
	}
	in, err := appmanifest.Inspect(s)
	if err != nil {
		return "", err
	}
	if d := in.Dangers(); len(d) > 0 {
		return "", errors.New(d[0].Service + ": " + d[0].Detail + ". That is not allowed inside a tenant")
	}
	return a.Limit(s)
}
