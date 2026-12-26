package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretref"
	"wemanageit/internal/sharedvalues"
)

// Phase SM4: where a secret is kept. A Shared Configuration secret is kept
// in Core, or in a backend with only its reference in Core: the default
// OpenBao or Vault one, an Azure Key Vault or AWS Secrets Manager. Either way it has the same name, uses and
// rights here, and this page creates, changes and deletes it.
//
// Moving a value out of Core shows it to whoever may read that path in the
// backend, so it follows the rules of a reveal: an administrator in their
// own right, a recent sign-in, a reason, the second administrator, the
// owner told, and the record written before the value leaves.

const storeSchema = `
ALTER TABLE secret_requests DROP CONSTRAINT secret_requests_kind_check, ADD CONSTRAINT secret_requests_kind_check CHECK(kind IN ('reveal','delete','production','store')),
 ADD COLUMN target text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('secrets',5);`

// keptSchema is migration 22: the value in a backend that Core itself put
// there, or that administrators let it change. A reference somebody typed
// may name any secret the backend's account can reach.
const keptSchema = `
ALTER TABLE secret_inventory ADD COLUMN kept text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('secrets',22);`

// KeptBackfill marks what Core put into a backend before it kept that mark:
// a secret whose reference is still the one a create or a move out wrote,
// by the audit trail. Anything that touched the name since, or, for a
// create, any backend, leaves it unmarked, and it has to be adopted. For a
// move the request says which backend it was at which address; mayChange
// compares that with today's.
var KeptBackfill = strings.ReplaceAll(`DO $do$ BEGIN
IF EXISTS(SELECT 1 FROM secret_inventory WHERE source='shared' AND reference AND kept='' AND gone_at IS NULL) THEN
UPDATE secret_inventory i SET kept=x.kept FROM (
 SELECT s.id,CASE WHEN a.action='secret.store' THEN
   (SELECT concat(q.t->>'reference',E'\n',q.t->>'backend',E'\n',q.t->>'address',E'\n',q.t->>'account') FROM
     (SELECT target::jsonb t FROM secret_requests WHERE secret_id=s.id AND kind='store' AND state='done' AND target<>'' AND done_at<=a.created_at+interval '1 minute' ORDER BY done_at DESC LIMIT 1) q
    WHERE q.t->>'reference'=s.detail)
  ELSE
   (SELECT concat(s.detail,E'\n',b.id,E'\n',CASE b.kind WHEN 'azure' THEN rtrim(b.config->>'vaultUrl','/')
      WHEN 'aws' THEN COALESCE(NULLIF(rtrim(b.config->>'endpoint','/'),''),'https://secretsmanager.'||(b.config->>'region')||'.amazonaws.com')
      ELSE b.config->>'address' END,E'\n',CASE b.kind WHEN 'aws' THEN concat(b.config->>'region',' ',b.config->>'accessKeyId') END)
    FROM (SELECT * FROM secret_backends WHERE CASE split_part(s.detail,'://',1) WHEN 'bao' THEN kind IN ('openbao','vault')
        ELSE kind=CASE split_part(s.detail,'://',1) WHEN 'azurekv' THEN 'azure' WHEN 'awssm' THEN 'aws' END AND name=split_part(split_part(s.detail,'://',2),'/',1) END
      ORDER BY is_default DESC,(managed<>'') DESC,name LIMIT 1) b
    WHERE b.updated_at<=a.created_at AND NOT EXISTS(SELECT 1 FROM audit o WHERE o.id>a.id AND (o.action IN ('secret.backend.save','secret.backend.delete') OR o.action LIKE 'addon.%' AND o.resource ILIKE '%openbao%')))
  END kept
 FROM secret_inventory s CROSS JOIN LATERAL (
  SELECT * FROM audit o WHERE COALESCE(to_jsonb(o)->>'tenant_id','PLATFORM')='PLATFORM'
   AND (o.resource='shared/'||s.name AND o.action IN ('secret.create','secret.store','secret.import','secret.delete','secret.delete.forced') OR o.resource=s.name AND o.action LIKE 'stack-value.%')
  ORDER BY o.id DESC LIMIT 1) a
 WHERE s.source='shared' AND s.reference AND s.kept='' AND s.gone_at IS NULL AND a.outcome='success'
  AND (a.action='secret.create' OR a.action='secret.store' AND COALESCE(a.details->'after'->>'reference',a.details->>'reference')=s.detail
   AND COALESCE(a.details->'after'->>'store',a.details->>'store')<>'core')
) x WHERE x.id=i.id AND x.kept IS NOT NULL;
END IF; END $do$;`, "PLATFORM", tenant.Platform.String())

var _ = platform.AuditSecrets("POST /api/secrets/{id}/value", "value")

func (m *Module) registerStore(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/secret-stores", m.stores)
	mux.HandleFunc("POST /api/secrets/{id}/store", m.keepIn)
	mux.HandleFunc("POST /api/secrets/{id}/value", m.setValue)
	mux.HandleFunc("POST /api/secrets/{id}/adopt", m.adopt)
}

// Store is the backend secrets can be kept in, next to Core.
type Store struct {
	Available bool `json:"available"`
	// Message says why there is none, or why it cannot take a secret.
	Message string `json:"message"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	Address string `json:"address"`
	// Choices are all of them. The one above is the default OpenBao or
	// Vault one, which needs no name.
	Choices []StoreChoice `json:"choices"`
}

// StoreChoice is a backend a secret can be kept in.
type StoreChoice struct {
	// Backend names it in requests; empty is the default one.
	Backend   string `json:"backend"`
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Address   string `json:"address"`
	Available bool   `json:"available"`
	Message   string `json:"message"`
	// Prefix starts its references; a path goes after it.
	Prefix string `json:"prefix"`
}

func (m *Module) stores(w http.ResponseWriter, r *http.Request) {
	if !reader(w, r) {
		return
	}
	choice := func(info secretref.Info, backend string) StoreChoice {
		c := StoreChoice{Backend: backend, Name: info.Name, Kind: info.Kind, Address: info.Address, Available: true, Prefix: secretref.SchemeOf(info.Kind)}
		if backend != "" {
			c.Prefix += backend + "/"
		}
		if u, err := url.Parse(info.Address); err != nil || u.Scheme != "https" {
			c.Available, c.Message = false, info.Name+" is not reached over https, so secrets are not sent to it"
		}
		return c
	}
	out := Store{Choices: []StoreChoice{}}
	if info, err := secretref.Default(r.Context(), m.DB); err != nil {
		out.Message = err.Error()
	} else {
		c := choice(info, "")
		out.Available, out.Message, out.Name, out.Kind, out.Address = c.Available, c.Message, c.Name, c.Kind, c.Address
		out.Choices = append(out.Choices, c)
	}
	clouds, err := secretref.Clouds(r.Context(), m.DB)
	if err != nil {
		platform.Error(w, 500, err.Error())
		return
	}
	for _, info := range clouds {
		out.Choices = append(out.Choices, choice(info, info.Name))
	}
	platform.JSON(w, 200, out)
}

// target is where an approved request goes. The approver agreed to this
// backend at this address: if either changed since, nothing is sent.
type target struct {
	Backend string `json:"backend"`
	Name    string `json:"name"`
	Address string `json:"address"`
	// Account is the region and the access key there (AWS).
	Account   string `json:"account,omitempty"`
	Reference string `json:"reference"`
	// Drop also deletes the value in the backend.
	Drop bool `json:"drop"`
}

func (t target) text() string {
	b, _ := json.Marshal(t)
	return string(b)
}

// kept is what secret_inventory.kept holds for a value Core may change: the
// reference first, then the backend it was in. Another backend under the
// same name, or another address, is another secret.
func (t target) kept() string {
	return strings.Join([]string{t.Reference, t.Backend, t.Address, t.Account}, "\n")
}

var errNotKept = errors.New("Core did not create this value in the backend, so it does not change or delete it there. Choose Let Core Change It first.")

// mayChange refuses a value in a backend that Core did not create, until it
// is adopted.
func (m *Module) mayChange(ctx context.Context, id string, t target) error {
	var kept string
	if err := m.DB.QueryRow(ctx, `SELECT kept FROM secret_inventory WHERE id::text=$1`, id).Scan(&kept); err != nil {
		return errors.New("Could not check who created the value in the backend")
	}
	if kept == t.kept() {
		return nil
	}
	if kept != "" {
		// It was for another place. The page then offers to ask again.
		if _, err := m.DB.Exec(ctx, `UPDATE secret_inventory SET kept='' WHERE id::text=$1 AND kept=$2`, id, kept); err != nil {
			return errors.New("Could not check who created the value in the backend")
		}
	}
	return errNotKept
}

func (m *Module) keep(ctx context.Context, id string, t target) error {
	_, err := m.DB.Exec(ctx, `UPDATE secret_inventory SET kept=$2 WHERE id::text=$1`, id, t.kept())
	return err
}

var errMoved = errors.New("The secrets backend changed since this was asked. Ask again.")

// openStore is the backend with this name, or the default one when it is
// empty, able to take a value.
func (m *Module) openStore(ctx context.Context, backend string) (secretref.Store, target, error) {
	c, info, err := secretref.OpenStore(ctx, m.DB, m.Vault, backend)
	if err != nil {
		return nil, target{}, err
	}
	return c, target{Backend: info.ID, Name: info.Name, Address: info.Address, Account: info.Account}, c.Secure()
}

// refStore is the backend a reference names.
func (m *Module) refStore(ctx context.Context, ref secretref.Ref) (secretref.Store, target, error) {
	c, t, err := m.openStore(ctx, ref.Backend())
	if cloud, ok := c.(*secretref.Cloud); err == nil && ok && cloud.Kind != ref.Kind {
		err = errMoved
	}
	return c, t, err
}

// place words where a value goes, for whoever approves it.
func (t target) place() string {
	s := t.Name + " at " + t.Address
	if t.Account != "" {
		s += " (" + t.Account + ")"
	}
	return s
}

// openTarget opens the backend a request named, if it is still that one.
func (m *Module) openTarget(ctx context.Context, t target) (secretref.Store, secretref.Ref, error) {
	ref, err := secretref.Parse(t.Reference)
	if err != nil {
		return nil, ref, err
	}
	c, now, err := m.refStore(ctx, ref)
	if err == nil && (now.Backend != t.Backend || now.Address != t.Address || now.Account != t.Account) {
		err = errMoved
	}
	return c, ref, err
}

// parsePath reads a path in the named backend, with or without what starts
// its references: <mount>/<path>#<key> in the default one, <name> in Key
// Vault and <name>#<field> in Secrets Manager.
func (m *Module) parsePath(ctx context.Context, backend, s string) (secretref.Ref, error) {
	start := secretref.Prefix
	if backend != "" {
		clouds, err := secretref.Clouds(ctx, m.DB)
		if err != nil {
			return secretref.Ref{}, err
		}
		i := slices.IndexFunc(clouds, func(x secretref.Info) bool { return x.Name == backend })
		if i < 0 {
			return secretref.Ref{}, errors.New("Choose a backend that Core can write to")
		}
		start = secretref.SchemeOf(clouds[i].Kind) + backend + "/"
	}
	s = strings.TrimSpace(s)
	if !secretref.Is(s) {
		s = start + strings.TrimPrefix(s, "/")
	}
	ref, err := secretref.Parse(s)
	if err == nil && ref.Backend() != backend {
		err = errors.New("The path names another backend than the one chosen")
	}
	return ref, err
}

// sealedRow is a Shared Configuration secret as stored.
func (m *Module) sealedRow(ctx context.Context, name string) (sealed string, reference bool, err error) {
	err = m.DB.QueryRow(ctx, `SELECT value,reference FROM stack_values WHERE name=$1 AND secret`, name).Scan(&sealed, &reference)
	if err != nil {
		err = errors.New("The secret is gone")
	}
	return sealed, reference, err
}

// referenceOf is where a backend-held secret is kept.
func (m *Module) referenceOf(ctx context.Context, name string) (secretref.Ref, error) {
	sealed, reference, err := m.sealedRow(ctx, name)
	if err != nil {
		return secretref.Ref{}, err
	}
	if !reference {
		return secretref.Ref{}, errors.New("This secret is kept in Core")
	}
	plain, err := m.Vault.Open(sealed)
	if err != nil {
		return secretref.Ref{}, errors.New("The reference cannot be decrypted")
	}
	return secretref.Parse(plain)
}

// StoreInput says where a secret is to be kept: core, or backend with the
// path of a new key there.
type StoreInput struct {
	Store string `json:"store"`
	// Backend is an Azure or AWS backend by name; empty is the default
	// OpenBao or Vault one.
	Backend string `json:"backend"`
	Path    string `json:"path"`
	Reason  string `json:"reason"`
}

// StoreResult answers it: moved, or waiting for another administrator.
type StoreResult struct {
	State     string `json:"state"`
	RequestID string `json:"requestId,omitempty"`
}

func (m *Module) keepIn(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	ctx, u := r.Context(), platform.CurrentUser(r)
	if m.Limited != nil && m.Limited("secret-reveal:"+u.ID) {
		platform.Error(w, 429, "Too many tries. Try again in a minute.")
		return
	}
	var in StoreInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, err := checkReason(in.Reason)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	x, ok := m.load(w, r)
	if !ok {
		return
	}
	switch {
	case x.Source != SourceShared || x.Gone:
		platform.Error(w, 409, "Only Shared Configuration secrets can be moved")
		return
	case in.Store != "core" && in.Store != "backend":
		platform.Error(w, 400, "A secret is kept in core or in the backend")
		return
	case (in.Store == "backend") == x.Reference:
		platform.Error(w, 409, "The secret is kept there already")
		return
	}
	if rotating, err := m.rotating(ctx, m.DB, x.ID); err != nil || rotating {
		platform.Error(w, 409, "This secret is being rotated. Finish or settle the rotation first.")
		return
	}
	resource := SourceShared + "/" + x.Name
	if in.Store == "core" {
		if !m.stepUp(w, r) {
			return
		}
		if err = m.moveIn(ctx, r, x, reason); err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
		platform.JSON(w, 200, StoreResult{State: "moved"})
		return
	}
	ref, err := m.parsePath(ctx, in.Backend, in.Path)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	_, t, err := m.refStore(ctx, ref)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	t.Reference = ref.String()
	if !m.stepUp(w, r) {
		return
	}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		platform.Error(w, 500, "Could not record the move")
		return
	}
	id := platform.ID()
	if s.needsSecond(x) {
		what := "Core writes its value to " + t.place() + ", as " + t.Reference + ". Whoever may read that path there can then see it."
		if err := m.ask(ctx, r, x, id, "store", reason, "Keep the secret "+x.Name+" in "+t.Name, what, "secret.store.request", resource, t.text()); err != nil {
			notAsked(w, err)
			return
		}
		platform.JSON(w, 202, StoreResult{State: "waiting", RequestID: id})
		return
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO secret_requests(id,secret_id,kind,user_id,username,reason,state,done_at,target) VALUES($1,$2::uuid,'store',$3,$4,$5,'done',now(),$6)`, id, x.ID, u.ID, u.Username, reason, t.text()); err != nil {
			return err
		}
		if err := platform.AuditTx(ctx, tx, r, "secret.store", resource, "success", nil, map[string]any{"reason": reason, "store": t.Name, "reference": t.Reference}); err != nil {
			return err
		}
		return m.tellMoved(ctx, tx, s, x, u, t)
	})
	if err != nil {
		platform.Error(w, 500, "Could not record the move")
		return
	}
	if err = m.moveOut(ctx, x, t, u.ID); err != nil {
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "secret.store", resource, "failure", map[string]any{"store": t.Name, "reference": t.Reference}))
		platform.Error(w, 409, err.Error())
		return
	}
	platform.JSON(w, 200, StoreResult{State: "moved"})
}

func (m *Module) tellMoved(ctx context.Context, tx pgx.Tx, s Settings, x Secret, by platform.User, t target) error {
	return m.notifyOwner(ctx, tx, s, x, by, "The secret "+x.Name+" is now kept in "+t.Name, by.Username+" moved its value to "+t.Name+". Whoever may read "+t.Reference+" there can see it. You are its owner.", false)
}

// storeAnswered moves a secret out once another administrator agreed.
func (m *Module) storeAnswered(ctx context.Context, a approvals.Approval, secret, userID, username, asked string) {
	x, err := m.one(ctx, secret)
	var t target
	if err == nil {
		err = json.Unmarshal([]byte(asked), &t)
	}
	s, serr := m.settings(ctx, m.DB)
	if err = errors.Join(err, serr); err != nil {
		return
	}
	// Whoever asked must still be an administrator.
	if _, err = m.activeAdmin(ctx, userID); err != nil {
		return
	}
	entry := platform.AuditEntry{Actor: username, Action: "secret.store", Resource: SourceShared + "/" + x.Name, Outcome: "success", Category: "change",
		Details: map[string]any{"approver": a.Responder, "store": t.Name, "reference": t.Reference}}
	// The record first, as for a reveal.
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if err := platform.WriteAudit(ctx, tx, entry); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE secret_requests SET state='done',done_at=now() WHERE id::text=$1`, a.RunID); err != nil {
			return err
		}
		return m.tellMoved(ctx, tx, s, x, platform.User{ID: userID, Username: username}, t)
	})
	if err != nil {
		return
	}
	if err = m.moveOut(ctx, x, t, userID); err == nil {
		return
	}
	entry.Outcome, entry.Details = "failure", map[string]any{"approver": a.Responder, "store": t.Name, "reference": t.Reference}
	_ = platform.WriteAudit(ctx, m.DB, entry)
	_ = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		return tell(ctx, tx, []string{userID}, tenant.Platform.String(), "The secret "+x.Name+" was not moved", "It is still kept in Core. "+err.Error(), "#Secrets?secret="+x.ID)
	})
}

// moveOut writes a value to the backend, reads it back, and only then
// replaces the one in Core by its reference. If anything fails the value
// stays in Core and the copy is deleted again.
func (m *Module) moveOut(ctx context.Context, x Secret, t target, by string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	c, ref, err := m.openTarget(ctx, t)
	if err != nil {
		return err
	}
	if rotating, err := m.rotating(ctx, m.DB, x.ID); err != nil || rotating {
		return errors.New("The secret is being rotated")
	}
	sealed, reference, err := m.sealedRow(ctx, x.Ref)
	if err != nil {
		return err
	}
	if reference {
		return errors.New("The secret is kept in a backend already")
	}
	value, err := m.Vault.Open(sealed)
	if err != nil {
		return errors.New("Could not read the secret")
	}
	release, err := secretref.Lock(ctx, m.DB, t.Backend, ref, by)
	if err != nil {
		return err
	}
	defer release()
	wrote, err := c.Set(ctx, ref, value, true)
	if err != nil {
		return err
	}
	undo := func(err error) error { return undone(ctx, c, ref, wrote, err.Error()) }
	back, _, err := c.Get(ctx, ref)
	if err != nil {
		return undo(err)
	}
	if back != value {
		return undo(errors.New("The backend did not return what was written."))
	}
	if err = m.swap(ctx, x.Ref, sealed, ref.String(), true); err != nil {
		return undo(err)
	}
	// Without this mark the secret has moved all the same.
	_ = m.keep(ctx, x.ID, t)
	return nil
}

// undone takes back a value Core just created in a backend, and adds to why
// when it could not.
func undone(ctx context.Context, c secretref.Store, ref secretref.Ref, wrote secretref.Meta, why string) error {
	var race *secretref.Race
	switch err := c.Undo(context.WithoutCancel(ctx), ref, wrote); {
	case errors.As(err, &race):
		why += " " + race.Error()
	case errors.Is(err, secretref.ErrChanged):
		why += " Somebody changed the copy at " + ref.String() + " since, so it was left there. They may have read the value: rotate it where it is in use, or choose another."
	case err != nil:
		why += " The copy at " + ref.String() + " could not be deleted: delete it there."
	}
	return errors.New(why)
}

// moveIn reads a backend's value into Core. The copy in the backend stays.
func (m *Module) moveIn(ctx context.Context, r *http.Request, x Secret, reason string) error {
	sealed, _, err := m.sealedRow(ctx, x.Ref)
	if err != nil {
		return err
	}
	ref, err := m.referenceOf(ctx, x.Ref)
	if err != nil {
		return err
	}
	if _, _, err = m.refStore(ctx, ref); err != nil {
		return err
	}
	values, err := secretref.Resolve(ctx, m.DB, m.Vault, []string{ref.String()})
	if err != nil {
		return err
	}
	value := values[ref.String()]
	if value == "" || len(value) > 16384 || strings.ContainsRune(value, 0) {
		return errors.New("The value does not fit Shared Configuration")
	}
	if err = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "secret.store", SourceShared+"/"+x.Name, "success", map[string]any{"reason": reason, "store": "core", "reference": ref.String()})); err != nil {
		return errors.New("Could not record the move")
	}
	if err = m.swap(ctx, x.Ref, sealed, value, false); err != nil {
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "secret.store", SourceShared+"/"+x.Name, "failure", map[string]any{"store": "core", "reference": ref.String()}))
	}
	return err
}

// swap replaces what Core holds for a secret, if nobody changed it since.
func (m *Module) swap(ctx context.Context, name, before, plain string, reference bool) error {
	tag, err := m.DB.Exec(ctx, `UPDATE stack_values SET value=$3,reference=$4,version=version+1 WHERE name=$1 AND secret AND value=$2`, name, before, m.Vault.Seal(plain), reference)
	if err != nil {
		return errors.New("Could not save the secret.")
	}
	if tag.RowsAffected() != 1 {
		return errors.New("Somebody changed the secret in the meantime.")
	}
	_, _ = m.refresh(ctx, name)
	return nil
}

// ValueInput gives a backend-held secret a new value, or has one
// generated.
type ValueInput struct {
	Value    string `json:"value"`
	Generate bool   `json:"generate"`
	Length   int    `json:"length"`
	Reason   string `json:"reason"`
}

func pick(value string, make bool, length int) (string, error) {
	if make {
		if length == 0 {
			length = 32
		}
		if length < 16 || length > 256 {
			return "", errors.New("Generate 16 to 256 characters")
		}
		return generate(length), nil
	}
	if value == "" {
		return "", errors.New("Give a value, or have one generated")
	}
	if len(value) > 16384 || strings.ContainsRune(value, 0) {
		return "", errors.New("Keep the value under 16 KiB, without NUL")
	}
	return value, nil
}

func (m *Module) setValue(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in ValueInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, err := checkReason(in.Reason)
	value := ""
	if err == nil {
		value, err = pick(in.Value, in.Generate, in.Length)
	}
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	x, ok := m.load(w, r)
	if !ok {
		return
	}
	if x.Source != SourceShared || !x.Reference || x.Gone {
		platform.Error(w, 409, "Only secrets kept in the backend are changed here. Change others under Shared Configuration, or rotate them.")
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	ctx := r.Context()
	resource := SourceShared + "/" + x.Name
	ref, err := m.referenceOf(ctx, x.Ref)
	var c secretref.Store
	var t target
	if err == nil {
		c, t, err = m.refStore(ctx, ref)
	}
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	t.Reference = ref.String()
	if err = m.mayChange(ctx, x.ID, t); err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	approver, ok := m.backendAgreed(w, r, "a new value of "+x.Name+" as "+ref.String()+" in "+t.place(), reason)
	if !ok {
		return
	}
	// The record first: a value never changes without one.
	details := map[string]any{"reason": reason, "reference": ref.String(), "generated": in.Generate, "approver": approver}
	if err = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "secret.value", resource, "success", details)); err != nil {
		platform.Error(w, 500, "Could not record the change")
		return
	}
	if _, err = c.Set(ctx, ref, value, false); err != nil {
		_ = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "secret.value", resource, "failure", details))
		platform.Error(w, 409, err.Error())
		return
	}
	_, _ = m.DB.Exec(ctx, `UPDATE secret_inventory SET changed_at=$2 WHERE id::text=$1`, x.ID, m.now())
	if x, ok = m.load(w, r); ok {
		platform.JSON(w, 200, x)
	}
}

// AdoptInput says why Core may change a value it did not create.
type AdoptInput struct {
	Reason string `json:"reason"`
}

// adopt lets Core change and delete a value in a backend that a typed
// reference names. Whoever saves references could otherwise overwrite
// whatever the backend's account can reach, so another administrator agrees
// to the exact place.
func (m *Module) adopt(w http.ResponseWriter, r *http.Request) {
	if !ownAdmin(w, r) {
		return
	}
	var in AdoptInput
	if !platform.Decode(w, r, &in) {
		return
	}
	reason, err := checkReason(in.Reason)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	x, ok := m.load(w, r)
	if !ok {
		return
	}
	if x.Source != SourceShared || !x.Reference || x.Gone {
		platform.Error(w, 409, "Only a Shared Configuration secret that is kept in a backend can be adopted")
		return
	}
	if !m.stepUp(w, r) {
		return
	}
	ctx := r.Context()
	ref, err := m.referenceOf(ctx, x.Ref)
	var t target
	if err == nil {
		_, t, err = m.refStore(ctx, ref)
	}
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	t.Reference = ref.String()
	if m.mayChange(ctx, x.ID, t) == nil {
		platform.Error(w, 409, "Core may change this value already")
		return
	}
	approver, waiting, err := m.Agree(ctx, r, "adopt", x.Name+" as "+t.Reference+" in "+t.place(), reason, "Let Core change "+t.Reference,
		"Core did not create this value in "+t.place()+". Administrators can then give it a new value and delete it there, through the secret "+x.Name+".", "secret.adopt")
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	if waiting {
		platform.JSON(w, 202, StoreResult{State: "waiting"})
		return
	}
	details := map[string]any{"reason": reason, "store": t.Name, "reference": t.Reference, "approver": approver}
	err = platform.WriteAudit(ctx, m.DB, platform.Entry(r, "secret.adopt", SourceShared+"/"+x.Name, "success", details))
	if err == nil {
		err = m.keep(ctx, x.ID, t)
	}
	if err != nil {
		platform.Error(w, 500, "Could not record it")
		return
	}
	platform.JSON(w, 200, StoreResult{State: "adopted"})
}

// createKept makes a new secret in the backend, with its reference in
// Shared Configuration.
func (m *Module) createKept(ctx context.Context, name string, ref secretref.Ref, t target, value string, by platform.User) error {
	if err := sharedvalues.CheckSecretName(ctx, m.DB, name, false); err != nil {
		return err
	}
	t.Reference = ref.String()
	c, _, err := m.openTarget(ctx, t)
	if err != nil {
		return err
	}
	release, err := secretref.Lock(ctx, m.DB, t.Backend, ref, by.ID)
	if err != nil {
		return err
	}
	defer release()
	wrote, err := c.Set(ctx, ref, value, true)
	if err != nil {
		return err
	}
	err = pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `INSERT INTO stack_values(name,value,secret,reference) VALUES($1,$2,true,true)`, name, m.Vault.Seal(ref.String())); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'stack-value.save',$2,'success')`, by.Username, name)
		return err
	})
	if err != nil {
		return undone(ctx, c, ref, wrote, "Could not save the secret.")
	}
	return nil
}

// others names what else reads the same key of the backend. The address has an
// entry of its own, which counts when something other than a Shared
// Configuration value names it.
func (m *Module) others(ctx context.Context, x Secret, ref secretref.Ref) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT s.name,s.detail FROM secret_inventory s WHERE s.reference AND s.gone_at IS NULL AND s.id::text<>$1
 AND (s.source<>$2 OR EXISTS(SELECT 1 FROM secret_usages u WHERE u.secret_id=s.id AND u.kind<>'shared'))`, x.ID, SourceReference)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var name, detail string
		if err = rows.Scan(&name, &detail); err != nil {
			return nil, err
		}
		if o, err := secretref.Parse(detail); err == nil && o.Same(ref) {
			out = append(out, name)
		}
	}
	slices.Sort(out)
	return out, rows.Err()
}

// dropTarget is the backend's copy a delete takes along, once nothing else
// reads it.
func (m *Module) dropTarget(ctx context.Context, x Secret) (target, error) {
	if !x.Reference {
		return target{}, errors.New("This secret is not kept in a backend")
	}
	ref, err := m.referenceOf(ctx, x.Ref)
	if err != nil {
		return target{}, err
	}
	names, err := m.others(ctx, x, ref)
	if err != nil {
		return target{}, errors.New("Could not check what else reads it")
	}
	if len(names) > 0 {
		return target{}, errors.New("The value in the backend is read by others too: " + strings.Join(names[:min(3, len(names))], ", ") + ". Delete only the secret here.")
	}
	_, t, err := m.refStore(ctx, ref)
	t.Reference, t.Drop = ref.String(), true
	if err == nil {
		err = m.mayChange(ctx, x.ID, t)
	}
	return t, err
}

// deleteWith deletes a secret and, where asked, the value in the backend.
// The backend goes first: if it refuses, nothing is lost here.
func (m *Module) deleteWith(ctx context.Context, id string, t target) error {
	if t.Drop {
		x, err := m.one(ctx, id)
		if err != nil {
			return err
		}
		now, err := m.dropTarget(ctx, x)
		if err != nil {
			return err
		}
		if now != t {
			return errMoved
		}
		c, ref, err := m.openTarget(ctx, t)
		if err == nil {
			err = c.Drop(ctx, ref)
		}
		if err != nil {
			return err
		}
	}
	return m.deleteShared(ctx, id)
}
