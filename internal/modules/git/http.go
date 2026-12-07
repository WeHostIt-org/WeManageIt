package git

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/jackc/pgx/v5"
	"net/http"
	"strings"
	"wemanageit/internal/platform"
)

func (m *Module) Register(private, public *http.ServeMux) {
	m.Jobs.Handle("git.sync", m.execute)
	m.Jobs.Handle("git.deploy", m.execute)
	m.Jobs.Handle("git.refresh", m.execute)
	private.HandleFunc("GET /api/git/accounts", m.accounts)
	private.HandleFunc("POST /api/git/accounts", m.saveAccount)
	private.HandleFunc("PUT /api/git/accounts/{id}", m.saveAccount)
	private.HandleFunc("DELETE /api/git/accounts/{id}", m.deleteAccount)
	private.HandleFunc("GET /api/git/accounts/{id}/usages", m.accountUsages)
	private.HandleFunc("GET /api/git/repositories/{id}/usages", m.repositoryUsages)
	private.HandleFunc("GET /api/git/repositories", m.repositories)
	private.HandleFunc("POST /api/git/repositories", m.saveRepo)
	private.HandleFunc("PUT /api/git/repositories/{id}", m.saveRepo)
	private.HandleFunc("DELETE /api/git/repositories/{id}", m.deleteRepo)
	private.HandleFunc("GET /api/git/repositories/{id}/snapshot", m.snapshot)
	private.HandleFunc("POST /api/git/repositories/{id}/webhook-secret", m.rotateSecret)
	private.HandleFunc("POST /api/git/repositories/{id}/convert", m.convert)
	private.HandleFunc("POST /api/git/repository-moves", m.repositoryMove)
	private.HandleFunc("POST /api/git/repositories/{id}/{action}", m.run)
	private.HandleFunc("POST /api/stacks/{id}/webhook/secret", m.stackSecret)
	private.HandleFunc("GET /api/stacks/{id}/git", m.stackInfo)
	private.HandleFunc("GET /api/stacks/{id}/drift/file", m.stackDriftFile)
	private.HandleFunc("POST /api/stacks/{id}/drift/propose", m.stackDriftPropose)
	public.HandleFunc("POST /hooks/git/{id}", m.webhook)
	public.HandleFunc("POST /hooks/stack/{id}/{action}", m.stackHook)
	m.Jobs.Handle("git.stack-refresh", m.refreshStack)
}
func (m *Module) accounts(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT id,name,address,username,secret FROM git_accounts ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load accounts")
		return
	}
	defer rows.Close()
	out := []Account{}
	for rows.Next() {
		var a Account
		var secret string
		if rows.Scan(&a.ID, &a.Name, &a.Address, &a.Username, &secret) != nil {
			platform.Error(w, 500, "Could not read account")
			return
		}
		raw, err := m.Vault.Open(secret)
		var c Credential
		if err != nil || json.Unmarshal([]byte(raw), &c) != nil {
			platform.Error(w, 500, "Could not decrypt account")
			return
		}
		a.Kind = c.Kind
		a.HasToken = c.Token != "" || c.PrivateKey != "" || c.AdminToken != ""
		a.HasCA = c.CA != ""
		out = append(out, a)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not read accounts")
		return
	}
	platform.JSON(w, 200, out)
}
func (m *Module) saveAccount(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Name     string  `json:"name"`
		Address  string  `json:"address"`
		Username string  `json:"username"`
		Token    *string `json:"token"`
		CA       *string `json:"ca"`
		// Kind and the provider fields: see Credential.
		Kind           string  `json:"kind"`
		API            string  `json:"api"`
		AppID          string  `json:"appId"`
		InstallationID string  `json:"installationId"`
		PrivateKey     *string `json:"privateKey"`
		ProjectID      string  `json:"projectId"`
		AdminToken     *string `json:"adminToken"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	address, err := httpsAddress(in.Address)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if strings.TrimSpace(in.Name) == "" || len(in.Name) > 80 {
		platform.Error(w, 400, "Use an account name up to 80 characters")
		return
	}
	tx, err := m.DB.Begin(r.Context())
	if err != nil {
		platform.Error(w, 500, "Could not save account")
		return
	}
	defer tx.Rollback(r.Context())
	id := r.PathValue("id")
	c := Credential{Username: in.Username}
	if id != "" {
		var encrypted, oldAddress string
		if tx.QueryRow(r.Context(), `SELECT secret,address FROM git_accounts WHERE id=$1 FOR UPDATE`, id).Scan(&encrypted, &oldAddress) != nil {
			platform.Error(w, 404, "Account not found")
			return
		}
		raw, err := m.Vault.Open(encrypted)
		if err != nil || json.Unmarshal([]byte(raw), &c) != nil {
			platform.Error(w, 500, "Could not decrypt account")
			return
		}
		if oldAddress != strings.TrimRight(address.String(), "/") {
			platform.Error(w, 400, "Account address is immutable; create another account for a different address")
			return
		}
	}
	c.Username = in.Username
	if in.Token != nil {
		c.Token = *in.Token
	}
	if in.CA != nil {
		c.CA = *in.CA
	}
	if c.Kind != in.Kind || c.ProjectID != in.ProjectID {
		// A different provider or project starts without a managed token.
		c.Token, c.TokenID, c.ExpiresAt = "", "", ""
	}
	c.Kind, c.API, c.AppID, c.InstallationID, c.ProjectID = in.Kind, in.API, in.AppID, in.InstallationID, in.ProjectID
	if in.PrivateKey != nil {
		c.PrivateKey = *in.PrivateKey
	}
	if in.AdminToken != nil {
		c.AdminToken = *in.AdminToken
	}
	tokenCache.Lock()
	delete(tokenCache.m, id)
	tokenCache.Unlock()
	if err = validateCredential(c); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	raw, _ := json.Marshal(c)
	if id == "" {
		id = platform.ID()
		_, err = tx.Exec(r.Context(), `INSERT INTO git_accounts(id,name,address,username,secret) VALUES($1,$2,$3,$4,$5)`, id, in.Name, strings.TrimRight(address.String(), "/"), in.Username, m.Vault.Seal(string(raw)))
	} else {
		_, err = tx.Exec(r.Context(), `UPDATE git_accounts SET name=$2,username=$3,secret=$4 WHERE id=$1`, id, in.Name, in.Username, m.Vault.Seal(string(raw)))
	}
	if err != nil {
		platform.Error(w, 409, "Account name must be unique")
		return
	}
	if _, err = tx.Exec(r.Context(), `INSERT INTO audit(actor,action,resource,outcome) VALUES($1,'git.account.save',$2,'success')`, platform.CurrentUser(r).Username, id); err != nil {
		platform.Error(w, 500, "Could not audit account")
		return
	}
	if tx.Commit(r.Context()) != nil {
		platform.Error(w, 500, "Could not save account")
		return
	}
	platform.JSON(w, 200, map[string]string{"id": id})
}
func (m *Module) deleteAccount(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM git_accounts WHERE id=$1`, r.PathValue("id"))
	if pg, ok := foreignKeyViolation(err); ok {
		u, err := m.AccountUsages(r.Context(), r.PathValue("id"), platform.Reaching(r, "read"))
		if err != nil {
			platform.Error(w, 409, "Account is still used by repositories")
			return
		}
		blockedError(w, "Account", u, pg)
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not delete account")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Account not found")
		return
	}
	platform.Audit(m.DB, r, "git.account.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
func scanRepo(row pgx.Row) (Repo, error) {
	var v Repo
	err := row.Scan(&v.ID, &v.Name, &v.URL, &v.Provider, &v.AccountID, &v.Branch, &v.Commit, &v.ComposePath, &v.EnvironmentID, &v.Project, &v.Webhook, &v.AutoDeploy, &v.Version, &v.LastCommit, &v.SyncedAt, &v.RepositoryFiles)
	return v, err
}
func (m *Module) getRepo(ctx context.Context, id string) (Repo, error) {
	return scanRepo(m.DB.QueryRow(ctx, `SELECT `+repoColumns+` FROM git_repositories WHERE id=$1`, id))
}
func (m *Module) repositories(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	rows, err := m.DB.Query(r.Context(), `SELECT `+repoColumns+` FROM git_repositories ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load repositories")
		return
	}
	defer rows.Close()
	out := []Repo{}
	for rows.Next() {
		v, err := scanRepo(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read repository")
			return
		}
		v.Remote = NormalizeRemote(v.URL)
		out = append(out, v)
	}
	if rows.Err() != nil {
		platform.Error(w, 500, "Could not read repositories")
		return
	}
	platform.JSON(w, 200, out)
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func (m *Module) credential(ctx context.Context, r Repo) (Credential, error) {
	return m.credentialWith(ctx, m.DB, r)
}
func (m *Module) credentialWith(ctx context.Context, q querier, r Repo) (Credential, error) {
	if r.AccountID == "" {
		return Credential{}, nil
	}
	var address, secret string
	if q.QueryRow(ctx, `SELECT address,secret FROM git_accounts WHERE id=$1`, r.AccountID).Scan(&address, &secret) != nil {
		return Credential{}, errors.New("Account unavailable")
	}
	repo, err := httpsAddress(r.URL)
	if err != nil {
		return Credential{}, err
	}
	base, err := httpsAddress(address)
	if err != nil {
		return Credential{}, err
	}
	if repo.Host != base.Host || !(strings.HasPrefix(repo.Path, strings.TrimRight(base.Path, "/")+"/")) {
		return Credential{}, errors.New("Repository URL must be inside the selected account address")
	}
	raw, err := m.Vault.Open(secret)
	if err != nil {
		return Credential{}, errors.New("Could not decrypt account")
	}
	var c Credential
	if json.Unmarshal([]byte(raw), &c) != nil {
		return c, errors.New("Invalid saved account")
	}
	return m.resolve(ctx, r.AccountID, address, c)
}
func (m *Module) saveRepo(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Repo
	if !platform.Decode(w, r, &in) {
		return
	}
	in, err := Normalize(in)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	if _, err := m.credential(r.Context(), in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	var kind, endpoint string
	if in.EnvironmentID != "" && m.DB.QueryRow(r.Context(), `SELECT kind,endpoint FROM environments WHERE id::text=$1`, in.EnvironmentID).Scan(&kind, &endpoint) == nil {
		if kind == "kubernetes" {
			platform.Error(w, 400, "Compose deployments need a Docker environment, not a Kubernetes cluster")
			return
		}
		if in.RepositoryFiles && !strings.HasPrefix(endpoint, "agent://") && !strings.HasPrefix(endpoint, "unix://") {
			platform.Error(w, 400, "Repository files need a server running the agent, or Core's local engine socket; a remote Docker connection cannot hold them")
			return
		}
	}
	id := r.PathValue("id")
	insert := id == ""
	if !insert && m.repoLocked(w, r, id) {
		return
	}
	if insert {
		id = platform.ID()
	}
	count, err := writeRepo(r.Context(), m.DB, id, in, platform.CurrentUser(r).ID, insert)
	if err != nil || count == 0 {
		platform.Error(w, 409, "Could not save repository. Check unique name, account/environment and refresh stale edits")
		return
	}
	platform.Audit(m.DB, r, "git.repository.save", id, "success")
	platform.JSON(w, 200, map[string]string{"id": id})
}

// repoLocked applies the Git-only guard to a saved repository by ID.
func (m *Module) repoLocked(w http.ResponseWriter, r *http.Request, id string) bool {
	var name string
	if m.Guard == nil || m.DB.QueryRow(r.Context(), `SELECT name FROM git_repositories WHERE id::text=$1`, id).Scan(&name) != nil {
		return false
	}
	return platform.Locked(w, r, m.Guard, [2]string{"repository", name})
}

func (m *Module) deleteRepo(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	if m.repoLocked(w, r, r.PathValue("id")) {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM git_repositories WHERE id=$1`, r.PathValue("id"))
	if pg, ok := foreignKeyViolation(err); ok {
		u, err := m.RepositoryUsages(r.Context(), r.PathValue("id"), platform.Reaching(r, "read"))
		if err != nil {
			platform.Error(w, 409, "Repository is still used by other items")
			return
		}
		blockedError(w, "Repository", u, pg)
		return
	}
	if err != nil {
		platform.Error(w, 500, "Could not delete repository")
		return
	}
	if tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Repository not found")
		return
	}
	platform.Audit(m.DB, r, "git.repository.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}
func (m *Module) snapshot(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var encrypted, sha string
	if m.DB.QueryRow(r.Context(), `SELECT snapshot,last_commit FROM git_repositories WHERE id=$1`, r.PathValue("id")).Scan(&encrypted, &sha) != nil {
		platform.Error(w, 404, "Repository not found")
		return
	}
	content := ""
	var err error
	if encrypted != "" {
		content, err = m.Vault.Open(encrypted)
	}
	if err != nil {
		platform.Error(w, 500, "Could not decrypt snapshot")
		return
	}
	platform.Audit(m.DB, r, "git.snapshot.read", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]string{"commit": sha, "content": content})
}
