package ai

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/flows/llm"
	"wemanageit/internal/platform"
)

// Keys. A person saves their own key for a provider on My AI; an
// administrator saves a global key or a group's key on Providers. Each is
// sealed with the vault, bound to its row, scope, owner, provider and the
// address it was saved for, and never returned by any endpoint: lists show
// only that a key exists, when it was saved, rotated and tested. Removing a
// key archives its row and destroys the sealed value.
//
// A call resolves its key in this order: the person's own key (when the
// provider's key mode is per_user), a key of one of their groups (per_user
// or group), the global key (per_user, group or global); otherwise it is
// refused, naming the policy. A person's key is only ever used for that
// person: nothing resolves another person's key, administrators included.

// KeyInfo is a stored key, never its value.
type KeyInfo struct {
	ID       string `json:"id"`
	Scope    string `json:"scope"`
	Provider string `json:"provider"`
	// Owner is the group's ID for a group key; empty otherwise.
	Owner     string     `json:"owner,omitempty"`
	OwnerName string     `json:"ownerName,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	RotatedAt *time.Time `json:"rotatedAt"`
	TestedAt  *time.Time `json:"testedAt"`
	TestOK    *bool      `json:"testOk"`
	// TestMessage is the last test's result, never a key.
	TestMessage string `json:"testMessage"`
	// Stale says the provider's address changed since the key was saved:
	// it is not sent anywhere until it is entered again.
	Stale bool `json:"stale"`
}

// KeyInput is a key to save or rotate.
type KeyInput struct {
	Key string `json:"key"`
	// Scope (global or group) and GroupID are for administrators' keys.
	Scope   string `json:"scope,omitempty"`
	GroupID string `json:"groupId,omitempty"`
}

func checkKey(k string) (string, error) {
	k = strings.TrimSpace(k)
	if len(k) < 8 || len(k) > 4096 {
		return "", errors.New("A key is 8 to 4,096 characters")
	}
	for _, r := range k {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return "", errors.New("A key has no spaces or control characters")
		}
	}
	return k, nil
}

// associated is what a sealed key is bound to.
func associated(id string, t int64, scope, owner, provider, endpoint string) string {
	return strings.Join([]string{id, fmt.Sprint(t), scope, owner, provider, endpoint}, "\x00")
}

// saveKey seals and stores a key for one scope and owner, replacing the
// live one (a rotation keeps the row). It returns the row's ID.
func (m *Module) saveKey(ctx context.Context, r *http.Request, scope, owner, provider, key string) (string, bool, error) {
	pp, err := m.providerPolicy(ctx, provider)
	if err != nil {
		return "", false, err
	}
	endpoint := endpointOf(pp)
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", false, err
	}
	defer tx.Rollback(ctx)
	var id string
	err = tx.QueryRow(ctx, `SELECT id::text FROM ai_keys WHERE tenant_id=$1 AND scope=$2 AND owner=$3 AND provider=$4 AND archived_at IS NULL FOR UPDATE`,
		tid(ctx), scope, owner, provider).Scan(&id)
	rotated := err == nil
	if !rotated {
		id = newID()
	}
	sealed := m.Vault.SealFor(keyPurpose, associated(id, tid(ctx), scope, owner, provider, endpoint), key)
	if rotated {
		_, err = tx.Exec(ctx, `UPDATE ai_keys SET sealed=$2,endpoint=$3,rotated_at=now(),tested_at=NULL,test_ok=NULL,test_message='' WHERE id=$1::uuid`, id, sealed, endpoint)
	} else {
		_, err = tx.Exec(ctx, `INSERT INTO ai_keys(id,tenant_id,scope,owner,provider,sealed,endpoint,created_by) VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8)`,
			id, tid(ctx), scope, owner, provider, sealed, endpoint, u.Username)
	}
	if err != nil {
		return "", false, err
	}
	action := "ai.key.create"
	if rotated {
		action = "ai.key.rotate"
	}
	// The audit entry names the scope and provider, never the key.
	if err = platform.AuditTx(ctx, tx, r, action, "ai/keys/"+id, "success", nil, map[string]any{"scope": scope, "provider": provider, "group": groupOnly(scope, owner)}); err != nil {
		return "", false, err
	}
	return id, rotated, tx.Commit(ctx)
}

func groupOnly(scope, owner string) string {
	if scope == "group" {
		return owner
	}
	return ""
}

// archiveKey removes a key: the row stays for the record, the sealed value
// is destroyed.
func (m *Module) archiveKey(ctx context.Context, r *http.Request, id string) error {
	u := platform.CurrentUser(r)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	var scope, provider, owner string
	if err = tx.QueryRow(ctx, `UPDATE ai_keys SET sealed='',archived_at=now(),archived_by=$3 WHERE id::text=$1 AND tenant_id=$2 AND archived_at IS NULL RETURNING scope,provider,owner`,
		id, tid(ctx), u.Username).Scan(&scope, &provider, &owner); err != nil {
		return err
	}
	if err = platform.AuditTx(ctx, tx, r, "ai.key.remove", "ai/keys/"+id, "success", nil, map[string]any{"scope": scope, "provider": provider, "group": groupOnly(scope, owner)}); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// openKey opens a stored key for the provider's current address. A key
// saved for another address, or sealed for another row, does not open.
func (m *Module) openKey(ctx context.Context, id, scope, owner, provider, sealed, endpoint string) (string, error) {
	if !strings.HasPrefix(sealed, "v2:") {
		return "", errors.New("the stored key is not usable; enter it again")
	}
	plain, legacy, err := m.Vault.OpenFor(keyPurpose, associated(id, tid(ctx), scope, owner, provider, endpoint), sealed)
	if err != nil || legacy {
		return "", errors.New("the stored key was saved for another address or cannot be opened; enter it again")
	}
	return plain, nil
}

// Resolved is the key a call uses: never shown, only sent.
type Resolved struct {
	Key string
	// Source is user, group or global, for messages and the audit trail.
	Source string
	KeyID  string
}

// ResolveKey finds the key a person's call to a provider uses, in the
// order user, group, global, or refuses naming the policy. A local
// provider may need no key at all.
func (m *Module) ResolveKey(ctx context.Context, userID, provider string) (Resolved, error) {
	pp, err := m.providerPolicy(ctx, provider)
	if err != nil {
		return Resolved{}, refuse("policy unavailable", "the AI policy could not be read, so nothing is sent")
	}
	prov, _ := llm.ProviderOf(provider)
	endpoint := endpointOf(pp)
	type cand struct{ scope, owner string }
	var order []cand
	switch pp.KeyMode {
	case KeyPerUser:
		order = append(order, cand{"user", userID})
		fallthrough
	case KeyGroup:
		groups, err := m.groupsOf(ctx, userID)
		if err != nil {
			return Resolved{}, refuse("policy unavailable", "the AI policy could not be read, so nothing is sent")
		}
		for _, g := range groups {
			order = append(order, cand{"group", g})
		}
		fallthrough
	case KeyGlobal:
		order = append(order, cand{"global", ""})
	default:
		return Resolved{}, refuse(prov.Title+" disabled", "%s is disabled in Artificial Intelligence → Policy", prov.Title)
	}
	stale := false
	for _, c := range order {
		var id, sealed, keyEndpoint string
		err := m.DB.QueryRow(ctx, `SELECT id::text,sealed,endpoint FROM ai_keys WHERE tenant_id=$1 AND scope=$2 AND owner=$3 AND provider=$4 AND archived_at IS NULL`,
			tid(ctx), c.scope, c.owner, provider).Scan(&id, &sealed, &keyEndpoint)
		if err != nil {
			continue
		}
		if keyEndpoint != endpoint {
			// Saved for another address: never sent to this one.
			stale = true
			continue
		}
		key, err := m.openKey(ctx, id, c.scope, c.owner, provider, sealed, endpoint)
		if err != nil {
			stale = true
			continue
		}
		return Resolved{Key: key, Source: c.scope, KeyID: id}, nil
	}
	if isLocal(pp) {
		// Local servers often take no key.
		return Resolved{Source: "none"}, nil
	}
	if stale {
		return Resolved{}, refuse("key for "+prov.Title, "the key for %s was saved for another address of the provider; enter it again", prov.Title)
	}
	switch pp.KeyMode {
	case KeyPerUser:
		return Resolved{}, refuse("key mode Per User for "+prov.Title, "%s needs your own key on My AI, and no group or global key is set", prov.Title)
	case KeyGroup:
		return Resolved{}, refuse("key mode Group for "+prov.Title, "%s uses group keys, and none of your groups has one", prov.Title)
	}
	return Resolved{}, refuse("key mode Global for "+prov.Title, "%s uses the global key, and none is set", prov.Title)
}

// keyInfos lists the keys of a scope (and owner, unless any), never their
// values.
func (m *Module) keyInfos(ctx context.Context, where string, args ...any) ([]KeyInfo, error) {
	pps, err := m.providerPolicies(ctx)
	if err != nil {
		return nil, err
	}
	endpoints := map[string]string{}
	for _, p := range pps {
		endpoints[p.Provider] = endpointOf(p)
	}
	rows, err := m.DB.Query(ctx, `SELECT k.id::text,k.scope,k.provider,k.owner,COALESCE(g.name,''),k.created_at,k.rotated_at,k.tested_at,k.test_ok,k.test_message,k.endpoint
 FROM ai_keys k LEFT JOIN iam_groups g ON k.scope='group' AND g.id::text=k.owner WHERE k.archived_at IS NULL AND `+where+` ORDER BY k.provider,k.scope,g.name`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []KeyInfo{}
	for rows.Next() {
		var k KeyInfo
		var endpoint string
		if err := rows.Scan(&k.ID, &k.Scope, &k.Provider, &k.Owner, &k.OwnerName, &k.CreatedAt, &k.RotatedAt, &k.TestedAt, &k.TestOK, &k.TestMessage, &endpoint); err != nil {
			return nil, err
		}
		k.Stale = endpoint != endpoints[k.Provider]
		if k.Scope != "group" {
			k.Owner = ""
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

// --- HTTP: a person's own keys ---

func (m *Module) user(w http.ResponseWriter, r *http.Request) (platform.User, bool) {
	u := platform.CurrentUser(r)
	if u.ID == "" {
		platform.Error(w, 401, "Sign in first")
		return u, false
	}
	return u, true
}

// userWithUse is a signed-in person holding Use AI.
func (m *Module) userWithUse(w http.ResponseWriter, r *http.Request) (platform.User, bool) {
	u, ok := m.user(w, r)
	if !ok {
		return u, false
	}
	if m.HasRight == nil || !m.HasRight(r.Context(), u.ID, RightUse) {
		platform.Error(w, 403, "This needs the Use AI right")
		return u, false
	}
	return u, true
}

func (m *Module) putMyKey(w http.ResponseWriter, r *http.Request) {
	u, ok := m.userWithUse(w, r)
	if !ok {
		return
	}
	provider := r.PathValue("provider")
	prov, known := llm.ProviderOf(provider)
	if !known {
		platform.Error(w, 404, "AI provider not found")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var in KeyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	key, err := checkKey(in.Key)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	pp, err := m.providerPolicy(r.Context(), provider)
	if err != nil {
		platform.Error(w, 500, "Could not read the AI policy")
		return
	}
	if pp.KeyMode != KeyPerUser {
		platform.Error(w, 403, fmt.Sprintf("Refused by the AI policy (key mode %s for %s): people cannot bring their own key for %s", keyModeTitle(pp.KeyMode), prov.Title, prov.Title))
		return
	}
	if _, _, err := m.saveKey(r.Context(), r, "user", u.ID, provider, key); err != nil {
		platform.Error(w, 500, "Could not save the key")
		return
	}
	keys, _ := m.keyInfos(r.Context(), `k.tenant_id=$1 AND k.scope='user' AND k.owner=$2 AND k.provider=$3`, tid(r.Context()), u.ID, provider)
	if len(keys) == 0 {
		platform.Error(w, 500, "Could not save the key")
		return
	}
	platform.JSON(w, 200, keys[0])
}

func (m *Module) removeMyKey(w http.ResponseWriter, r *http.Request) {
	u, ok := m.user(w, r)
	if !ok {
		return
	}
	var id string
	if m.DB.QueryRow(r.Context(), `SELECT id::text FROM ai_keys WHERE tenant_id=$1 AND scope='user' AND owner=$2 AND provider=$3 AND archived_at IS NULL`,
		tid(r.Context()), u.ID, r.PathValue("provider")).Scan(&id) != nil {
		platform.Error(w, 404, "You have no key for this provider")
		return
	}
	if err := m.archiveKey(r.Context(), r, id); err != nil {
		platform.Error(w, 500, "Could not remove the key")
		return
	}
	platform.JSON(w, 200, map[string]any{"removed": true})
}

// TestResult is a connection test: whether the key works and the models
// the provider lists. It never holds the key.
type TestResult struct {
	OK      bool        `json:"ok"`
	Message string      `json:"message"`
	Models  []ModelInfo `json:"models"`
	// Locality is local or cloud; Adapter the API WeManageIt speaks to it.
	Locality string `json:"locality"`
	Adapter  string `json:"adapter"`
}

func (m *Module) testMyKey(w http.ResponseWriter, r *http.Request) {
	u, ok := m.userWithUse(w, r)
	if !ok {
		return
	}
	provider := r.PathValue("provider")
	if _, known := llm.ProviderOf(provider); !known {
		platform.Error(w, 404, "AI provider not found")
		return
	}
	ctx := r.Context()
	// A test sends the key to the provider, so it is a call like any other.
	if err := m.Authorize(ctx, Call{UserID: u.ID, Provider: provider, Feature: "test"}); err != nil {
		platform.Error(w, 403, err.Error())
		return
	}
	var id, sealed, endpoint string
	if m.DB.QueryRow(ctx, `SELECT id::text,sealed,endpoint FROM ai_keys WHERE tenant_id=$1 AND scope='user' AND owner=$2 AND provider=$3 AND archived_at IS NULL`,
		tid(ctx), u.ID, provider).Scan(&id, &sealed, &endpoint) != nil {
		platform.Error(w, 404, "You have no key for this provider")
		return
	}
	platform.JSON(w, 200, m.runTest(ctx, id, "user", u.ID, provider, sealed, endpoint))
}

// runTest lists the provider's models with a stored key and records the
// outcome on the key, never the key.
func (m *Module) runTest(ctx context.Context, id, scope, owner, provider, sealed, keyEndpoint string) TestResult {
	pp, err := m.providerPolicy(ctx, provider)
	prov, _ := llm.ProviderOf(provider)
	res := TestResult{Models: []ModelInfo{}, Adapter: prov.API}
	if err != nil {
		res.Message = "Could not read the AI policy"
		return res
	}
	res.Locality = locality(pp)
	if keyEndpoint != endpointOf(pp) {
		res.Message = "The provider's address changed since this key was saved; enter the key again"
	} else if key, err := m.openKey(ctx, id, scope, owner, provider, sealed, endpointOf(pp)); err != nil {
		res.Message = err.Error()
	} else if models, err := m.listModels(ctx, pp, key); err != nil {
		res.Message = err.Error()
	} else {
		res.OK, res.Models = true, models
		res.Message = fmt.Sprintf("%s accepted the key and lists %d models", prov.Title, len(models))
	}
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE ai_keys SET tested_at=now(),test_ok=$2,test_message=$3 WHERE id::text=$1 AND tenant_id=$4`, id, res.OK, clip(res.Message, 300), tid(ctx))
	return res
}

// --- HTTP: administrators' global and group keys ---

func (m *Module) putSharedKey(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	provider := r.PathValue("provider")
	if _, known := llm.ProviderOf(provider); !known {
		platform.Error(w, 404, "AI provider not found")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var in KeyInput
	if !platform.Decode(w, r, &in) {
		return
	}
	key, err := checkKey(in.Key)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	owner := ""
	switch in.Scope {
	case "global":
		// One key for everyone is for administrators themselves; Manage AI
		// saves group keys only.
		if !realAdmin(r) {
			platform.Error(w, 403, "Only an administrator sets the key for everyone")
			return
		}
	case "group":
		var exists bool
		if m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM iam_groups WHERE id::text=$1 AND tenant_id=$2)`, in.GroupID, tid(ctx)).Scan(&exists) != nil || !exists {
			platform.Error(w, 400, "Choose a group that exists")
			return
		}
		owner = in.GroupID
	default:
		platform.Error(w, 400, "The scope is global or group")
		return
	}
	// A key everyone may use is a change worth a recent sign-in.
	if m.StepUp != nil && !m.StepUp(w, r) {
		return
	}
	id, _, err := m.saveKey(ctx, r, in.Scope, owner, provider, key)
	if err != nil {
		platform.Error(w, 500, "Could not save the key")
		return
	}
	keys, _ := m.keyInfos(ctx, `k.tenant_id=$1 AND k.id::text=$2`, tid(ctx), id)
	if len(keys) == 0 {
		platform.Error(w, 500, "Could not save the key")
		return
	}
	platform.JSON(w, 200, keys[0])
}

func (m *Module) removeSharedKey(w http.ResponseWriter, r *http.Request) {
	if !m.admin(w, r) {
		return
	}
	ctx := r.Context()
	var scope string
	// People's own keys are theirs alone: an administrator cannot reach them
	// here, and a guessed ID answers like a missing one.
	if m.DB.QueryRow(ctx, `SELECT scope FROM ai_keys WHERE id::text=$1 AND tenant_id=$2 AND archived_at IS NULL AND scope IN ('global','group')`, r.PathValue("id"), tid(ctx)).Scan(&scope) != nil {
		platform.Error(w, 404, "Key not found")
		return
	}
	if err := m.archiveKey(ctx, r, r.PathValue("id")); err != nil {
		platform.Error(w, 500, "Could not remove the key")
		return
	}
	platform.JSON(w, 200, map[string]any{"removed": true})
}

// DeleteUserKeys removes a person's own sealed keys, archived ones too,
// when their account is deleted (auth's OnDelete, inside its transaction):
// nobody else may ever use them, so nothing is kept.
func (m *Module) DeleteUserKeys(ctx context.Context, tx pgx.Tx, userID string) error {
	if _, err := tx.Exec(ctx, `DELETE FROM ai_keys WHERE tenant_id=$1 AND scope='user' AND owner=$2`, tid(ctx), userID); err != nil {
		return err
	}
	// Their previews, log read counts and digests go with them.
	for _, table := range []string{"ai_help_shares", "ai_log_reads", "ai_digests"} {
		if _, err := tx.Exec(ctx, `DELETE FROM `+table+` WHERE tenant_id=$1 AND user_id=$2`, tid(ctx), userID); err != nil {
			return err
		}
	}
	// Their AI clients stop at once; the records stay for the audit trail.
	for _, table := range []string{"ai_access_keys", "ai_oauth_grants"} {
		if _, err := tx.Exec(ctx, `UPDATE `+table+` SET revoked_at=now(),revoked_by='system',revoke_reason='Account deleted' WHERE tenant_id=$1 AND user_id=$2 AND revoked_at IS NULL`, tid(ctx), userID); err != nil {
			return err
		}
	}
	return nil
}

func keyModeTitle(mode string) string {
	switch mode {
	case KeyPerUser:
		return "Per User"
	case KeyGlobal:
		return "Global"
	case KeyGroup:
		return "Group"
	}
	return "Disabled"
}

// newID is a random UUID (version 4).
func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}
