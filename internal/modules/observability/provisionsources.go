package observability

// Data sources in a provisioning bundle.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"wemanageit/internal/telemetry/sources"
)

// ProvisionSource is a data source in a bundle.
type ProvisionSource struct {
	UID          string                     `json:"uid"`
	Name         string                     `json:"name"`
	Kind         string                     `json:"kind"`
	URL          string                     `json:"url"`
	Settings     map[string]any             `json:"settings"`
	Secrets      map[string]ProvisionSecret `json:"secrets"`
	AllowPrivate bool                       `json:"allowPrivate"`
	// ViaAgent is a server, by name or ID.
	ViaAgent  string `json:"viaAgent"`
	IsDefault bool   `json:"isDefault"`
	// Groups and Users, by name or ID, limit who can use it.
	Groups []string `json:"groups"`
	Users  []string `json:"users"`
}

// ProvisionSecret is a credential: its value, or the name of an
// environment variable of Core that holds it (or, with _FILE after the
// name, the path of a file that does).
type ProvisionSecret struct {
	Value string `json:"value"`
	Env   string `json:"env"`
}

// Only variables made for bundles can be named, so that a bundle cannot
// send Core's own secrets to a data source.
const secretEnvPrefix = "OBSERVE_SECRET_"

func (s ProvisionSecret) read() (string, error) {
	switch {
	case (s.Value == "") == (s.Env == ""):
		return "", fmt.Errorf("give a value or an env")
	case s.Value != "":
		return s.Value, nil
	case !strings.HasPrefix(s.Env, secretEnvPrefix):
		return "", fmt.Errorf("env must begin with %s", secretEnvPrefix)
	}
	if v := os.Getenv(s.Env); v != "" {
		return v, nil
	}
	if path := os.Getenv(s.Env + "_FILE"); path != "" {
		if text, err := os.ReadFile(path); err == nil && len(text) > 0 && len(text) <= 64<<10 {
			return strings.TrimRight(string(text), "\r\n"), nil
		}
		return "", fmt.Errorf("the file %s_FILE names cannot be read", s.Env)
	}
	return "", fmt.Errorf("%s is not set on the server", s.Env)
}

type wantedSource struct {
	uid string
	old *storedSource
	in  DatasourceInput
}

type sourcePlan struct {
	changes   []ProvisionChange
	save      []wantedSource
	drop      []storedSource
	sensitive bool
	kinds     map[string]string // uid to kind, of sources the bundle makes
}

// known takes out the queries of data sources the bundle makes, once they
// can be alerted on, and refuses those of data sources it drops.
func (p sourcePlan) known(qs []ruleQuery) ([]ruleQuery, error) {
	out := []ruleQuery{}
	for _, q := range qs {
		if kind, ok := p.kinds[q.UID]; ok && q.Expr == nil {
			if k, _ := sources.Lookup(kind); !k.Caps.Alerting && !k.Caps.Metrics {
				return nil, badRule("%s: %s cannot be used for alerting", q.RefID, k.Name)
			}
			continue
		}
		if slices.ContainsFunc(p.drop, func(s storedSource) bool { return s.UID == q.UID }) {
			return nil, badRule("%s: the bundle no longer has the data source %q", q.RefID, q.UID)
		}
		out = append(out, q)
	}
	return out, nil
}

var sourceUID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,60}$`)

func (m *Module) planSources(ctx context.Context, source string, list []ProvisionSource) (sourcePlan, error) {
	p := sourcePlan{kinds: map[string]string{}}
	have, err := m.loadSources(ctx, "")
	if err != nil {
		return p, err
	}
	byUID, byName := map[string]*storedSource{}, map[string]string{}
	for i := range have {
		byUID[have[i].UID], byName[have[i].Name] = &have[i], have[i].UID
	}
	want, names, def := map[string]bool{}, map[string]bool{}, ""
	for _, s := range list {
		want[s.UID] = true
	}
	seen := map[string]bool{}
	for _, s := range list {
		in, old := DatasourceInput{}, byUID[s.UID]
		err := func() (err error) {
			switch {
			case !sourceUID.MatchString(s.UID) || strings.HasPrefix(s.UID, "wmi-"):
				return fmt.Errorf("uid: 1 to 60 letters, digits, dashes and underscores, not beginning with wmi-")
			case seen[s.UID]:
				return fmt.Errorf("the bundle names the uid %s twice", s.UID)
			case old != nil && old.Provisioned != source:
				return fmt.Errorf("a data source with the uid %s exists and is not from this source", s.UID)
			case old != nil && old.Kind != s.Kind:
				return fmt.Errorf("a data source's kind cannot change; give the new one another uid")
			case s.IsDefault && def != "":
				return fmt.Errorf("%s is the default already", def)
			}
			seen[s.UID] = true
			in = DatasourceInput{Name: s.Name, Kind: s.Kind, URL: s.URL, Settings: nonNil(s.Settings), Secrets: map[string]*string{},
				AllowPrivate: s.AllowPrivate, IsDefault: s.IsDefault}
			if in.ViaAgent, err = m.idNamed(ctx, "environments", "name", "server", s.ViaAgent); err != nil {
				return err
			}
			for name, secret := range s.Secrets {
				v, err := secret.read()
				if err != nil {
					return fmt.Errorf("secrets: %s: %v", name, err)
				}
				in.Secrets[name] = &v
			}
			for _, g := range s.Groups {
				id, err := m.idNamed(ctx, "iam_groups", "name", "group", g)
				if err != nil {
					return err
				}
				in.Groups = append(in.Groups, id)
			}
			for _, u := range s.Users {
				id, err := m.idNamed(ctx, "users", "username", "user", u)
				if err != nil {
					return err
				}
				in.Users = append(in.Users, id)
			}
			if err := m.validate(ctx, &in); err != nil {
				return err
			}
			// Even one the bundle drops: sources go last.
			if uid, taken := byName[in.Name]; names[in.Name] || taken && uid != s.UID {
				return fmt.Errorf("another data source has this name")
			}
			names[in.Name] = true
			return nil
		}()
		name := s.Name
		if name == "" {
			name = s.UID
		}
		if err != nil {
			p.changes = append(p.changes, ProvisionChange{Kind: "datasource", Name: name, Action: "error", Error: err.Error()})
			continue
		}
		if s.IsDefault {
			def = in.Name
		}
		p.kinds[s.UID] = s.Kind
		action := "create"
		if old != nil {
			if action = "update"; m.sameSource(old, in) {
				action = "unchanged"
			}
		}
		p.changes = append(p.changes, ProvisionChange{Kind: "datasource", Name: name, Action: action})
		if action != "unchanged" {
			p.save = append(p.save, wantedSource{s.UID, old, in})
			// A new URL would receive the credentials, so any change to a
			// source that has them counts.
			p.sensitive = p.sensitive || sensitiveChange(nil, in) || old != nil && sensitiveChange(old, in)
		}
	}
	for _, s := range have {
		if s.Provisioned == source && !want[s.UID] {
			p.drop = append(p.drop, s)
			p.changes = append(p.changes, ProvisionChange{Kind: "datasource", Name: s.Name, Action: "delete"})
		}
	}
	return p, nil
}

// idNamed finds the row of a table that a bundle names, by name or ID.
func (m *Module) idNamed(ctx context.Context, table, column, what, name string) (string, error) {
	if name == "" {
		return "", nil
	}
	var id string
	err := m.DB.QueryRow(ctx, `SELECT id::text FROM `+table+` WHERE lower(`+column+`)=lower($1) OR id::text=$1 ORDER BY id::text=$1 DESC, `+column+`=$1 DESC LIMIT 1`, name).Scan(&id)
	if err != nil {
		return "", fmt.Errorf("there is no %s named %s", what, name)
	}
	return id, nil
}

// sameSource reports whether a stored source is what a bundle asks for,
// credentials included.
func (m *Module) sameSource(old *storedSource, in DatasourceInput) bool {
	was, _ := json.Marshal(nonNil(old.Settings))
	now, _ := json.Marshal(nonNil(in.Settings))
	if old.Name != in.Name || old.URL != in.URL || old.AllowPrivate != in.AllowPrivate || old.ViaAgent != in.ViaAgent || old.IsDefault != in.IsDefault ||
		!jsonEqual(was, now) || len(old.sealed) != len(in.Secrets) || !sameSet(old.Groups, in.Groups) || !sameSet(old.Users, in.Users) {
		return false
	}
	for k, v := range in.Secrets {
		if plain, _, err := m.Vault.OpenFor(sealPurpose+"."+k, old.ID, old.sealed[k]); err != nil || plain != *v {
			return false
		}
	}
	return true
}

func sameSet(a, b []string) bool {
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	return slices.Equal(slices.Compact(a), slices.Compact(b))
}

// applySources adds and changes the sources a plan found, all or nothing.
func (m *Module) applySources(r *http.Request, source string, p sourcePlan) error {
	if len(p.save) == 0 {
		return nil
	}
	ctx := r.Context()
	err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		for _, w := range p.save {
			id := uuid.NewString()
			if w.old != nil {
				id = w.old.ID
			}
			sealed := map[string]string{}
			for k, v := range w.in.Secrets {
				sealed[k] = m.Vault.SealFor(sealPurpose+"."+k, id, *v)
			}
			settings, _ := json.Marshal(nonNil(w.in.Settings))
			sb, _ := json.Marshal(sealed)
			if w.in.IsDefault {
				if _, err := tx.Exec(ctx, `UPDATE obs_datasources SET is_default=false WHERE id<>$1`, id); err != nil {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `INSERT INTO obs_datasources(id,uid,kind,name,url,settings,sealed,allow_private,via_agent,is_default,provisioned_from,created_by)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,nullif($9,'')::uuid,$10,$11,$12) ON CONFLICT(id) DO UPDATE SET name=EXCLUDED.name,url=EXCLUDED.url,settings=EXCLUDED.settings,
 sealed=EXCLUDED.sealed,allow_private=EXCLUDED.allow_private,via_agent=EXCLUDED.via_agent,is_default=EXCLUDED.is_default,updated_at=now(),version=obs_datasources.version+1`,
				id, w.uid, w.in.Kind, w.in.Name, w.in.URL, settings, sb, w.in.AllowPrivate, w.in.ViaAgent, w.in.IsDefault, source, user(r).Username); err != nil {
				return err
			}
			if err := setAccess(ctx, tx, id, w.in.Groups, w.in.Users); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, w := range p.save {
		action := "create"
		if w.old != nil {
			action = "update"
		}
		d := sourceAudit(w.in, w.old)
		d["provisionedFrom"] = source
		m.audit(r, "observability.datasource."+action, "datasource:"+w.uid, "success", d)
	}
	return nil
}

func (m *Module) dropSources(r *http.Request, p sourcePlan) error {
	for _, s := range p.drop {
		if _, err := m.DB.Exec(r.Context(), `DELETE FROM obs_datasources WHERE id::text=$1 AND provisioned_from=$2`, s.ID, s.Provisioned); err != nil {
			return err
		}
		m.mu.Lock()
		delete(m.srcCache, s.ID)
		m.mu.Unlock()
		m.audit(r, "observability.datasource.delete", "datasource:"+s.UID, "success", map[string]any{"name": s.Name, "kind": s.Kind, "provisionedFrom": s.Provisioned})
	}
	return nil
}
