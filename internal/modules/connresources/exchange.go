package connresources

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sort"
	"strings"
	"time"

	"wemanageit/internal/modules/live"
	"wemanageit/internal/platform"
	"wemanageit/internal/pluginkit"
)

// Token exchange (plugin credential types): a credential whose auth has a
// token-exchange entry signs in at its sign-in address for a short-lived
// token (SeaTable, Wekan, Taiga, FileMaker). Core keeps the token as it
// keeps OAuth2 tokens, sealed in credential_state and fetched under a row
// lock, so replicas sign in once; it signs in again when the token
// expires, after a 401, and whenever the Credential is saved.

// exchangeEntry is a plugin type's token-exchange entry.
func exchangeEntry(t Type) *pluginkit.Auth {
	if t.Auth == nil {
		return nil
	}
	for i := range t.Auth.Auth {
		if t.Auth.Auth[i].Type == "token-exchange" && t.Auth.Auth[i].Exchange != nil {
			return &t.Auth.Auth[i]
		}
	}
	return nil
}

// exchanges says whether a credential type signs in for a token.
func exchanges(kind string) bool {
	t, ok := pluginType(kind)
	return ok && exchangeEntry(t) != nil
}

// exchangePrint identifies the values a token was signed in with, without
// its secrets (a save forgets the token anyway).
func exchangePrint(t Type, v map[string]any) string {
	secret := SecretFields(t.Schema)
	keys := []string{}
	for k := range v {
		if !slices.Contains(secret, k) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := []string{t.Name}
	for _, k := range keys {
		parts = append(parts, k+"="+fmt.Sprint(v[k]))
	}
	return hashOf(strings.Join(parts, "\x00"))[:32]
}

// exchangeToken returns the token a token-exchange credential signed in
// for, signing in when there is none, it expires within refreshMargin, or
// stale (a token an API refused) is still the current one.
func (m *Module) exchangeToken(ctx context.Context, s stored, t Type, v map[string]any, actor platform.User, job, stale string, adminSaved bool) (string, error) {
	a := exchangeEntry(t)
	cfg := exchangePrint(t, v)
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return "", errors.New("Credential storage unavailable")
	}
	defer tx.Rollback(ctx)
	var sealedKey string
	if err = tx.QueryRow(ctx, `SELECT key FROM workspace_keys WHERE workspace_id::text=$1 FOR SHARE`, s.WorkspaceID).Scan(&sealedKey); err != nil {
		return "", errors.New("Could not load the workspace key")
	}
	key, err := m.open(ctx, sealedKey)
	if err != nil {
		return "", err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO credential_state(resource_id) VALUES($1) ON CONFLICT DO NOTHING`, s.ID); err != nil {
		return "", errors.New("Credential storage unavailable")
	}
	st, err := scanState(tx.QueryRow(ctx, `SELECT `+stateColumns+` FROM credential_state WHERE resource_id::text=$1 FOR UPDATE`, s.ID))
	if err != nil {
		return "", errors.New("Credential storage unavailable")
	}
	if st.access != "" && st.config == cfg && (st.expiresAt == nil || st.expiresAt.After(time.Now().Add(refreshMargin))) {
		access, err := key.Open(st.access)
		if err == nil && access != stale {
			return access, tx.Commit(ctx)
		}
	}
	token, ttl, err := m.signIn(ctx, t, a, v, adminSaved)
	if err != nil {
		err = fmt.Errorf("Credential %s: %w", s.Name, err)
		_, _ = tx.Exec(ctx, `UPDATE credential_state SET access='',error=$2 WHERE resource_id::text=$1`, s.ID, clip(err.Error(), 300))
		_ = live.Publish(ctx, tx, "/credentials/"+s.ID)
		if tx.Commit(ctx) == nil {
			m.audit(ctx, actor, "credential.exchange", s.ID, "failure", map[string]any{"name": s.Name, "reason": clip(err.Error(), 300), "job": job})
		}
		return "", err
	}
	if err = storeTokens(ctx, tx, s.ID, key, tokenResponse{Access: token, ExpiresIn: int64(ttl / time.Second)}, cfg, ""); err != nil {
		return "", errors.New("Could not save the credential's token")
	}
	_ = live.Publish(ctx, tx, "/credentials/"+s.ID)
	if err = tx.Commit(ctx); err != nil {
		return "", errors.New("Could not save the credential's token")
	}
	if m.Jobs != nil {
		m.Jobs.Mask(ctx, job, token)
	}
	return token, nil
}

// signIn sends a credential's sign-in request, to one of its hosts only,
// and reads the token from the answer. Its errors never carry the
// credential's secrets or the answer.
func (m *Module) signIn(ctx context.Context, t Type, a *pluginkit.Auth, v map[string]any, adminSaved bool) (string, time.Duration, error) {
	values, secrets := map[string]string{}, []string{}
	for k, x := range v {
		if x != nil {
			values[k] = fmt.Sprint(x)
		}
	}
	for _, k := range SecretFields(t.Schema) {
		secrets = append(secrets, values[k])
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	req, err := a.Exchange.Request(ctx, values)
	if err != nil {
		return "", 0, err
	}
	hosts, _ := ParseHosts(text(v, "allowedHosts"))
	switch {
	case req.URL.User != nil:
		return "", 0, errors.New("the sign-in address may not hold credentials")
	case req.URL.Scheme != "https" && !(adminSaved && req.URL.Scheme == "http"):
		return "", 0, errors.New("Core signs in over https only")
	case !HostAllowed(hosts, req.URL):
		return "", 0, fmt.Errorf("the sign-in address's host %s is not one of the credential's hosts", hostOnly(req.URL))
	}
	res, err := m.egressClient(adminSaved).Do(req)
	if err != nil {
		return "", 0, fmt.Errorf("could not reach the sign-in address: %s", clip(scrubText(err.Error(), secrets...), 200))
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	return a.Exchange.Answer(res.StatusCode, body)
}
