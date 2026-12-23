package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// This file holds what pipelines need besides the everyday commands: the
// exchange of a CI job's own token for a short-lived key, a restore test
// of the newest snapshot, and an entry on the Change Calendar.

const ciTokenUsage = "usage: wmi ci-token [--minutes N]   (the job's OIDC token is read from WMI_ID_TOKEN, the server from WMI_URL)"

// ciToken trades WMI_ID_TOKEN for a key and prints the key only, so a job
// can keep it in a variable without it reaching the log.
func (c *CLI) ciToken(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("ci-token", flag.ContinueOnError)
	minutes := fs.Int("minutes", 0, "how long the key lasts, 1 to 60 (the issuer's time by default)")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	token := strings.TrimSpace(c.Getenv("WMI_ID_TOKEN"))
	base := strings.TrimRight(strings.TrimSpace(c.Getenv("WMI_URL")), "/")
	if len(rest) != 0 || token == "" || *minutes < 0 || *minutes > 60 {
		return usageError(ciTokenUsage)
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || u.Scheme != "https" && u.Scheme != "http" {
		return usageError("set WMI_URL to the server's address, such as https://wmi.example.com")
	}
	if host := u.Hostname(); u.Scheme == "http" && host != "localhost" && host != "127.0.0.1" && host != "::1" {
		return errors.New("a CI token is only sent over https")
	}
	client, err := c.client()
	if err != nil {
		return err
	}
	in := map[string]any{"token": token}
	if *minutes > 0 {
		in["minutes"] = *minutes
	}
	body, _ := json.Marshal(in)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/auth/federation/token", strings.NewReader(string(body)))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-WMI-Request", "1")
	// The token goes to this address only, never on to another.
	direct := *client
	direct.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	res, err := direct.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	var out struct {
		Key, Role, ServiceAccount, Error string
		ExpiresAt                        time.Time
	}
	_ = json.Unmarshal(raw, &out)
	if res.StatusCode/100 != 2 || out.Key == "" {
		if out.Error == "" {
			out.Error = "the server answered " + res.Status
		}
		return errors.New("the token was not exchanged: " + out.Error)
	}
	fmt.Fprintf(c.Stderr, "Signed in as %s (%s) until %s.\n", out.ServiceAccount, out.Role, out.ExpiresAt.UTC().Format(time.RFC3339))
	fmt.Fprintln(c.Stdout, out.Key)
	return nil
}

const announceUsage = "usage: wmi changes announce TITLE [--minutes N] [--description TEXT] [--stack NAME]... [--server NAME]... [--tag TAG]..."

// words is a flag that may be given several times.
type words []string

func (w *words) String() string { return strings.Join(*w, ",") }
func (w *words) Set(s string) error {
	if s = strings.TrimSpace(s); s != "" {
		*w = append(*w, s)
	}
	return nil
}

type namedObject struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// named finds the IDs of objects given by name or ID.
func (c *CLI) named(ctx context.Context, path, kind string, names []string) ([]string, error) {
	out := []string{}
	if len(names) == 0 {
		return out, nil
	}
	var list []namedObject
	if err := c.api(ctx, "GET", path, nil, &list); err != nil {
		return nil, err
	}
	for _, n := range names {
		x, err := resolve(list, n, kind, func(o namedObject) (string, string) { return o.ID, o.Name })
		if err != nil {
			return nil, err
		}
		out = append(out, x.ID)
	}
	return out, nil
}

// announce puts a window that only warns on the Change Calendar: people
// see what is under way, and nothing is held.
func (c *CLI) announce(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("changes announce", flag.ContinueOnError)
	minutes := fs.Int("minutes", 30, "how long it lasts from now, 1 to 1440")
	description := fs.String("description", "", "what is changing and where to look")
	asJSON := fs.Bool("json", false, "print JSON")
	var stacks, servers, tags words
	fs.Var(&stacks, "stack", "a stack it touches, by name or ID")
	fs.Var(&servers, "server", "a server it touches, by name or ID")
	fs.Var(&tags, "tag", "a server tag it touches")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 || strings.TrimSpace(rest[0]) == "" || *minutes < 1 || *minutes > 1440 || len(stacks)+len(servers)+len(tags) == 0 {
		return usageError(announceUsage)
	}
	stackIDs, err := c.named(ctx, "/api/stacks", "stack", stacks)
	if err != nil {
		return err
	}
	serverIDs, err := c.named(ctx, "/api/environments", "server", servers)
	if err != nil {
		return err
	}
	from := time.Now().UTC().Truncate(time.Second)
	var out struct {
		ID string `json:"id"`
	}
	if err = c.api(ctx, "POST", "/api/changes/freezes", map[string]any{
		"title": rest[0], "description": *description, "mode": "warn", "enabled": true,
		"schedule": map[string]any{"strategy": "single", "active": true, "timezone": "UTC", "starts": from, "ends": from.Add(time.Duration(*minutes) * time.Minute)},
		"scope":    map[string]any{"everything": false, "stacks": stackIDs, "servers": serverIDs, "tags": []string(tags), "environments": []string{}},
	}, &out); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(out)
	}
	fmt.Fprintf(c.Stdout, "%s\n", out.ID)
	return nil
}

// testRestore restores a snapshot into a temporary directory, checks every
// file and removes it. Without a snapshot it takes the repository's newest.
func (c *CLI) testRestore(ctx context.Context, repository, snapshot, server, path string, detach bool) error {
	q := url.Values{"repository": {repository}, "limit": {"200"}}
	var page struct {
		Items []struct {
			ID       string `json:"id"`
			Snapshot string `json:"snapshot"`
		} `json:"items"`
	}
	if err := c.api(ctx, "GET", "/api/backup-snapshots?"+q.Encode(), nil, &page); err != nil {
		return err
	}
	id := ""
	for _, s := range page.Items {
		if snapshot == "" || snapshot == "latest" || s.ID == snapshot || len(snapshot) >= 8 && strings.HasPrefix(s.Snapshot, snapshot) {
			id = s.ID
			break
		}
	}
	if id == "" {
		return errors.New("the repository has no such snapshot in its newest 200")
	}
	body := map[string]any{}
	if server != "" {
		ids, err := c.named(ctx, "/api/environments", "server", []string{server})
		if err != nil {
			return err
		}
		body["environmentId"] = ids[0]
	}
	if path != "" {
		body["paths"] = []string{path}
	}
	var j job
	if err := c.api(ctx, "POST", "/api/backup-snapshots/"+url.PathEscape(id)+"/restore-test", body, &j); err != nil {
		return err
	}
	return c.queued(ctx, j, detach)
}
