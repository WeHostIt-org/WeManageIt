package git

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Forge is a Git account seen as the API of its server, for what is not
// about one saved repository (docs/CI-PIPELINES.md).
type Forge struct {
	AccountID string
	Name      string
	// Provider is gitlab, github or gitea (Forgejo answers as Gitea does).
	Provider string
	// Host is the server's name, to show.
	Host string
	// App says that the account is a GitHub App's installation.
	App bool

	base   string
	header map[string]string
	c      Credential
}

// forgeKinds remembers which software a server runs, by its address.
var forgeKinds = struct {
	sync.Mutex
	m map[string]string
}{m: map[string]string{}}

// ErrNoAPI means that an account has no token, or a server without a known
// API.
var ErrNoAPI = errors.New("The account has no token, or its server is not GitLab, GitHub, Gitea or Forgejo")

// ForgeAccount names an account whose API can be opened.
type ForgeAccount struct{ ID, Name, Host string }

// ForgeAccounts lists the Git accounts, without opening their credentials.
func (m *Module) ForgeAccounts(ctx context.Context) ([]ForgeAccount, error) {
	rows, err := m.DB.Query(ctx, `SELECT id,name,address FROM git_accounts ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ForgeAccount{}
	for rows.Next() {
		var a ForgeAccount
		if err = rows.Scan(&a.ID, &a.Name, &a.Host); err != nil {
			return nil, err
		}
		if u, err := url.Parse(a.Host); err == nil {
			a.Host = u.Host
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// Forge opens an account's API.
func (m *Module) Forge(ctx context.Context, accountID string) (Forge, error) {
	f := Forge{AccountID: accountID}
	var address, secret string
	var providers []string
	if err := m.DB.QueryRow(ctx, `SELECT name,address,secret,ARRAY(SELECT DISTINCT provider FROM git_repositories WHERE account_id=a.id) FROM git_accounts a WHERE id::text=$1`, accountID).
		Scan(&f.Name, &address, &secret, &providers); err != nil {
		return f, errors.New("Account unavailable")
	}
	raw, err := m.Vault.Open(secret)
	if err != nil || json.Unmarshal([]byte(raw), &f.c) != nil {
		return f, errors.New("Could not decrypt account")
	}
	saved := f.c
	if f.c, err = m.resolve(ctx, accountID, address, f.c); err != nil {
		return f, err
	}
	// A minted token leaves the configured API address behind.
	f.c.API, f.App = saved.API, saved.Kind == KindGitHubApp
	if f.c.Token == "" {
		return f, ErrNoAPI
	}
	u, err := httpsAddress(address)
	if err != nil {
		return f, err
	}
	f.Host = u.Host
	f.Provider = forgeProvider(ctx, saved, u, providers)
	set := strings.TrimRight(saved.API, "/")
	switch f.Provider {
	case "gitlab":
		if set == "" {
			set = "https://" + u.Host + "/api/v4"
		}
		f.header = map[string]string{"PRIVATE-TOKEN": f.c.Token}
	case "github":
		set = githubAPI(saved, address)
		f.header = map[string]string{"Authorization": "Bearer " + f.c.Token, "Accept": "application/vnd.github+json"}
	case "gitea":
		if set == "" {
			set = "https://" + u.Host + "/api/v1"
		}
		f.header = map[string]string{"Authorization": "token " + f.c.Token}
	default:
		return f, ErrNoAPI
	}
	f.base = set
	return f, nil
}

// forgeProvider is which software an account's server runs: what the
// account or its repositories say, or what the server answers.
func forgeProvider(ctx context.Context, c Credential, u *url.URL, providers []string) string {
	switch {
	case c.Kind == KindGitHubApp || u.Host == "github.com":
		return "github"
	case c.Kind == KindGitLab || u.Host == "gitlab.com":
		return "gitlab"
	}
	for _, p := range providers {
		switch p {
		case "gitlab", "github":
			return p
		case "gitea", "forgejo":
			return "gitea"
		}
	}
	forgeKinds.Lock()
	kind, ok := forgeKinds.m[u.Host]
	forgeKinds.Unlock()
	if ok {
		return kind
	}
	// Asked without the token: only the path that exists says anything.
	for _, p := range [][2]string{{"gitlab", "/api/v4/version"}, {"gitea", "/api/v1/version"}, {"github", "/api/v3/meta"}} {
		var status *StatusError
		var v map[string]any
		err := apiCall(ctx, Credential{CA: c.CA}, "GET", "https://"+u.Host+p[1], nil, nil, &v)
		if err == nil && len(v) > 0 || errors.As(err, &status) && status.Status == http.StatusUnauthorized {
			forgeKinds.Lock()
			forgeKinds.m[u.Host] = p[0]
			forgeKinds.Unlock()
			return p[0]
		}
	}
	return ""
}

// Call calls path, below the API's address, and reads JSON into out.
func (f Forge) Call(ctx context.Context, method, path string, body, out any) error {
	return apiCall(ctx, f.c, method, f.base+path, f.header, body, out)
}

// maxLog bounds how much of a log is read to find its end.
const maxLog = 64 << 20

// Tail reads the last most bytes of a text, and whether there was more. A
// server may send the reader on to its storage: that request goes without
// the account's token.
func (f Forge) Tail(ctx context.Context, path string, most int) (string, bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	client := apiClient(f.c)
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	get := func(address string, header map[string]string) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, "GET", address, nil)
		if err != nil {
			return nil, err
		}
		for k, v := range header {
			req.Header.Set(k, v)
		}
		return client.Do(req)
	}
	res, err := get(f.base+path, f.header)
	if err != nil {
		return "", false, err
	}
	defer func() { res.Body.Close() }()
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		to, err := res.Location()
		if err != nil || to.Scheme != "https" || to.User != nil {
			return "", false, errors.New("The server sent the log's reader to an address that is not allowed")
		}
		res.Body.Close()
		if res, err = get(to.String(), nil); err != nil {
			// The address holds a signature, so it is not repeated.
			res = &http.Response{Body: http.NoBody}
			return "", false, errors.New("Could not read the log from the server's storage")
		}
	}
	if res.StatusCode != http.StatusOK {
		return "", false, &StatusError{f.Host, res.StatusCode}
	}
	var tail []byte
	cut, buf, read := false, make([]byte, 64<<10), 0
	for {
		n, err := res.Body.Read(buf)
		read += n
		tail = append(tail, buf[:n]...)
		if len(tail) > 2*most {
			tail, cut = append([]byte(nil), tail[len(tail)-most:]...), true
		}
		if errors.Is(err, io.EOF) || read > maxLog {
			break
		}
		if err != nil {
			return "", false, err
		}
	}
	if len(tail) > most {
		tail, cut = tail[len(tail)-most:], true
	}
	return string(tail), cut, nil
}
