package delivery

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
)

// The workspace Git webhook secret is stored sealed with the Vault. Secrets
// saved before that are plain 40-digit hex tokens: they keep working and are
// sealed the first time they are used.
var legacySecret = regexp.MustCompile(`^[0-9a-f]{40}$`)

// openGitSecret returns the clear secret of a stored value, and whether the
// value is a legacy unsealed one.
func (m *Module) openGitSecret(stored string) (secret string, legacy bool, err error) {
	if stored == "" {
		return "", false, nil
	}
	if m.Vault != nil {
		if s, err := m.Vault.Open(stored); err == nil {
			return s, false, nil
		}
	}
	if legacySecret.MatchString(stored) {
		return stored, true, nil
	}
	return "", false, errors.New("Could not decrypt the workspace's Git webhook secret")
}

// gitSecret returns a workspace's clear secret, sealing a legacy one in
// place (only if it is still the stored value).
func (m *Module) gitSecret(ctx context.Context, ws, stored string) (string, error) {
	secret, legacy, err := m.openGitSecret(stored)
	if err != nil || !legacy || m.Vault == nil {
		return secret, err
	}
	_, _ = m.DB.Exec(ctx, `UPDATE delivery_settings SET git_secret=$3 WHERE workspace_id::text=$1 AND git_secret=$2`, ws, stored, m.Vault.Seal(secret))
	return secret, nil
}

// sealedGitSecret is the value to store for a workspace's secret: the
// current one, sealed if it is legacy, or a new one.
func (m *Module) sealedGitSecret(stored string) (string, error) {
	secret, legacy, err := m.openGitSecret(stored)
	switch {
	case err != nil:
		return "", err
	case secret == "":
		return m.Vault.Seal(token()), nil
	case legacy:
		return m.Vault.Seal(secret), nil
	}
	return stored, nil
}

// webhookURL is the address the repository calls. It carries the secret as
// ?secret= for providers that cannot send a header; prefer a header (see
// hookAuthorized).
func (m *Module) webhookURL(ctx context.Context, ws, secret string) string {
	if m.Base == nil || secret == "" {
		return ""
	}
	return strings.TrimRight(m.Base(ctx), "/") + "/hooks/workspace-git/" + ws + "?secret=" + secret
}

// hookAuthorized checks a workspace Git webhook delivery against the clear
// secret. A token header wins: "Authorization: Bearer", X-WMI-Token or
// X-Gitlab-Token (GitLab's secret token) must equal the secret. Otherwise an
// HMAC-SHA256 signature of the body in X-Hub-Signature-256 (GitHub,
// "sha256=<hex>"), X-Gitea-Signature or X-Forgejo-Signature. ?secret= is
// accepted only when no token or signature header is sent, for hooks set up
// before headers were supported.
func hookAuthorized(secret string, h http.Header, query string, body []byte) bool {
	if secret == "" {
		return false
	}
	equal := func(t string) bool { return subtle.ConstantTimeCompare([]byte(t), []byte(secret)) == 1 }
	if a := h.Get("Authorization"); len(a) > 7 && strings.EqualFold(a[:7], "bearer ") {
		return equal(strings.TrimSpace(a[7:]))
	}
	for _, name := range []string{"X-WMI-Token", "X-Gitlab-Token"} {
		if t := h.Get(name); t != "" {
			return equal(t)
		}
	}
	sig := ""
	if s := h.Get("X-Hub-Signature-256"); s != "" {
		if !strings.HasPrefix(s, "sha256=") {
			return false
		}
		sig = strings.TrimPrefix(s, "sha256=")
	} else if s := h.Get("X-Gitea-Signature"); s != "" {
		sig = s
	} else if s := h.Get("X-Forgejo-Signature"); s != "" {
		sig = s
	}
	if sig != "" {
		want, err := hex.DecodeString(sig)
		if err != nil {
			return false
		}
		mac := hmac.New(sha256.New, []byte(secret))
		mac.Write(body)
		return hmac.Equal(want, mac.Sum(nil))
	}
	return query != "" && equal(query)
}

// rotateGitSecret replaces a workspace's Git webhook secret; the old one
// stops working at once. The new secret is returned once here (and in the
// webhook address the settings show).
func (m *Module) rotateGitSecret(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	ws := r.PathValue("id")
	secret := token()
	tag, err := m.DB.Exec(r.Context(), `UPDATE delivery_settings SET git_secret=$2 WHERE workspace_id::text=$1`, ws, m.Vault.Seal(secret))
	if err != nil {
		platform.Error(w, 500, "Could not rotate the secret")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Save the workspace's delivery settings first")
		return
	}
	platform.Audit(m.DB, r, "delivery.git.secret.rotate", ws, "success")
	platform.JSON(w, 200, map[string]string{"secret": secret, "path": "/hooks/workspace-git/" + ws, "webhook": m.webhookURL(r.Context(), ws, secret)})
}

// pullLocks serializes pulls of one workspace in this process, so webhook
// bursts do not each hold a database connection while they wait.
var pullLocks sync.Map

// pullLockWait bounds how long a pull waits for another of the same
// workspace.
var pullLockWait = 2 * time.Minute

// lockPull serializes pulls of a workspace: in this process with a mutex,
// across Core instances with an advisory lock on a dedicated connection
// (platform.LockConn, keyed by schema). The returned function releases both.
func (m *Module) lockPull(ctx context.Context, ws string) (func(), error) {
	v, _ := pullLocks.LoadOrStore(ws, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	wctx, cancel := context.WithTimeout(ctx, pullLockWait)
	defer cancel()
	got := make(chan struct{})
	go func() { mu.Lock(); close(got) }()
	select {
	case <-got:
	case <-wctx.Done():
		// Release the mutex once the waiting goroutine takes it.
		go func() { <-got; mu.Unlock() }()
		return nil, fmt.Errorf("Another Git pull of this workspace is still running")
	}
	conn, err := platform.LockConn(wctx, m.DB, "wmi.delivery.git.pull:"+ws, true)
	if err != nil || conn == nil {
		mu.Unlock()
		if err == nil || wctx.Err() != nil {
			err = fmt.Errorf("Another Git pull of this workspace is still running")
		}
		return nil, err
	}
	return func() {
		_ = conn.Close(context.Background())
		mu.Unlock()
	}, nil
}

// hookPulls coalesces webhook-triggered pulls per workspace: while one runs,
// further deliveries only ask for one more pull after it.
var hookPulls = struct {
	sync.Mutex
	state map[string]int // 1 running, 2 running and another requested
}{state: map[string]int{}}

// pullSoon pulls a workspace in the background, at most one at a time per
// workspace, with one more after it when deliveries arrived meanwhile.
func (m *Module) pullSoon(ws string, pull func(ctx context.Context, ws string) error) {
	hookPulls.Lock()
	if s := hookPulls.state[ws]; s > 0 {
		hookPulls.state[ws] = 2
		hookPulls.Unlock()
		return
	}
	hookPulls.state[ws] = 1
	hookPulls.Unlock()
	go func() {
		for {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			_ = pull(ctx, ws)
			cancel()
			hookPulls.Lock()
			if hookPulls.state[ws] == 2 {
				hookPulls.state[ws] = 1
				hookPulls.Unlock()
				continue
			}
			delete(hookPulls.state, ws)
			hookPulls.Unlock()
			return
		}
	}()
}
