package secrets

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/argon2"

	"wemanageit/internal/platform"
	"wemanageit/internal/sharedvalues"
)

// An export is one file, sealed with a passphrase that Core never keeps:
// the inventory's metadata and, when asked for, the values kept in Core.
// Exporting a value shows it to whoever has the file and the passphrase, so
// it follows the rules of a reveal.

const (
	exportKind    = "export"
	bundleFormat  = "wemanageit-secrets"
	bundleVersion = 1
	minPassphrase = 14
	maxExport     = 1000
)

// Bundle is the file. Everything but the header is in Data.
type Bundle struct {
	Format  string `json:"format"`
	Version int    `json:"version"`
	Salt    []byte `json:"salt"`
	Data    []byte `json:"data"`
}

type bundled struct {
	ExportedAt time.Time     `json:"exportedAt"`
	Secrets    []bundledItem `json:"secrets"`
}

type bundledItem struct {
	Name        string     `json:"name"`
	Owner       string     `json:"owner"`
	Purpose     string     `json:"purpose"`
	Sensitivity string     `json:"sensitivity"`
	Production  bool       `json:"production"`
	ExpiresOn   *time.Time `json:"expiresOn"`
	// Reference is where the value is kept when that is not Core.
	Reference string  `json:"reference,omitempty"`
	Value     *string `json:"value,omitempty"`
}

// ExportInput asks for an export. Without IDs it has every secret of Shared
// Configuration.
type ExportInput struct {
	IDs        []string `json:"ids"`
	Values     bool     `json:"values"`
	Passphrase string   `json:"passphrase"`
	Reason     string   `json:"reason"`
}

// Exported is the file, or that it waits for another administrator.
type Exported struct {
	State  string  `json:"state"` // done or waiting
	Count  int     `json:"count"`
	Bundle *Bundle `json:"bundle"`
}

// ImportInput opens a file. Apply makes what the preview lists; Replace
// also gives secrets that exist the file's value.
type ImportInput struct {
	Bundle     Bundle `json:"bundle"`
	Passphrase string `json:"passphrase"`
	Apply      bool   `json:"apply"`
	Replace    bool   `json:"replace"`
	Reason     string `json:"reason"`
}

// ImportItem is what an import does with one secret.
type ImportItem struct {
	Name string `json:"name"`
	// Action is create, replace, details (only its details are taken over)
	// or skip, with the reason in Note.
	Action string `json:"action"`
	Note   string `json:"note"`
}

// Imported is the preview, or what was done.
type Imported struct {
	Applied bool         `json:"applied"`
	Items   []ImportItem `json:"items"`
}

func (m *Module) registerBundle(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/secrets/export", m.export)
	mux.HandleFunc("POST /api/secrets/import", m.importBundle)
}

var _ = platform.AuditSecrets("POST /api/secrets/export", "passphrase")
var _ = platform.AuditSecrets("POST /api/secrets/import", "passphrase", "bundle")

func bundleCipher(passphrase string, salt []byte) (cipher.AEAD, error) {
	b, err := aes.NewCipher(argon2.IDKey([]byte(passphrase), salt, 3, 64<<10, 4, 32))
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}

func sealBundle(passphrase string, content bundled) (*Bundle, error) {
	out := &Bundle{Format: bundleFormat, Version: bundleVersion, Salt: make([]byte, 16)}
	if _, err := rand.Read(out.Salt); err != nil {
		return nil, err
	}
	a, err := bundleCipher(passphrase, out.Salt)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(content)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, a.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return nil, err
	}
	out.Data = a.Seal(nonce, nonce, raw, []byte(bundleFormat+"/1"))
	return out, nil
}

func openBundle(passphrase string, b Bundle) (out bundled, err error) {
	if b.Format != bundleFormat || b.Version != bundleVersion || len(b.Salt) != 16 || len(b.Data) < 28 {
		return out, errors.New("This is not an export of Secrets that this version can read")
	}
	a, err := bundleCipher(passphrase, b.Salt)
	if err != nil {
		return out, errors.New("Could not open the file")
	}
	raw, err := a.Open(nil, b.Data[:a.NonceSize()], b.Data[a.NonceSize():], []byte(bundleFormat+"/1"))
	if err != nil || json.Unmarshal(raw, &out) != nil {
		return out, errors.New("The passphrase is wrong, or the file was changed")
	}
	if len(out.Secrets) > maxExport {
		return out, errors.New("The file has too many secrets")
	}
	return out, nil
}

func (m *Module) export(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	ctx, u := r.Context(), platform.CurrentUser(r)
	if m.Limited != nil && m.Limited("secret-reveal:"+u.ID) {
		platform.Error(w, 429, "Too many tries. Try again in a minute.")
		return
	}
	var in ExportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, err := checkReason(in.Reason)
	if err == nil && utf8.RuneCountInString(in.Passphrase) < minPassphrase {
		err = errors.New("Use a passphrase of at least 14 characters")
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	s, err := m.settings(ctx, m.DB)
	var all Inventory
	if err == nil {
		all, err = m.Inventory(ctx, false)
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	list, second := []Secret{}, false
	for _, x := range all.Items {
		if x.Source != SourceShared || len(in.IDs) > 0 && !slices.Contains(in.IDs, x.ID) {
			continue
		}
		list = append(list, x)
		second = second || !x.Reference && s.needsSecond(x)
	}
	if len(list) == 0 || len(list) > maxExport || len(in.IDs) > len(list) {
		platform.Error(w, 400, "Choose 1 to 1,000 secrets of Shared Configuration")
		return
	}
	approver := ""
	if in.Values && second {
		// The approval names exactly these secrets, so none can be added
		// after it was given.
		ids, names := []string{}, []string{}
		for _, x := range list {
			ids, names = append(ids, x.ID), append(names, x.Name)
		}
		slices.Sort(ids)
		slices.Sort(names)
		target := "export:" + m.fingerprint(strings.Join(ids, ","))
		var ok bool
		if approver, ok = m.agreed(ctx, u.ID, exportKind, target); !ok {
			shown := strings.Join(names[:min(len(names), 30)], ", ")
			if len(names) > 30 {
				shown += " and others"
			}
			_, err = m.askAdmin(ctx, r, exportKind, reason, target, "Export secrets with their values", u.Username+" gets a file with the values of these secrets, sealed with a passphrase: "+shown+".", "secret.export")
			switch {
			case errors.Is(err, errPending) || errors.Is(err, errNobody):
				platform.Error(w, 409, err.Error())
			case err != nil:
				platform.Error(w, 500, "Could not ask for approval")
			default:
				platform.JSON(w, 202, Exported{State: "waiting", Count: len(list)})
			}
			return
		}
	}
	// The record first, one entry for each secret, as for a reveal.
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		for _, x := range list {
			value := in.Values && !x.Reference
			if err := platform.AuditTx(ctx, tx, r, "secret.export", SourceShared+"/"+x.Name, "success", nil, map[string]any{"reason": reason, "value": value, "approver": approver}); err != nil {
				return err
			}
			if !value {
				continue
			}
			if _, err := tx.Exec(ctx, `INSERT INTO secret_requests(id,secret_id,kind,user_id,username,reason,state,approver,done_at) VALUES($1,$2::uuid,'reveal',$3,$4,$5,'done',$6,now())`, platform.ID(), x.ID, u.ID, u.Username, "Export: "+reason, approver); err != nil {
				return err
			}
			if err := m.tellOwner(ctx, tx, s, x, u, "The value of the secret "+x.Name+" was exported", false); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		platform.Error(w, 500, "Could not record the export")
		return
	}
	content := bundled{ExportedAt: m.now().UTC()}
	for _, x := range list {
		item := bundledItem{Name: x.Name, Owner: x.Owner, Purpose: x.Purpose, Sensitivity: x.Sensitivity, Production: x.Production, ExpiresOn: x.ExpiresOn}
		switch {
		case x.Reference:
			item.Reference = x.Detail
		case in.Values:
			value, err := m.value(ctx, x.Ref)
			if err != nil {
				platform.Error(w, 500, "Could not read a secret")
				return
			}
			item.Value = &value
		}
		content.Secrets = append(content.Secrets, item)
	}
	b, err := sealBundle(in.Passphrase, content)
	if err != nil {
		platform.Error(w, 500, "Could not write the file")
		return
	}
	platform.JSON(w, 200, Exported{State: "done", Count: len(list), Bundle: b})
}

func (m *Module) importBundle(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	if m.Limited != nil && m.Limited("secret-import:"+u.ID) {
		platform.Error(w, 429, "Too many tries. Try again in a minute.")
		return
	}
	var in ImportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason := ""
	var err error
	if in.Apply {
		if reason, err = checkReason(in.Reason); err != nil {
			platform.Error(w, 400, err.Error())
			return
		}
	}
	if !m.stepUp(w, r) {
		return
	}
	content, err := openBundle(in.Passphrase, in.Bundle)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	all, err := m.Inventory(ctx, false)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	have := map[string]Secret{}
	for _, x := range all.Items {
		if x.Source == SourceShared {
			have[x.Name] = x
		}
	}
	out := Imported{Applied: in.Apply, Items: []ImportItem{}}
	for _, item := range content.Secrets {
		x, exists := have[item.Name]
		do := ImportItem{Name: item.Name, Action: "create"}
		meta := UpdateInput{Owner: item.Owner, Purpose: item.Purpose, Sensitivity: item.Sensitivity, Production: item.Production, ExpiresOn: item.ExpiresOn}
		if err := meta.check(); err != nil {
			do.Action, do.Note = "skip", "Its details are not valid"
		} else if !exists && item.Value == nil {
			do.Action, do.Note = "skip", "The file has no value for it"
			if item.Reference != "" {
				do.Note = "Its value is kept in a backend. Create a reference to it under Shared Configuration."
			}
		} else if exists && !in.Replace {
			do.Action, do.Note = "skip", "It exists already. Choose to replace existing secrets to take it from the file."
		} else if exists && item.Value != nil && !x.Reference {
			do.Action = "replace"
		} else if exists {
			do.Action = "details"
		}
		if in.Apply && do.Action != "skip" {
			if err := m.importOne(ctx, r, item, meta, x, do.Action, reason); err != nil {
				do.Action, do.Note = "skip", err.Error()
			}
		}
		out.Items = append(out.Items, do)
	}
	platform.JSON(w, 200, out)
}

func importedDetails(x UpdateInput) map[string]any {
	return map[string]any{"owner": x.Owner, "purpose": x.Purpose, "sensitivity": x.Sensitivity, "expiresOn": x.ExpiresOn}
}

// importOne creates a secret, or replaces one that exists. The caller has
// checked that the import may.
func (m *Module) importOne(ctx context.Context, r *http.Request, item bundledItem, meta UpdateInput, x Secret, action, reason string) error {
	u := platform.CurrentUser(r)
	id := x.ID
	details := map[string]any{"reason": reason, "action": action}
	if action != "create" {
		// What the file leaves out stays, and so does an owner who is a
		// person, a group or a thing here unless the file names another.
		if meta.Owner == "" || meta.Owner == x.Owner {
			meta.Owner, meta.OwnerKind, meta.OwnerRef = x.Owner, x.OwnerKind, x.OwnerRef
		}
		meta.Purpose = or(meta.Purpose, x.Purpose)
		if meta.ExpiresOn == nil {
			meta.ExpiresOn = x.ExpiresOn
		}
		details["from"] = importedDetails(UpdateInput{Owner: x.Owner, Purpose: x.Purpose, Sensitivity: x.Sensitivity, ExpiresOn: x.ExpiresOn})
		details["to"] = importedDetails(meta)
	}
	if action != "details" {
		value, err := pick(*item.Value, false, 0)
		if err != nil {
			return err
		}
		if action == "replace" {
			if rotating, err := m.rotating(ctx, m.DB, x.ID); err != nil || rotating {
				return errors.New("It is being rotated")
			}
		}
		if err = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "secret.import", SourceShared+"/"+item.Name, "success", details)); err != nil {
			return errors.New("The import could not be recorded")
		}
		if err = sharedvalues.StoreSecret(ctx, m.DB, m.Vault, item.Name, value, u.Username, action == "replace"); err != nil {
			_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "secret.import", SourceShared+"/"+item.Name, "failure", map[string]any{"action": action}))
			if errors.Is(err, sharedvalues.ErrExists) {
				return errors.New("A Shared Configuration value has this name already")
			}
			return errors.New("Its value could not be stored")
		}
		if id, err = m.refresh(ctx, item.Name); err != nil {
			return errors.New("It was stored, but the inventory was not updated. Scan again.")
		}
	} else if err := platform.WriteAudit(ctx, m.DB, platform.Entry(r, "secret.import", SourceShared+"/"+item.Name, "success", details)); err != nil {
		return errors.New("The import could not be recorded")
	}
	// The production mark is only ever set here: taking it off has rules.
	if _, err := m.DB.Exec(ctx, `UPDATE secret_inventory SET owner=$2,owner_kind=$8,owner_ref=$9,purpose=$3,sensitivity=$4,expires_on=$5,production=production OR $6,version=version+1,updated_at=now(),updated_by=$7 WHERE id::text=$1`,
		id, meta.Owner, meta.Purpose, meta.Sensitivity, meta.ExpiresOn, meta.Production, u.Username, meta.OwnerKind, meta.OwnerRef); err != nil {
		return errors.New("Its details could not be stored")
	}
	return nil
}
