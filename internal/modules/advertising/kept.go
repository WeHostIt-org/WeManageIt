package advertising

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// Kept is what every small thing the workspace keeps has: brands, products,
// customer profiles, styles, prompts, presets, saved views and searches.
// Each is one row of advertising_kept, with its own fields as JSON.
type Kept struct {
	ID string `json:"id"`
	// Revision is the one a change was made from; 0 for a new one.
	Revision  int       `json:"revision"`
	CreatedBy string    `json:"createdBy"`
	UpdatedBy string    `json:"updatedBy"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (k *Kept) kept() *Kept { return k }

// thing is something kept. check tidies it and refuses what is wrong.
type thing interface {
	kept() *Kept
	title() string
	check(ctx context.Context, m *Module, r *http.Request) error
}

const mostKept = 2000

// readKept lists things of a kind by name; id "" is all of them.
func readKept[T any, P interface {
	*T
	thing
}](ctx context.Context, m *Module, kind, id string) ([]T, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,revision,created_by,updated_by,updated_at,data FROM advertising_kept WHERE tenant_id=$1 AND kind=$2 AND ($3='' OR id::text=$3) ORDER BY lower(name),id`, owner(ctx), kind, id)
	if err != nil {
		return nil, err
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (T, error) {
		var v T
		var k Kept
		var data []byte
		if err := row.Scan(&k.ID, &k.Revision, &k.CreatedBy, &k.UpdatedBy, &k.UpdatedAt, &data); err != nil {
			return v, err
		}
		err := json.Unmarshal(data, &v)
		*P(&v).kept() = k
		return v, err
	})
	if out == nil {
		out = []T{}
	}
	return out, err
}

func oneKept[T any, P interface {
	*T
	thing
}](ctx context.Context, m *Module, kind, id string) (T, error) {
	list, err := readKept[T, P](ctx, m, kind, id)
	if err == nil && len(list) == 1 && id != "" {
		return list[0], nil
	}
	var none T
	if err == nil {
		err = &refusal{404, capital(kind) + " not found"}
	}
	return none, err
}

func saveKept[T any, P interface {
	*T
	thing
}](ctx context.Context, m *Module, r *http.Request, kind string, v *T) error {
	p := P(v)
	if err := p.check(ctx, m, r); err != nil {
		return err
	}
	k := p.kept()
	name, by, now := p.title(), who(r), m.now()
	if name == "" {
		return bad("Give it a name")
	}
	var before []byte
	if k.ID == "" {
		var n int
		if err := m.DB.QueryRow(ctx, `SELECT count(*) FROM advertising_kept WHERE tenant_id=$1 AND kind=$2`, owner(ctx), kind).Scan(&n); err != nil {
			return err
		}
		if n >= mostKept {
			return conflict("There are %d already. Remove some first", mostKept)
		}
		*k = Kept{ID: platform.ID(), Revision: 1, CreatedBy: by, UpdatedBy: by, UpdatedAt: now}
		if _, err := m.DB.Exec(ctx, `INSERT INTO advertising_kept(id,kind,name,data,revision,created_by,updated_by,updated_at,tenant_id) VALUES($1,$2,$3,$4,1,$5,$5,$6,$7)`, k.ID, kind, name, asJSON(v), by, now, owner(ctx)); err != nil {
			return err
		}
	} else {
		was := k.Revision
		old, err := oneKept[T, P](ctx, m, kind, k.ID)
		if err != nil {
			return err
		}
		before = asJSON(old)
		*k = Kept{ID: k.ID, Revision: was + 1, CreatedBy: P(&old).kept().CreatedBy, UpdatedBy: by, UpdatedAt: now}
		tag, err := m.DB.Exec(ctx, `UPDATE advertising_kept SET name=$3,data=$4,revision=revision+1,updated_by=$5,updated_at=$6 WHERE id=$1 AND revision=$2 AND kind=$7`, k.ID, was, name, asJSON(v), by, now, kind)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return changedMeanwhile
		}
	}
	// A draft saves itself while someone types; publishing it is audited.
	if kind != "draft" {
		m.audited(r, "advertising."+kind+".save", k.ID, json.RawMessage(firstJSON(before)), v)
	}
	return nil
}

func firstJSON(b []byte) []byte {
	if len(b) == 0 {
		return []byte("null")
	}
	return b
}

// shelf adds the routes of a kind: list, make, change and remove. gone, when
// set, runs before one is removed.
func shelf[T any, P interface {
	*T
	thing
}](m *Module, mux *http.ServeMux, path, kind, write string, gone func(ctx context.Context, id string) error) {
	base := "/api/advertising/" + path
	mux.HandleFunc("GET "+base, m.at("viewer", func(w http.ResponseWriter, r *http.Request) (any, error) {
		return readKept[T, P](r.Context(), m, kind, "")
	}))
	mux.HandleFunc("POST "+base, m.at(write, func(w http.ResponseWriter, r *http.Request) (any, error) {
		v, ok := input[T](w, r)
		if !ok {
			return raw{}, nil
		}
		*P(&v).kept() = Kept{}
		return &v, saveKept[T, P](r.Context(), m, r, kind, &v)
	}))
	mux.HandleFunc("PUT "+base+"/{id}", m.at(write, func(w http.ResponseWriter, r *http.Request) (any, error) {
		v, ok := input[T](w, r)
		if !ok {
			return raw{}, nil
		}
		P(&v).kept().ID = r.PathValue("id")
		return &v, saveKept[T, P](r.Context(), m, r, kind, &v)
	}))
	mux.HandleFunc("DELETE "+base+"/{id}", m.at(write, func(w http.ResponseWriter, r *http.Request) (any, error) {
		ctx, id := r.Context(), r.PathValue("id")
		old, err := oneKept[T, P](ctx, m, kind, id)
		if err != nil {
			return nil, err
		}
		if gone != nil {
			if err = gone(ctx, id); err != nil {
				return nil, err
			}
		}
		if _, err = m.DB.Exec(ctx, `DELETE FROM advertising_kept WHERE id::text=$1 AND kind=$2`, id, kind); err != nil {
			return nil, err
		}
		m.audited(r, "advertising."+kind+".delete", id, old, nil)
		return nil, nil
	}))
}

// Brand is how a company looks and sounds in its ads.
type Brand struct {
	Kept
	Name string `json:"name"`
	// Colors are the main, second and accent colours, as #rrggbb.
	Main   string `json:"main"`
	Second string `json:"second"`
	Accent string `json:"accent"`
	Font   string `json:"font"`
	// Logo is a picture of the library.
	Logo  string `json:"logo"`
	Voice string `json:"voice"`
	// Never are words no text of the brand may use.
	Never []string `json:"never"`
	// SmallPrint is added to every offer.
	SmallPrint string `json:"smallPrint"`
}

var colour = regexp.MustCompile(`^#[0-9a-f]{6}$`)

func (b *Brand) title() string { return b.Name }
func (b *Brand) check(ctx context.Context, m *Module, _ *http.Request) error {
	b.Name, b.Font, b.Voice, b.SmallPrint = line(b.Name, 120), line(b.Font, 100), block(b.Voice, 2000), block(b.SmallPrint, 500)
	b.Never = lines(b.Never, 200, 80)
	for _, c := range []struct {
		v     *string
		usual string
	}{{&b.Main, "#3b82f6"}, {&b.Second, "#10b981"}, {&b.Accent, "#f59e0b"}} {
		if *c.v = strings.ToLower(strings.TrimSpace(*c.v)); *c.v == "" {
			*c.v = c.usual
		}
		if !colour.MatchString(*c.v) {
			return bad("Write a color as #rrggbb")
		}
	}
	if b.Logo != "" {
		return m.pictures(ctx, []string{b.Logo})
	}
	return nil
}

// neverIn lists the brand's banned words in a text.
func (b *Brand) neverIn(texts ...string) []string {
	out := []string{}
	all := " " + strings.ToLower(strings.Join(texts, " \n ")) + " "
	for _, w := range b.Never {
		re, err := regexp.Compile(`(^|[^\pL\pN])` + regexp.QuoteMeta(strings.ToLower(w)) + `($|[^\pL\pN])`)
		if err == nil && re.MatchString(all) {
			out = append(out, w)
		}
	}
	return out
}

// Product is something a brand sells.
type Product struct {
	Kept
	BrandID     string `json:"brandId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	// Link is where its ads lead when nothing else is chosen.
	Link string `json:"link"`
	// Pictures are pictures of the library.
	Pictures []string `json:"pictures"`
}

func (p *Product) title() string { return p.Name }
func (p *Product) check(ctx context.Context, m *Module, _ *http.Request) error {
	p.Name, p.Description, p.Link = line(p.Name, 200), block(p.Description, 4000), strings.TrimSpace(p.Link)
	if _, err := oneKept[Brand](ctx, m, "brand", p.BrandID); err != nil {
		return bad("Choose the product's brand")
	}
	if p.Link != "" {
		if err := checkLink(p.Link); err != nil {
			return err
		}
	}
	if p.Pictures = lines(p.Pictures, 20, 40); len(p.Pictures) > 0 {
		return m.pictures(ctx, p.Pictures)
	}
	return nil
}

// checkLink refuses what is not a web address people can open.
func checkLink(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || len(s) > 2000 || strings.ContainsAny(s, " \n\t") {
		return bad("%s is not a web address. It starts with https://", clip(s, 80))
	}
	return nil
}

// Profile is who a brand's ads speak to.
type Profile struct {
	Kept
	Name string `json:"name"`
	// Brands it belongs to; none means every brand.
	Brands  []string `json:"brands"`
	Who     string   `json:"who"`
	Problem string   `json:"problem"`
	Goal    string   `json:"goal"`
}

func (p *Profile) title() string { return p.Name }
func (p *Profile) check(ctx context.Context, m *Module, _ *http.Request) error {
	p.Name, p.Who, p.Problem, p.Goal = line(p.Name, 200), block(p.Who, 2000), block(p.Problem, 2000), block(p.Goal, 2000)
	p.Brands = lines(p.Brands, 100, 40)
	for _, id := range p.Brands {
		if _, err := oneKept[Brand](ctx, m, "brand", id); err != nil {
			return bad("One of the profile's brands no longer exists")
		}
	}
	return nil
}

// brandGone removes what belongs to a brand with it. Its pictures stay in
// the library.
func (m *Module) brandGone(ctx context.Context, id string) error {
	_, err := m.DB.Exec(ctx, `DELETE FROM advertising_kept WHERE tenant_id=$1 AND kind='product' AND data->>'brandId'=$2`, owner(ctx), id)
	if err == nil {
		// A profile of only this brand goes too: without a brand it would
		// become everyone's.
		_, err = m.DB.Exec(ctx, `DELETE FROM advertising_kept WHERE tenant_id=$1 AND kind='profile' AND data->'brands'=jsonb_build_array($2::text)`, owner(ctx), id)
	}
	if err == nil {
		_, err = m.DB.Exec(ctx, `UPDATE advertising_kept SET data=jsonb_set(data,'{brands}',(data->'brands')-$2),revision=revision+1 WHERE tenant_id=$1 AND kind='profile' AND data->'brands' ? $2`, owner(ctx), id)
	}
	return err
}
