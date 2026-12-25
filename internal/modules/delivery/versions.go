package delivery

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"time"

	"wemanageit/internal/definitions"
	"wemanageit/internal/platform"
)

// Version is one deployed state of an item.
type Version struct {
	ID          string    `json:"id"`
	WorkspaceID *string   `json:"workspaceId"`
	Kind        string    `json:"kind"`
	ItemID      string    `json:"itemId"`
	Name        string    `json:"name"`
	Number      int       `json:"number"`
	Message     string    `json:"message"`
	Hash        string    `json:"hash"`
	Author      string    `json:"author"`
	CreatedAt   time.Time `json:"createdAt"`
	// Item is the version's definition; Value a variable's value (secret
	// values are never shown).
	Item  *Item   `json:"item,omitempty"`
	Value *string `json:"value,omitempty"`
	// Secret says a variable's value is secret.
	Secret bool `json:"secret,omitempty"`
}

func (m *Module) registerVersions(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/item-versions", m.versions)
	mux.HandleFunc("GET /api/item-versions/{id}", m.version)
	mux.HandleFunc("GET /api/item-versions/{id}/diff", m.diff)
	mux.HandleFunc("POST /api/item-versions/{id}/redeploy", m.redeploy)
}

// Text and Diff are the file format's.
var (
	Text = definitions.Text
	Diff = definitions.Diff
)

// recorded is a version just created.
type recorded struct {
	workspace string
	item      Item
	number    int
}

// print is a fingerprint of a variable's value, made with a key: without it
// a short or known value could be guessed from its hash. It is made when it
// is shown, so two versions compare after the master key was replaced too.
func (m *Module) print(v *Version) {
	if v.Value == nil {
		return
	}
	h := hmac.New(sha256.New, m.Vault.Derive("delivery.fingerprint"))
	fmt.Fprint(h, v.Secret, "\x00", *v.Value)
	v.Hash = hex.EncodeToString(h.Sum(nil))
}

func digest(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// record keeps a new version of an item when its definition changed.
func (m *Module) record(ctx context.Context, u platform.User, kind, id, message string) (*recorded, error) {
	var ws *string
	var name, spec, hash string
	var item Item
	if kind == "variable" {
		var sealed string
		var secret bool
		if err := m.DB.QueryRow(ctx, `SELECT value,secret FROM stack_values WHERE name=$1`, id).Scan(&sealed, &secret); err != nil {
			return nil, err
		}
		value, err := m.Vault.Open(sealed)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(map[string]any{"value": value, "secret": secret})
		// Its hash is not kept: the last version is compared itself.
		name, spec = id, string(raw)
	} else {
		w, it, err := m.ExportItem(ctx, u, kind, id)
		if err != nil {
			return nil, err
		}
		raw, _ := json.Marshal(it)
		ws, name, spec, hash, item = &w, it.Name, string(raw), it.Hash(), it
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('wmi.version:'||$1||':'||$2))`, kind, id); err != nil {
		return nil, err
	}
	var last, before string
	var number int
	_ = tx.QueryRow(ctx, `SELECT hash,number,spec FROM item_versions WHERE kind=$1 AND item_id=$2 ORDER BY number DESC LIMIT 1`, kind, id).Scan(&last, &number, &before)
	if number > 0 && kind == "variable" {
		if before, err = m.Vault.Open(before); err == nil && before == spec {
			return nil, nil
		}
	} else if last == hash && number > 0 {
		return nil, nil
	}
	number++
	if _, err = tx.Exec(ctx, `INSERT INTO item_versions(id,workspace_id,kind,item_id,name,number,message,spec,hash,author) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
		platform.ID(), ws, kind, id, name, number, message, m.Vault.Seal(spec), hash, u.Username); err != nil {
		return nil, err
	}
	if err = tx.Commit(ctx); err != nil {
		return nil, err
	}
	if ws == nil {
		return &recorded{item: Item{Kind: kind, Name: name}, number: number}, nil
	}
	return &recorded{workspace: *ws, item: item, number: number}, nil
}

const versionColumns = `id,workspace_id::text,kind,item_id,name,number,message,hash,author,created_at`

func scanVersion(row interface{ Scan(...any) error }, extra ...any) (Version, error) {
	var v Version
	err := row.Scan(append([]any{&v.ID, &v.WorkspaceID, &v.Kind, &v.ItemID, &v.Name, &v.Number, &v.Message, &v.Hash, &v.Author, &v.CreatedAt}, extra...)...)
	return v, err
}

func (m *Module) versions(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	q := r.URL.Query()
	rows, err := m.DB.Query(r.Context(), `SELECT `+versionColumns+` FROM item_versions
 WHERE ($1='' OR workspace_id::text=$1) AND ($2='' OR kind=$2) AND ($3='' OR item_id=$3) AND ($4='' OR name=$4)
 ORDER BY created_at DESC,number DESC LIMIT 200`, q.Get("workspace"), q.Get("kind"), q.Get("id"), q.Get("name"))
	if err != nil {
		platform.Error(w, 500, "Could not load versions")
		return
	}
	defer rows.Close()
	out := []Version{}
	for rows.Next() {
		if v, err := scanVersion(rows); err == nil {
			out = append(out, v)
		}
	}
	platform.JSON(w, 200, out)
}

// load reads a version with its definition.
func (m *Module) load(ctx context.Context, id string) (Version, error) {
	var sealed string
	v, err := scanVersion(m.DB.QueryRow(ctx, `SELECT `+versionColumns+`,spec FROM item_versions WHERE id::text=$1`, id), &sealed)
	if err != nil {
		return v, errors.New("Version not found")
	}
	raw, err := m.Vault.Open(sealed)
	if err != nil {
		return v, errors.New("Could not read the version")
	}
	if v.Kind == "variable" {
		var x struct {
			Value  string
			Secret bool
		}
		_ = json.Unmarshal([]byte(raw), &x)
		v.Secret = x.Secret
		v.Value = &x.Value
		m.print(&v)
		return v, nil
	}
	var it Item
	if err = json.Unmarshal([]byte(raw), &it); err != nil {
		return v, err
	}
	v.Item = &it
	return v, nil
}

// shown hides secret values.
func shown(v Version) Version {
	if v.Secret {
		v.Value = nil
	}
	return v
}

func (m *Module) version(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	v, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	platform.JSON(w, 200, shown(v))
}

// text is a version as compared: a variable's value, a secret's
// fingerprint, or an item's YAML.
func (v Version) text() string {
	switch {
	case v.Item != nil:
		return Text(*v.Item)
	case v.Secret:
		return "secret: true\nfingerprint: " + v.Hash[:12] + "\n"
	case v.Value != nil:
		return "value: " + *v.Value + "\n"
	}
	return ""
}

// diff compares a version with the one before it (against=previous, the
// default), the item as it is now (current), or another version.
func (m *Module) diff(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	v, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	against := r.URL.Query().Get("against")
	var other Version
	var otherText string
	switch against {
	case "", "previous":
		var id string
		if m.DB.QueryRow(r.Context(), `SELECT id::text FROM item_versions WHERE kind=$1 AND item_id=$2 AND number<$3 ORDER BY number DESC LIMIT 1`, v.Kind, v.ItemID, v.Number).Scan(&id) == nil {
			other, _ = m.load(r.Context(), id)
			otherText = other.text()
		}
	case "current":
		if v.Kind == "variable" {
			var id string
			_ = m.DB.QueryRow(r.Context(), `SELECT id::text FROM item_versions WHERE kind=$1 AND item_id=$2 ORDER BY number DESC LIMIT 1`, v.Kind, v.ItemID).Scan(&id)
			other, _ = m.load(r.Context(), id)
			otherText = other.text()
		} else if _, it, err := m.ExportItem(r.Context(), platform.CurrentUser(r), v.Kind, v.ItemID); err == nil {
			otherText = Text(it)
		}
		// Shown as the change from this version to now.
		platform.JSON(w, 200, map[string]any{"from": shown(v), "diff": Diff(v.text(), otherText)})
		return
	default:
		if other, err = m.load(r.Context(), against); err != nil || other.Kind != v.Kind || other.ItemID != v.ItemID {
			platform.Error(w, 404, "Compare versions of the same item")
			return
		}
		otherText = other.text()
	}
	out := map[string]any{"to": shown(v), "diff": Diff(otherText, v.text())}
	if other.ID != "" {
		out["from"] = shown(other)
	}
	platform.JSON(w, 200, out)
}

// redeploy makes an earlier version current again, as a new version.
func (m *Module) redeploy(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Message string `json:"message"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	v, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if in.Message == "" {
		in.Message = fmt.Sprintf("Redeploy version %d", v.Number)
	}
	u := platform.CurrentUser(r)
	// Through the API without trust: production protection applies.
	ctx := withMessage(r.Context(), in.Message)
	if v.Kind == "variable" {
		var version int
		var secret bool
		_ = m.DB.QueryRow(ctx, `SELECT version,secret FROM stack_values WHERE name=$1`, v.ItemID).Scan(&version, &secret)
		err = m.call(ctx, u, "PUT", "/api/stack-values/"+url.PathEscape(v.ItemID), map[string]any{"value": *v.Value, "secret": v.Secret, "version": version}, nil)
	} else {
		var changes []Change
		b := Bundle{Items: []Item{*v.Item}}
		changes, err = m.apply(ctx, u, *v.WorkspaceID, b, Options{Kinds: []string{v.Kind}, Message: in.Message, DeployApps: true})
		for _, c := range changes {
			if c.Error != "" {
				err = errors.New(c.Error)
			}
		}
	}
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	platform.Audit(m.DB, r, "item.redeploy", v.Kind+":"+v.ItemID, fmt.Sprintf("version %d", v.Number))
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
