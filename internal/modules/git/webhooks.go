package git

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/jackc/pgx/v5"
	"io"
	"net/http"
	"strings"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
)

func (m *Module) rotateSecret(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	secret := strings.ReplaceAll(platform.ID()+platform.ID(), "-", "")
	tag, err := m.DB.Exec(r.Context(), `UPDATE git_repositories SET webhook_secret=$2 WHERE id=$1`, r.PathValue("id"), m.Vault.Seal(secret))
	if err != nil {
		platform.Error(w, 500, "Could not rotate webhook secret")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Repository not found")
		return
	}
	platform.Audit(m.DB, r, "git.webhook.rotate", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]string{"secret": secret, "path": "/hooks/git/" + r.PathValue("id")})
}
func validSignature(provider, secret string, body []byte, header http.Header) bool {
	if secret == "" {
		return false
	}
	if provider == "gitlab" {
		return hmac.Equal([]byte(secret), []byte(header.Get("X-Gitlab-Token")))
	}
	supplied := ""
	switch provider {
	case "github":
		s := header.Get("X-Hub-Signature-256")
		if !strings.HasPrefix(s, "sha256=") {
			return false
		}
		supplied = strings.TrimPrefix(s, "sha256=")
	case "gitea":
		supplied = header.Get("X-Gitea-Signature")
	case "forgejo":
		supplied = header.Get("X-Forgejo-Signature")
		if supplied == "" {
			supplied = header.Get("X-Gitea-Signature")
		}
	default:
		return false
	}
	decoded, err := hex.DecodeString(supplied)
	if err != nil {
		return false
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return hmac.Equal(decoded, mac.Sum(nil))
}

// VerifyPushSignature shares provider authentication with configurable triggers.
func VerifyPushSignature(provider, secret string, body []byte, header http.Header) bool {
	return validSignature(provider, secret, body, header)
}
func IsPushEvent(provider string, header http.Header) bool { return pushEvent(provider, header) }
func pushEvent(provider string, h http.Header) bool {
	switch provider {
	case "github":
		return h.Get("X-Github-Event") == "push"
	case "gitlab":
		return h.Get("X-Gitlab-Event") == "Push Hook"
	case "gitea":
		return h.Get("X-Gitea-Event") == "push"
	case "forgejo":
		return h.Get("X-Forgejo-Event") == "push" || h.Get("X-Gitea-Event") == "push"
	}
	return false
}
func (m *Module) webhook(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024*1024))
	if err != nil {
		platform.Error(w, 413, "Webhook payload exceeds 1 MiB")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 503, "Webhook storage unavailable")
		return
	}
	defer tx.Rollback(r.Context())
	// Serialize delivery deduplication and queue insertion with repository edits.
	repo, err := scanRepo(tx.QueryRow(r.Context(), `SELECT `+repoColumns+` FROM git_repositories WHERE id=$1 FOR UPDATE`, r.PathValue("id")))
	if err != nil || !repo.Webhook {
		platform.Error(w, 404, "Webhook unavailable")
		return
	}
	var encrypted, owner string
	if tx.QueryRow(r.Context(), `SELECT webhook_secret,owner_id FROM git_repositories WHERE id=$1`, repo.ID).Scan(&encrypted, &owner) != nil {
		platform.Error(w, 503, "Webhook unavailable")
		return
	}
	secret := ""
	if encrypted != "" {
		secret, err = m.Vault.Open(encrypted)
	}
	if err != nil || !validSignature(repo.Provider, secret, body, r.Header) {
		platform.Error(w, 401, "Invalid webhook authentication")
		return
	}
	var event struct {
		Ref     string `json:"ref"`
		Deleted bool   `json:"deleted"`
		After   string `json:"after"`
	}
	if json.Unmarshal(body, &event) != nil {
		platform.Error(w, 400, "Invalid event JSON")
		return
	}
	if !pushEvent(repo.Provider, r.Header) || event.Ref != "refs/heads/"+repo.Branch || event.Deleted || event.After == strings.Repeat("0", 40) || repo.Commit != "" {
		platform.JSON(w, 202, map[string]string{"status": "ignored", "reason": "Only pushes to the configured unpinned branch trigger work"})
		return
	}
	digest := sha256.Sum256(body)
	key := hex.EncodeToString(digest[:])
	var prior string
	err = tx.QueryRow(r.Context(), `SELECT job_id FROM git_deliveries WHERE repository_id=$1 AND digest=$2`, repo.ID, key).Scan(&prior)
	if err == nil {
		platform.JSON(w, 200, map[string]string{"status": "duplicate", "jobId": prior})
		return
	}
	if err != pgx.ErrNoRows {
		platform.Error(w, 503, "Delivery storage unavailable")
		return
	}
	// Not for a delivery that was sent again: whoever holds one could make
	// Core read the repository as often as they like.
	if m.Pushed != nil {
		go m.Pushed(context.WithoutCancel(r.Context()), repo.ID)
	}
	var user platform.User
	if tx.QueryRow(r.Context(), `SELECT id,username,role FROM users WHERE id=$1 AND status='active'`, owner).Scan(&user.ID, &user.Username, &user.Role) != nil || user.Role != "admin" {
		platform.Error(w, 403, "Webhook owner is no longer an administrator")
		return
	}
	// A repository converted to Git Stacks deploys those with webhooks on.
	if repo.EnvironmentID == "" && m.Stacks != nil {
		ids, err := m.fanOut(r.Context(), repo, repo.Branch, event.After, user)
		if err != nil {
			platform.Error(w, 409, err.Error())
			return
		}
		if len(ids) > 0 {
			if _, err = tx.Exec(r.Context(), `INSERT INTO git_deliveries(repository_id,digest,job_id) VALUES($1,$2,$3)`, repo.ID, key, ids[0]); err != nil || tx.Commit(r.Context()) != nil {
				platform.Error(w, 503, "Could not record delivery")
				return
			}
			platform.JSON(w, 202, map[string]any{"status": "queued", "jobId": ids[0], "jobIds": ids})
			return
		}
	}
	in, resource, err := m.prepareWith(r.Context(), tx, repo, repo.AutoDeploy)
	if err != nil {
		platform.Error(w, 409, err.Error())
		return
	}
	kind := "git.sync"
	if repo.AutoDeploy {
		kind = "git.deploy"
	}
	job, err := m.Jobs.EnqueueTx(r.Context(), tx, user, kind, resource, repo.Name+" · webhook", in)
	if err != nil {
		jobs.Accepted(w, job, err)
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO git_deliveries(repository_id,digest,job_id) VALUES($1,$2,$3)`, repo.ID, key, job.ID); err != nil {
		platform.Error(w, 503, "Could not record delivery")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 503, "Could not accept delivery")
		return
	}
	jobs.Accepted(w, job, nil)
}
