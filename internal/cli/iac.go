package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// iac lists infrastructure-as-code projects, runs and runner images,
// starts plans and shows runs, state and outputs (docs/IAC.md). Applies
// are asked for and approved in the web app, after signing in again.
func (c *CLI) iac(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usageError(iacUsage)
	}
	switch args[0] {
	case "projects":
		return c.iacProjects(ctx, args[1:])
	case "runs":
		return c.iacRuns(ctx, args[1:])
	case "run":
		return c.iacRun(ctx, args[1:])
	case "plan":
		return c.iacPlan(ctx, args[1:])
	case "cancel":
		if len(args) != 2 {
			return usageError("usage: wmi iac cancel <run>")
		}
		if err := c.api(ctx, "POST", "/api/iac/runs/"+url.PathEscape(args[1])+"/cancel", nil, nil); err != nil {
			return err
		}
		fmt.Fprintln(c.Stdout, "Run stopped")
		return nil
	case "images":
		return c.iacImages(ctx, args[1:])
	case "review":
		return c.iacReview(ctx, args[1:])
	case "networks":
		return c.iacNetworks(ctx, args[1:])
	case "state":
		return c.iacState(ctx, args[1:])
	case "outputs":
		return c.iacOutputs(ctx, args[1:])
	case "drift":
		return c.iacDrift(ctx, args[1:])
	case "policies":
		return c.iacPolicies(ctx, args[1:])
	case "policy-results":
		return c.iacPolicyResults(ctx, args[1:])
	case "resources":
		return c.iacResources(ctx, args[1:])
	case "unmanaged":
		return c.iacUnmanaged(ctx, args[1:])
	}
	return usageError(iacUsage)
}

const iacUsage = `usage: wmi iac projects|runs|run|plan|cancel|images|review|networks|state|outputs|drift|policies|policy-results|resources|unmanaged
  projects [--json]                     Projects you may see, with their environments
  runs [--project ID] [--json]          Plan and apply runs, newest first
  run <run> [--json]                    A run's output and resource changes
  plan <environment> [--commit SHA] [--wait]
                                        Start a plan (never applies)
  cancel <run>                          Stop a run, or cancel an apply waiting for approval
  images [--json]                       Runner images and their licences
  review <run> [--json]                 What a merge request plan's commit changes
                                        (approve it in the web app, after signing in again)
  networks [--json]                     Networks administrators allowed for plans
  state <environment> [--json]          Built-in state versions and the lock
  outputs <environment> [--json]        Outputs of the newest apply (sensitive ones without a value)
  drift [--state S] [--json]            Drift reports: current (default), open, accepted, resolved or all
  policies [--json]                     Administrators' policies and their waivers
  policy-results <run> [--json]         A plan's policy verdicts
  resources [--environment ID] [--project ID] [--cloud P] [--json]
                                        Resources IaC manages, from built-in state
  unmanaged [--json]                    Cloud servers no IaC environment manages
Applies are asked for and approved in the web app, after signing in again.`

type iacRun struct {
	ID          string `json:"id"`
	Kind        string `json:"kind"`
	Project     string `json:"project"`
	Environment string `json:"environment"`
	Trigger     string `json:"trigger"`
	Commit      string `json:"commit"`
	Untrusted   bool   `json:"untrusted"`
	Tool        string `json:"tool"`
	State       string `json:"state"`
	Summary     struct {
		Add, Change, Destroy, Import int
	} `json:"summary"`
	Error     string    `json:"error"`
	CreatedAt time.Time `json:"createdAt"`
}

func (r iacRun) plan() string {
	if r.State != "planned" && r.State != "no_changes" && r.State != "applied" && r.State != "waiting" && r.State != "queued" {
		return r.Error
	}
	if r.Tool == "ansible" {
		return fmt.Sprintf("%d changes expected", r.Summary.Change)
	}
	s := fmt.Sprintf("+%d ~%d -%d", r.Summary.Add, r.Summary.Change, r.Summary.Destroy)
	if r.Summary.Import > 0 {
		s += fmt.Sprintf(" import %d", r.Summary.Import)
	}
	return s
}

func shortCommit(commit string) string {
	if len(commit) > 12 {
		return commit[:12]
	}
	return commit
}

func (c *CLI) iacProjects(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iac projects", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	var list []struct {
		ID           string `json:"id"`
		Name         string `json:"name"`
		Repository   string `json:"repository"`
		Branch       string `json:"branch"`
		Path         string `json:"path"`
		Environments []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"environments"`
		LastRun *iacRun `json:"lastRun"`
	}
	if err := c.api(ctx, "GET", "/api/iac/projects", nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, p := range list {
		envs := []string{}
		for _, e := range p.Environments {
			envs = append(envs, e.Name+"="+e.ID)
		}
		last := ""
		if p.LastRun != nil {
			last = p.LastRun.State
		}
		rows = append(rows, []string{p.Name, p.Repository + ":" + p.Path, strings.Join(envs, " "), last, p.ID})
	}
	c.table("NAME\tSOURCE\tENVIRONMENTS\tLAST RUN\tID", rows)
	return nil
}

func (c *CLI) iacRuns(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iac runs", flag.ContinueOnError)
	project := fs.String("project", "", "only this project's runs")
	limit := fs.Int("limit", 50, "runs to list (1-200)")
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	path := "/api/iac/runs?limit=" + strconv.Itoa(*limit)
	if *project != "" {
		path += "&projectId=" + url.QueryEscape(*project)
	}
	var list []iacRun
	if err := c.api(ctx, "GET", path, nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, r := range list {
		kind := r.Kind
		if kind == "" {
			kind = "plan"
		}
		rows = append(rows, []string{r.Project + "/" + r.Environment, kind, r.State, r.plan(), r.Trigger, shortCommit(r.Commit), r.CreatedAt.Local().Format("2006-01-02 15:04"), r.ID})
	}
	c.table("PROJECT/ENVIRONMENT\tKIND\tSTATE\tPLAN\tTRIGGER\tCOMMIT\tQUEUED\tID", rows)
	return nil
}

type iacRunDetail struct {
	iacRun
	Output  string `json:"output"`
	Changes []struct {
		Address string `json:"address"`
		Action  string `json:"action"`
	} `json:"changes"`
	Hosts []struct {
		Host        string `json:"host"`
		Ok          int    `json:"ok"`
		Changed     int    `json:"changed"`
		Failed      int    `json:"failed"`
		Unreachable int    `json:"unreachable"`
	} `json:"hosts"`
	Tasks []struct {
		Task   string   `json:"task"`
		Status string   `json:"status"`
		Hosts  []string `json:"hosts"`
		More   int      `json:"more"`
	} `json:"tasks"`
}

func (c *CLI) iacRun(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iac run", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi iac run <run> [--json]")
	}
	var r iacRunDetail
	if err := c.api(ctx, "GET", "/api/iac/runs/"+url.PathEscape(rest[0]), nil, &r); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(r)
	}
	c.printRun(r)
	return nil
}

func (c *CLI) printRun(r iacRunDetail) {
	fmt.Fprint(c.Stdout, r.Output)
	if r.Output != "" && !strings.HasSuffix(r.Output, "\n") {
		fmt.Fprintln(c.Stdout)
	}
	for _, ch := range r.Changes {
		fmt.Fprintf(c.Stdout, "%-8s %s\n", ch.Action, ch.Address)
	}
	for _, h := range r.Hosts {
		fmt.Fprintf(c.Stdout, "%-30s ok=%d changed=%d failed=%d unreachable=%d\n", h.Host, h.Ok, h.Changed, h.Failed, h.Unreachable)
	}
	for _, g := range r.Tasks {
		more := ""
		if g.More > 0 {
			more = fmt.Sprintf(" and %d more", g.More)
		}
		fmt.Fprintf(c.Stdout, "%-11s %s on %s%s\n", g.Status, g.Task, strings.Join(g.Hosts, ", "), more)
	}
	fmt.Fprintf(c.Stdout, "%s: %s\n", r.State, r.plan())
}

func (c *CLI) iacPlan(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iac plan", flag.ContinueOnError)
	commit := fs.String("commit", "", "a full commit SHA (default: the branch's newest)")
	limit := fs.String("limit", "", "Ansible: host or group names, comma-separated")
	tags := fs.String("tags", "", "Ansible: playbook tags, comma-separated")
	wait := fs.Bool("wait", false, "wait for the plan and print it")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi iac plan <environment> [--commit SHA] [--limit HOSTS] [--tags TAGS] [--wait]")
	}
	var run iacRun
	if err := c.api(ctx, "POST", "/api/iac/environments/"+url.PathEscape(rest[0])+"/plan", map[string]string{"commit": *commit, "limit": *limit, "tags": *tags}, &run); err != nil {
		return err
	}
	if !*wait {
		fmt.Fprintf(c.Stdout, "Plan queued: %s\n", run.ID)
		return nil
	}
	for {
		var r iacRunDetail
		if err := c.api(ctx, "GET", "/api/iac/runs/"+url.PathEscape(run.ID), nil, &r); err != nil {
			return err
		}
		if r.State != "queued" && r.State != "running" {
			c.printRun(r)
			if r.State == "failed" || r.State == "cancelled" {
				return fmt.Errorf("plan %s", r.State)
			}
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

func (c *CLI) iacImages(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iac images", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	var list []struct {
		ID       string `json:"id"`
		Name     string `json:"name"`
		Tool     string `json:"tool"`
		Version  string `json:"version"`
		Image    string `json:"image"`
		Licence  string `json:"licence"`
		Projects int    `json:"projects"`
		Approved bool   `json:"approved"`
	}
	if err := c.api(ctx, "GET", "/api/iac/runner-images", nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, i := range list {
		approved := "no"
		if i.Approved {
			approved = "yes"
		}
		rows = append(rows, []string{i.Name, i.Tool + " " + i.Version, i.Licence, strconv.Itoa(i.Projects), approved, i.Image, i.ID})
	}
	c.table("NAME\tTOOL\tLICENCE\tPROJECTS\tAPPROVED\tIMAGE\tID", rows)
	return nil
}

func (c *CLI) iacReview(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iac review", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi iac review <run> [--json]")
	}
	var r struct {
		Base       string `json:"base"`
		Commit     string `json:"commit"`
		Branch     string `json:"branch"`
		Approvable bool   `json:"approvable"`
		Reason     string `json:"reason"`
		Truncated  bool   `json:"truncated"`
		Diff       string `json:"diff"`
		Files      []struct {
			Path   string `json:"path"`
			Status string `json:"status"`
			Shown  bool   `json:"shown"`
		} `json:"files"`
	}
	if err := c.api(ctx, "GET", "/api/iac/runs/"+url.PathEscape(rest[0])+"/review", nil, &r); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(r)
	}
	fmt.Fprintf(c.Stdout, "Commit %s against %s (%s)\n", r.Commit, r.Branch, shortCommit(r.Base))
	for _, f := range r.Files {
		shown := ""
		if !f.Shown {
			shown = " (not shown)"
		}
		fmt.Fprintf(c.Stdout, "%s %s%s\n", f.Status, f.Path, shown)
	}
	fmt.Fprint(c.Stdout, r.Diff)
	if r.Truncated {
		fmt.Fprintln(c.Stdout, "The diff was cut short.")
	}
	if r.Approvable {
		fmt.Fprintln(c.Stdout, "You may approve this commit in the web app.")
	} else if r.Reason != "" {
		fmt.Fprintln(c.Stdout, r.Reason)
	}
	return nil
}

func (c *CLI) iacNetworks(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iac networks", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	var list []struct {
		ID        string `json:"id"`
		Server    string `json:"server"`
		Name      string `json:"name"`
		Untrusted bool   `json:"untrusted"`
	}
	if err := c.api(ctx, "GET", "/api/iac/networks", nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, n := range list {
		untrusted := "no"
		if n.Untrusted {
			untrusted = "yes"
		}
		rows = append(rows, []string{n.Server, n.Name, untrusted, n.ID})
	}
	c.table("SERVER\tNETWORK\tUNTRUSTED PLANS\tID", rows)
	return nil
}

func (c *CLI) iacDrift(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iac drift", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	state := fs.String("state", "current", "current, open, accepted, resolved or all")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	var list []struct {
		ID          string `json:"id"`
		Project     string `json:"project"`
		Environment string `json:"environment"`
		State       string `json:"state"`
		Changes     int    `json:"changes"`
		CreatedAt   string `json:"createdAt"`
	}
	if err := c.api(ctx, "GET", "/api/iac/drift?state="+url.QueryEscape(*state), nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, d := range list {
		rows = append(rows, []string{d.Project + " · " + d.Environment, d.State, strconv.Itoa(d.Changes), d.CreatedAt, d.ID})
	}
	c.table("ENVIRONMENT\tSTATE\tCHANGES\tFOUND\tID", rows)
	return nil
}

func (c *CLI) iacPolicies(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iac policies", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	var policies []struct {
		ID           string   `json:"id"`
		Name         string   `json:"name"`
		Enforcement  string   `json:"enforcement"`
		Environments []string `json:"environments"`
		Names        []string `json:"environmentNames"`
		Enabled      bool     `json:"enabled"`
	}
	var waivers []struct {
		ID          string `json:"id"`
		Policy      string `json:"policy"`
		Project     string `json:"project"`
		Environment string `json:"environment"`
		ExpiresAt   string `json:"expiresAt"`
		RevokedAt   string `json:"revokedAt"`
	}
	if err := c.api(ctx, "GET", "/api/iac/policies", nil, &policies); err != nil {
		return err
	}
	if err := c.api(ctx, "GET", "/api/iac/waivers", nil, &waivers); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(map[string]any{"policies": policies, "waivers": waivers})
	}
	rows := [][]string{}
	for _, p := range policies {
		envs := strings.Join(p.Names, ", ")
		if len(p.Environments) == 0 {
			envs = "all"
		} else if envs == "" {
			envs = "hidden"
		}
		on := "on"
		if !p.Enabled {
			on = "off"
		}
		rows = append(rows, []string{p.Name, p.Enforcement, envs, on, p.ID})
	}
	c.table("POLICY\tENFORCEMENT\tENVIRONMENTS\tSTATE\tID", rows)
	if len(waivers) > 0 {
		fmt.Fprintln(c.Stdout)
		rows = [][]string{}
		for _, w := range waivers {
			until := w.ExpiresAt
			if w.RevokedAt != "" {
				until = "revoked"
			}
			rows = append(rows, []string{w.Policy, w.Project + " · " + w.Environment, until, w.ID})
		}
		c.table("WAIVED POLICY\tENVIRONMENT\tUNTIL\tID", rows)
	}
	return nil
}

func (c *CLI) iacPolicyResults(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iac policy-results", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi iac policy-results <run> [--json]")
	}
	var list []struct {
		Name     string   `json:"name"`
		Source   string   `json:"source"`
		Outcome  string   `json:"outcome"`
		Messages []string `json:"messages"`
	}
	if err := c.api(ctx, "GET", "/api/iac/runs/"+url.PathEscape(rest[0])+"/policies", nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, r := range list {
		rows = append(rows, []string{r.Name, r.Source, r.Outcome, strings.Join(r.Messages, "; ")})
	}
	c.table("POLICY\tSOURCE\tOUTCOME\tMESSAGES", rows)
	return nil
}

func (c *CLI) iacState(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iac state", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi iac state <environment> [--json]")
	}
	var s struct {
		Backend  string `json:"backend"`
		Versions []struct {
			ID        string    `json:"id"`
			Serial    int64     `json:"serial"`
			Bytes     int       `json:"bytes"`
			Source    string    `json:"source"`
			CreatedBy string    `json:"createdBy"`
			CreatedAt time.Time `json:"createdAt"`
		} `json:"versions"`
		Lock *struct {
			Holder    string    `json:"holder"`
			CreatedAt time.Time `json:"createdAt"`
		} `json:"lock"`
	}
	if err := c.api(ctx, "GET", "/api/iac/environments/"+url.PathEscape(rest[0])+"/state", nil, &s); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(s)
	}
	if s.Backend != "builtin" {
		fmt.Fprintln(c.Stdout, "This environment keeps its state in its own backend, not in WeManageIt.")
	}
	if s.Lock != nil {
		fmt.Fprintf(c.Stdout, "Locked by %s since %s\n", s.Lock.Holder, s.Lock.CreatedAt.Local().Format("2006-01-02 15:04"))
	}
	rows := [][]string{}
	for _, v := range s.Versions {
		rows = append(rows, []string{strconv.FormatInt(v.Serial, 10), v.Source, v.CreatedBy, strconv.Itoa(v.Bytes), v.CreatedAt.Local().Format("2006-01-02 15:04"), v.ID})
	}
	c.table("SERIAL\tSOURCE\tBY\tBYTES\tSTORED\tID", rows)
	return nil
}

func (c *CLI) iacOutputs(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iac outputs", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi iac outputs <environment> [--json]")
	}
	var o struct {
		Values []struct {
			Name      string          `json:"name"`
			Sensitive bool            `json:"sensitive"`
			Value     json.RawMessage `json:"value"`
		} `json:"values"`
	}
	if err := c.api(ctx, "GET", "/api/iac/environments/"+url.PathEscape(rest[0])+"/outputs", nil, &o); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(o)
	}
	rows := [][]string{}
	for _, v := range o.Values {
		value := string(v.Value)
		if v.Sensitive {
			value = "(sensitive)"
		}
		rows = append(rows, []string{v.Name, value})
	}
	c.table("NAME\tVALUE", rows)
	return nil
}

func (c *CLI) iacResources(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iac resources", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	env := fs.String("environment", "", "only this environment (ID)")
	project := fs.String("project", "", "only this project (ID)")
	cloud := fs.String("cloud", "", "only servers of this Cloud provider: hetzner or digitalocean")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	q := url.Values{}
	for k, v := range map[string]string{"environment": *env, "project": *project, "cloud": *cloud} {
		if v != "" {
			q.Set(k, v)
		}
	}
	var list []struct {
		Project     string   `json:"project"`
		Environment string   `json:"environment"`
		Address     string   `json:"address"`
		Type        string   `json:"type"`
		ExternalID  string   `json:"externalId"`
		Addresses   []string `json:"addresses"`
	}
	path := "/api/iac/resources"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	if err := c.api(ctx, "GET", path, nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, r := range list {
		rows = append(rows, []string{r.Project + " / " + r.Environment, r.Address, r.Type, r.ExternalID, strings.Join(r.Addresses, ", ")})
	}
	c.table("ENVIRONMENT\tADDRESS\tTYPE\tPROVIDER ID\tADDRESSES", rows)
	return nil
}

// iacUnmanaged lists the Cloud servers no IaC environment you may see
// manages: candidates to import into a configuration.
func (c *CLI) iacUnmanaged(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("iac unmanaged", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	var list struct {
		Servers []struct {
			Name       string `json:"name"`
			Connection string `json:"connection"`
			Provider   string `json:"provider"`
			ExternalID string `json:"externalId"`
			Origin     string `json:"origin"`
			IPv4       string `json:"ipv4"`
		} `json:"servers"`
	}
	if err := c.api(ctx, "GET", "/api/cloud/servers?iac=unmanaged", nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list.Servers)
	}
	rows := [][]string{}
	for _, s := range list.Servers {
		rows = append(rows, []string{s.Name, s.Connection, s.Provider, s.ExternalID, s.Origin, s.IPv4})
	}
	c.table("SERVER\tCONNECTION\tPROVIDER\tPROVIDER ID\tORIGIN\tADDRESS", rows)
	return nil
}
