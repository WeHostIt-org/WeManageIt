package cli

import (
	"context"
	"flag"
	"fmt"
	"net/url"
	"strings"
)

// policies lists backup policies and backs one up now.
func (c *CLI) policies(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("backup-policies", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	detach := fs.Bool("detach", false, "do not wait")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	const help = "usage: wmi backup-policies list | wmi backup-policies run <policy> [--detach]"
	if len(rest) == 0 {
		return usageError(help)
	}
	type policy struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Server  string `json:"server"`
		Enabled bool   `json:"enabled"`
		Sched   string `json:"schedule"`
		LastRun *struct {
			Status string `json:"status"`
		} `json:"lastRun"`
	}
	var list []policy
	if err = c.api(ctx, "GET", "/api/backup-policies", nil, &list); err != nil {
		return err
	}
	switch rest[0] {
	case "list", "ls":
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, p := range list {
			last, sched := "never", p.Sched
			if p.LastRun != nil {
				last = p.LastRun.Status
			}
			if sched == "" {
				sched = "manual"
			}
			if !p.Enabled {
				sched += " (disabled)"
			}
			rows = append(rows, []string{p.Name, p.Server, sched, last, p.ID})
		}
		c.table("POLICY\tSERVER\tSCHEDULE\tLAST RUN\tID", rows)
		return nil
	case "run", "now":
		if len(rest) != 2 {
			return usageError(help)
		}
		p, err := resolve(list, rest[1], "backup policy", func(p policy) (string, string) { return p.ID, p.Name })
		if err != nil {
			return err
		}
		var j job
		if err = c.api(ctx, "POST", "/api/backup-policies/"+p.ID+"/run", nil, &j); err != nil {
			return err
		}
		return c.queued(ctx, j, *detach)
	}
	return usageError(help)
}

// repositories lists backup repositories and their snapshots, checks
// their integrity and restores from them, through a server's agent.
func (c *CLI) repositories(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("repositories", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	detach := fs.Bool("detach", false, "do not wait")
	server := fs.String("server", "", "the server whose agent does the work (name or ID)")
	mode := fs.String("mode", "metadata", "integrity check: metadata, sampled or full")
	sample := fs.Int("sample", 10, "percent of the data a sampled check reads")
	snapshot := fs.String("snapshot", "latest", "snapshot ID to restore, or latest")
	path := fs.String("path", "", "directory of the snapshot to restore (default: all of it)")
	target := fs.String("target", "", "empty or new absolute directory on the server to restore into")
	limit := fs.Int("limit", 20, "snapshots to list")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	const help = "usage: wmi repositories list | snapshots <repository> [--limit N] | verify <repository> --server S [--mode metadata|sampled|full] | restore <repository> --server S --target DIR [--snapshot ID] [--path DIR] | keys <repository> --server S | test-restore <repository> [--snapshot ID] [--server S] [--path P]"
	if len(rest) == 0 {
		return usageError(help)
	}
	type repository struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		Kind         string `json:"kind"`
		Snapshots    int    `json:"snapshots"`
		Enabled      bool   `json:"enabled"`
		VerifyStatus string `json:"verifyStatus"`
	}
	var list []repository
	if err = c.api(ctx, "GET", "/api/backup-repositories", nil, &list); err != nil {
		return err
	}
	if rest[0] == "list" || rest[0] == "ls" {
		if *asJSON {
			return c.printJSON(list)
		}
		rows := [][]string{}
		for _, r := range list {
			status := "enabled"
			if !r.Enabled {
				status = "disabled"
			}
			rows = append(rows, []string{r.Name, r.Kind, fmt.Sprint(r.Snapshots), status, r.ID})
		}
		c.table("REPOSITORY\tKIND\tSNAPSHOTS\tSTATE\tID", rows)
		return nil
	}
	if len(rest) != 2 {
		return usageError(help)
	}
	repo, err := resolve(list, rest[1], "repository", func(r repository) (string, string) { return r.ID, r.Name })
	if err != nil {
		return err
	}
	serverID := func() (string, error) {
		if *server == "" {
			return "", usageError("choose the server whose agent does the work: --server NAME")
		}
		var envs []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}
		if err := c.api(ctx, "GET", "/api/environments", nil, &envs); err != nil {
			return "", err
		}
		e, err := resolve(envs, *server, "server", func(e struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}) (string, string) {
			return e.ID, e.Name
		})
		return e.ID, err
	}
	switch rest[0] {
	case "snapshots":
		var page struct {
			Items []struct {
				Snapshot string   `json:"snapshot"`
				Time     string   `json:"time"`
				Host     string   `json:"host"`
				Paths    []string `json:"paths"`
				Bytes    int64    `json:"bytes"`
			} `json:"items"`
		}
		q := url.Values{"repository": {repo.ID}, "limit": {fmt.Sprint(*limit)}}
		if err = c.api(ctx, "GET", "/api/backup-snapshots?"+q.Encode(), nil, &page); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(page.Items)
		}
		rows := [][]string{}
		for _, s := range page.Items {
			id := s.Snapshot
			if len(id) > 8 {
				id = id[:8]
			}
			rows = append(rows, []string{id, s.Time, s.Host, strings.Join(s.Paths, ", "), sizeText(s.Bytes)})
		}
		c.table("SNAPSHOT\tTIME\tHOST\tPATHS\tSIZE", rows)
		return nil
	case "verify", "check":
		env, err := serverID()
		if err != nil {
			return err
		}
		var j job
		if err = c.api(ctx, "POST", "/api/backup-repositories/"+repo.ID+"/verify", map[string]any{"environmentId": env, "mode": *mode, "sample": *sample}, &j); err != nil {
			return err
		}
		return c.queued(ctx, j, *detach)
	case "test-restore":
		return c.testRestore(ctx, repo.ID, *snapshot, *server, *path, *detach)
	case "restore":
		env, err := serverID()
		if err != nil {
			return err
		}
		if *target == "" {
			return usageError("choose where to restore: --target /absolute/empty/dir")
		}
		body := map[string]any{"environmentId": env, "snapshot": *snapshot, "target": *target}
		if *path != "" {
			body["path"] = *path
		}
		var j job
		if err = c.api(ctx, "POST", "/api/backup-repositories/"+repo.ID+"/restore", body, &j); err != nil {
			return err
		}
		return c.queued(ctx, j, *detach)
	case "keys":
		env, err := serverID()
		if err != nil {
			return err
		}
		var keys struct {
			Versions []struct {
				Version   int    `json:"version"`
				State     string `json:"state"`
				ResticKey string `json:"resticKey"`
			} `json:"versions"`
			Keys []struct {
				ID      string `json:"id"`
				User    string `json:"user"`
				Host    string `json:"host"`
				Current bool   `json:"current"`
			} `json:"keys"`
			Error string `json:"error"`
		}
		if err = c.api(ctx, "GET", "/api/backup-repositories/"+repo.ID+"/keys?environmentId="+url.QueryEscape(env), nil, &keys); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(keys)
		}
		rows := [][]string{}
		for _, k := range keys.Keys {
			use := ""
			if k.Current {
				use = "in use"
			}
			rows = append(rows, []string{k.ID[:min(8, len(k.ID))], k.User + "@" + k.Host, use})
		}
		c.table("KEY\tCREATED BY\tUSE", rows)
		if keys.Error != "" {
			fmt.Fprintln(c.Stderr, "wmi:", keys.Error)
		}
		return nil
	}
	return usageError(help)
}
