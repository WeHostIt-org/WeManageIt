package cli

import (
	"context"
	"errors"
	"flag"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// secrets reads Secrets Management: metadata, what uses each secret and
// past rotations. No answer holds a value. Revealing and rotating need a
// recent sign-in in a browser, so they are on the Secrets page only.
func (c *CLI) secrets(ctx context.Context, args []string) error {
	usage := errors.New("usage: wmi secrets list [--finding KIND|any] [--json] | usage [NAME] [--server ID] [--json] | rotations [NAME] [--json] | access [NAME] [--json] | exposures [--json] | commits [--json] | files [--json] | deliveries [FOLDER] [--json]")
	if len(args) == 0 {
		return usage
	}
	fs := flag.NewFlagSet("secrets", flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	asJSON := fs.Bool("json", false, "print JSON")
	finding := fs.String("finding", "", "list: only secrets with this finding, or any")
	server := fs.String("server", "", "usage: only this Server's ID")
	rest, err := parse(fs, args[1:])
	if err != nil {
		return err
	}
	if len(rest) > 1 || len(rest) == 1 && (args[0] == "list" || args[0] == "exposures" || args[0] == "commits" || args[0] == "files") {
		return usage
	}
	name := ""
	if len(rest) == 1 {
		name = rest[0]
	}
	when := func(t *time.Time) string {
		if t == nil {
			return "-"
		}
		return t.Local().Format("2006-01-02 15:04")
	}
	switch args[0] {
	case "list":
		type entry struct {
			ID          string     `json:"id"`
			Name        string     `json:"name"`
			SourceLabel string     `json:"sourceLabel"`
			Owner       string     `json:"owner"`
			Uses        int        `json:"uses"`
			Tracked     bool       `json:"tracked"`
			ChangedAt   *time.Time `json:"changedAt"`
			ExpiresAt   *time.Time `json:"expiresAt"`
			Findings    []struct {
				Kind string `json:"kind"`
				Text string `json:"text"`
			} `json:"findings"`
		}
		var v struct {
			Items []entry `json:"items"`
		}
		if err = c.api(ctx, "GET", "/api/secrets", nil, &v); err != nil {
			return err
		}
		list, rows := []entry{}, [][]string{}
		for _, s := range v.Items {
			texts, match := []string{}, *finding == "" || *finding == "any" && len(s.Findings) > 0
			for _, f := range s.Findings {
				texts = append(texts, f.Text)
				match = match || f.Kind == *finding
			}
			if !match {
				continue
			}
			uses := strconv.Itoa(s.Uses)
			if s.Uses == 0 && !s.Tracked {
				uses = "not tracked"
			}
			list = append(list, s)
			rows = append(rows, []string{s.Name, s.SourceLabel, dash(s.Owner), uses, when(s.ChangedAt), when(s.ExpiresAt), dash(strings.Join(texts, "; "))})
		}
		if *asJSON {
			return c.printJSON(list)
		}
		c.table("NAME\tKEPT IN\tOWNER\tUSES\tCHANGED\tEXPIRES\tFINDINGS", rows)
		return nil
	case "usage":
		type edge struct {
			SecretID   string `json:"secretId"`
			SecretName string `json:"secretName"`
			Usage      struct {
				Kind     string `json:"kind"`
				Name     string `json:"name"`
				Server   string `json:"server"`
				Redeploy bool   `json:"redeploy"`
			} `json:"usage"`
		}
		var all []edge
		path := "/api/secrets/usages"
		if *server != "" {
			path += "?server=" + url.QueryEscape(*server)
		}
		if err = c.api(ctx, "GET", path, nil, &all); err != nil {
			return err
		}
		list, rows := []edge{}, [][]string{}
		for _, e := range all {
			if name != "" && e.SecretName != name {
				continue
			}
			next := "next run"
			if e.Usage.Redeploy {
				next = "redeploy"
			}
			list = append(list, e)
			rows = append(rows, []string{e.SecretName, e.Usage.Name, strings.ReplaceAll(e.Usage.Kind, "_", " "), dash(e.Usage.Server), next})
		}
		if *asJSON {
			return c.printJSON(list)
		}
		c.table("SECRET\tUSED BY\tKIND\tSERVER\tGETS A NEW VALUE", rows)
		return nil
	case "exposures":
		var v struct {
			Items []struct {
				SecretName string    `json:"secretName"`
				Kind       string    `json:"kind"`
				Place      string    `json:"place"`
				Detail     string    `json:"detail"`
				Bound      bool      `json:"bound"`
				FirstSeen  time.Time `json:"firstSeen"`
			} `json:"items"`
		}
		if err = c.api(ctx, "GET", "/api/secret-exposures", nil, &v); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(v.Items)
		}
		rows := [][]string{}
		for _, x := range v.Items {
			what := "written there"
			if x.Bound {
				what = "docker inspect shows it"
			}
			rows = append(rows, []string{x.SecretName, x.Kind, x.Place, x.Detail, what, when(&x.FirstSeen)})
		}
		c.table("SECRET\tFOUND IN\tPLACE\tWHERE\tWHY\tSINCE", rows)
		return nil
	case "commits":
		var v struct {
			Enabled bool `json:"enabled"`
			Items   []struct {
				Repository string    `json:"repository"`
				Path       string    `json:"path"`
				Line       int       `json:"line"`
				KindLabel  string    `json:"kindLabel"`
				Commit     string    `json:"commit"`
				Status     string    `json:"status"`
				FoundAt    time.Time `json:"foundAt"`
			} `json:"items"`
		}
		if err = c.api(ctx, "GET", "/api/secret-commits", nil, &v); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(v.Items)
		}
		rows := [][]string{}
		for _, x := range v.Items {
			rows = append(rows, []string{x.Repository, x.Path + ":" + strconv.Itoa(x.Line), x.KindLabel, x.Commit[:min(12, len(x.Commit))], strings.ReplaceAll(x.Status, "_", " "), when(&x.FoundAt)})
		}
		c.table("REPOSITORY\tPLACE\tLOOKS LIKE\tCOMMIT\tSTATUS\tFOUND", rows)
		return nil
	case "files":
		var v []struct {
			Path        string     `json:"path"`
			Version     int        `json:"version"`
			Files       int        `json:"files"`
			Assignments int        `json:"assignments"`
			UpdatedAt   time.Time  `json:"updatedAt"`
			UpdatedBy   string     `json:"updatedBy"`
			ArchivedAt  *time.Time `json:"archivedAt"`
		}
		if err = c.api(ctx, "GET", "/api/config-trees", nil, &v); err != nil {
			return err
		}
		if *asJSON {
			return c.printJSON(v)
		}
		rows := [][]string{}
		for _, t := range v {
			rows = append(rows, []string{t.Path, strconv.Itoa(t.Version), strconv.Itoa(t.Files), strconv.Itoa(t.Assignments), when(&t.UpdatedAt), t.UpdatedBy, when(t.ArchivedAt)})
		}
		c.table("TREE\tVERSION\tFILES\tASSIGNED\tCHANGED\tBY\tARCHIVED", rows)
		return nil
	case "deliveries":
		type delivery struct {
			Server      string     `json:"server"`
			State       string     `json:"state"`
			Versions    string     `json:"versions"`
			Message     string     `json:"message"`
			DeliveredAt *time.Time `json:"deliveredAt"`
			DriftAt     *time.Time `json:"driftAt"`
		}
		type assignment struct {
			Folder     string     `json:"folder"`
			TreePath   string     `json:"treePath"`
			EndedAt    *time.Time `json:"endedAt"`
			Deliveries []delivery `json:"deliveries"`
		}
		var v []assignment
		if err = c.api(ctx, "GET", "/api/config-assignments", nil, &v); err != nil {
			return err
		}
		list, rows := []assignment{}, [][]string{}
		for _, a := range v {
			if a.EndedAt != nil || name != "" && a.Folder != name {
				continue
			}
			list = append(list, a)
			for _, d := range a.Deliveries {
				rows = append(rows, []string{a.Folder, a.TreePath, dash(d.Server), d.State, dash(d.Versions), when(d.DeliveredAt), when(d.DriftAt), dash(d.Message)})
			}
		}
		if *asJSON {
			return c.printJSON(list)
		}
		c.table("FOLDER\tTREE\tSERVER\tSTATE\tVERSIONS\tDELIVERED\tLAST CHANGED THERE\tMESSAGE", rows)
		return nil
	case "access":
		type access struct {
			ID            string     `json:"id"`
			SecretName    string     `json:"secretName"`
			PrincipalKind string     `json:"principalKind"`
			PrincipalName string     `json:"principalName"`
			Rights        []string   `json:"rights"`
			AppliesKind   string     `json:"appliesKind"`
			AppliesName   string     `json:"appliesName"`
			State         string     `json:"state"`
			ExpiresAt     *time.Time `json:"expiresAt"`
		}
		var all []access
		if err = c.api(ctx, "GET", "/api/secret-access", nil, &all); err != nil {
			return err
		}
		list, rows := []access{}, [][]string{}
		for _, a := range all {
			if name != "" && a.SecretName != name {
				continue
			}
			where := "anywhere"
			if a.AppliesKind != "any" {
				where = strings.ReplaceAll(a.AppliesKind, "_", " ") + " " + a.AppliesName
			}
			list = append(list, a)
			rows = append(rows, []string{a.SecretName, a.PrincipalName + " (" + a.PrincipalKind + ")", strings.Join(a.Rights, ", "), where, a.State, when(a.ExpiresAt)})
		}
		if *asJSON {
			return c.printJSON(list)
		}
		c.table("SECRET\tWHO\tMAY\tWHERE\tSTATE\tUNTIL", rows)
		return nil
	case "rotations":
		type run struct {
			ID          string     `json:"id"`
			SecretName  string     `json:"secretName"`
			Trigger     string     `json:"trigger"`
			State       string     `json:"state"`
			RequestedBy string     `json:"requestedBy"`
			Message     string     `json:"message"`
			CreatedAt   *time.Time `json:"createdAt"`
		}
		var all []run
		if err = c.api(ctx, "GET", "/api/secret-rotations", nil, &all); err != nil {
			return err
		}
		list, rows := []run{}, [][]string{}
		for _, r := range all {
			if name != "" && r.SecretName != name {
				continue
			}
			list = append(list, r)
			rows = append(rows, []string{when(r.CreatedAt), r.SecretName, r.Trigger, dash(r.RequestedBy), strings.ReplaceAll(r.State, "_", " "), dash(oneLine(r.Message, 100))})
		}
		if *asJSON {
			return c.printJSON(list)
		}
		c.table("STARTED\tSECRET\tWHY\tBY\tSTATE\tMESSAGE", rows)
		return nil
	}
	return usage
}
