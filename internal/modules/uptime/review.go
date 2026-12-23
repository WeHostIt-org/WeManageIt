package uptime

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// review answers with what creating a monitor would do: what it checks,
// from where, who it notifies and which credentials go where. It takes the
// body of a create request, runs the same checks in a transaction that is
// rolled back, and sends no check and no notification.
func (m *Module) review(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in MonitorInput
	if !platform.Decode(w, r, &in) {
		return
	}
	ctx := r.Context()
	if in.Alerters == nil {
		rows, err := m.DB.Query(ctx, `SELECT id::text FROM alerters WHERE uptime_default AND enabled ORDER BY name`)
		if err == nil {
			in.Alerters, _ = pgx.CollectRows(rows, pgx.RowTo[string])
		}
	}
	tx, err := m.DB.BeginTx(ctx, pgx.TxOptions{AccessMode: pgx.ReadOnly})
	if err != nil {
		platform.Error(w, 500, "Could not review the monitor")
		return
	}
	defer tx.Rollback(ctx)
	if err := m.ownJourney(ctx, platform.CurrentUser(r).ID, &in, nil); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := platform.ID()
	spec, secrets, err := m.validate(ctx, tx, id, &in, map[string]any{})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	active := in.Active == nil || *in.Active
	names := []string{}
	for _, name := range secretNames(secrets) {
		if name != journeySecrets { // its secrets are named one by one
			names = append(names, name)
		}
	}
	if isJourney(in.Type) {
		for _, c := range journeyOf(spec).Credentials {
			names = append(names, journeySecrets+"."+c.Name)
		}
	}

	out := platform.Review{Action: "Create Monitor"}
	target, server := m.reviewTarget(ctx, tx, spec, in.Resource)
	if isJourney(in.Type) {
		j := journeyOf(spec)
		target = fmt.Sprintf("%d steps on %s", len(j.Steps), strings.Join(j.AllowedHosts(), ", "))
		if len(j.Steps) == 1 {
			target = "1 step on " + strings.Join(j.AllowedHosts(), ", ")
		}
	}
	if target == "" {
		switch in.Type {
		case TypePush, TypeManual:
			target = "Nothing is requested; its state is reported to it"
		case TypeGroup:
			target = "The monitors in the group"
		default:
			target = "The address in its settings"
		}
	}
	out.Fact("Checks", target)
	out.Fact("Server", server)
	out.Fact("Type", in.Type)
	if in.Type != TypeManual && in.Type != TypeGroup {
		out.Fact("Every", seconds(in.IntervalSeconds))
	}
	out.Change(platform.ReviewChange{Name: in.Name, Kind: "Monitor", Effect: "create", Detail: target, Where: server})

	m.reviewVantage(ctx, &out, id, &in, names)
	if in.ProxyID != nil {
		var host string
		var port int
		var auth bool
		if tx.QueryRow(ctx, `SELECT host,port,username<>'' FROM uptime_proxies WHERE id::text=$1`, *in.ProxyID).Scan(&host, &port, &auth) == nil {
			scope := "Requests go through it"
			if auth {
				scope += ", signed in with its stored account"
			}
			out.Uses("Proxy", fmt.Sprintf("%s:%d", host, port), scope)
		}
	}
	out.Uses("Permission", "Administrator", "Status monitors")

	m.reviewRecipients(ctx, &out, id, &in)
	if in.CertExpiry == nil || *in.CertExpiry {
		if u, _ := spec["url"].(string); strings.HasPrefix(u, "https:") {
			out.Effect("The same recipients are warned before the certificate expires")
		}
	}
	if in.DomainExpiry {
		out.Effect("The domain's registration is looked up daily")
	}
	if allow, _ := spec["allowMetadata"].(bool); allow {
		out.Check("Cloud metadata address", platform.CheckWarning, "This check may reach a cloud metadata address")
	}
	if ignore, _ := spec["ignoreTls"].(bool); ignore {
		out.Check("Certificate errors", platform.CheckWarning, "Certificate errors are ignored, so another server could answer")
	}
	switch {
	case !active:
		out.Runs = ""
		out.Effect("The monitor is created paused")
	case in.Type == TypePush:
		out.Runs = "The monitor starts waiting for the service's first push"
	case in.Type == TypeManual || in.Type == TypeGroup:
	default:
		out.Runs = "The first check runs now, then every " + seconds(in.IntervalSeconds)
	}
	platform.SendReview(w, out)
}

func seconds(n int) string {
	switch {
	case n%3600 == 0 && n > 3600:
		return fmt.Sprintf("%d hours", n/3600)
	case n == 3600:
		return "hour"
	case n%60 == 0 && n > 60:
		return fmt.Sprintf("%d minutes", n/60)
	case n == 60:
		return "minute"
	}
	return fmt.Sprintf("%d seconds", n)
}

// reviewTarget describes what a monitor checks. An address loses its query,
// which may hold a token.
func (m *Module) reviewTarget(ctx context.Context, q pgx.Tx, spec map[string]any, r *Resource) (target, server string) {
	if r != nil {
		target = r.Label
		if target == "" {
			target = r.Name
		}
		if r.EnvironmentID != "" {
			_ = q.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, r.EnvironmentID).Scan(&server)
		}
		if r.DockerHostID != "" {
			_ = q.QueryRow(ctx, `SELECT name FROM uptime_docker_hosts WHERE id::text=$1`, r.DockerHostID).Scan(&server)
		}
		if target == "" {
			target = server
		}
		return target, server
	}
	if raw, _ := spec["url"].(string); raw != "" {
		u, err := url.Parse(raw)
		if err != nil {
			return "An address", ""
		}
		u.User, u.Fragment = nil, ""
		if u.RawQuery != "" {
			u.RawQuery = ""
			return u.String() + " (query hidden)", ""
		}
		return u.String(), ""
	}
	if host, _ := spec["hostname"].(string); host != "" {
		if port, ok := spec["port"].(float64); ok && port > 0 {
			return fmt.Sprintf("%s:%d", host, int(port)), ""
		}
		return host, ""
	}
	return "", ""
}

// reviewVantage says where the monitor is checked from, and which of those
// places receive its credentials.
func (m *Module) reviewVantage(ctx context.Context, out *platform.Review, id string, in *MonitorInput, credentials []string) {
	secrets := len(credentials) > 0
	v := Vantage{}
	if in.Vantage != nil {
		v = *in.Vantage
	}
	core := "WeManageIt itself"
	where := []string{}
	plan := vantagePlan{where: WhereCore}
	switch in.Type {
	case TypePush, TypeManual, TypeGroup:
	default:
		agents, err := m.uptimeAgents(ctx)
		if err != nil {
			out.Check("Vantage points", platform.CheckUnknown, "Could not read the uptime agents")
		}
		n, quorum, tag := m.vantageDefaults(ctx)
		proxySecret := false
		if in.ProxyID != nil {
			_ = m.DB.QueryRow(ctx, `SELECT password<>'' FROM uptime_proxies WHERE id::text=$1`, *in.ProxyID).Scan(&proxySecret)
		}
		plan = effective(id, in.Type, v, secrets || proxySecret, agents, n, quorum, tag)
		if plan.where != WhereAgents {
			where = append(where, core)
		}
		names, untrusted := []string{}, []string{}
		for _, a := range agents {
			if slices.Contains(plan.agents, a.id) {
				names = append(names, a.name)
				if !a.trusted {
					untrusted = append(untrusted, a.name)
				}
			}
		}
		where = append(where, names...)
		out.Fact("Checked from", strings.Join(where, ", "))
		if plan.where != WhereCore {
			switch {
			case len(names) == 0 && plan.where == WhereAgents:
				out.Check("Uptime agents", platform.CheckUnmet, "No uptime agent can check this monitor")
			case len(names) == 0:
				out.Check("Uptime agents", platform.CheckWarning, "No uptime agent matches, so only WeManageIt checks it")
			default:
				out.Check("Uptime agents", platform.CheckMet, "")
			}
		}
		if plan.withheld {
			out.Check("Agents that may hold credentials", platform.CheckWarning, "Agents that are not trusted are left out because the monitor has credentials")
		}
		if secrets && len(untrusted) > 0 {
			out.Check("Agents that may hold credentials", platform.CheckWarning, "Credentials are shared with agents that are not trusted: "+strings.Join(untrusted, ", "))
		}
	}
	if secrets {
		scope := "Sealed in WeManageIt"
		if len(where) > 0 {
			scope += "; used from " + strings.Join(where, ", ")
		}
		for _, name := range credentials {
			out.Uses("Credential", credentialName(name), scope)
		}
	}
}

// credentialName words a secret setting's path, such as auth.password.
func credentialName(path string) string {
	switch path {
	case "body":
		return "Request body"
	case "headers":
		return "Request headers"
	case "databaseConnectionString":
		return "Connection string"
	case "remoteBrowser":
		return "Remote browser address"
	}
	if name, ok := strings.CutPrefix(path, journeySecrets+"."); ok {
		return "Secret " + name
	}
	if strings.HasSuffix(path, "@") {
		return "Account in the address"
	}
	var b strings.Builder
	for i, c := range path[strings.LastIndex(path, ".")+1:] {
		switch {
		case i == 0:
			c = unicode.ToUpper(c)
		case unicode.IsUpper(c):
			b.WriteByte(' ')
			c = unicode.ToLower(c)
		}
		b.WriteRune(c)
	}
	return b.String()
}
func (m *Module) reviewRecipients(ctx context.Context, out *platform.Review, id string, in *MonitorInput) {
	if m.Recipients == nil {
		return
	}
	tags := []string{}
	for _, t := range in.Tags {
		tags = append(tags, t.ID)
	}
	list, err := m.Recipients(ctx, Alert{Key: monitorKey(id), Type: AlertMonitor, Level: "critical", MonitorID: id, Monitor: in.Name, Route: in.Alerters, Tags: tags})
	if err != nil {
		out.Check("Notifications", platform.CheckUnknown, "Could not read the Alerters")
		return
	}
	out.Notifies = list
	if len(list) == 0 {
		out.Check("Notifications", platform.CheckWarning, "Nobody is told when this monitor goes down")
	}
	for _, a := range list {
		if a.Reach == "public" {
			out.Check("Notifications", platform.CheckWarning, "A recipient is public: anyone can read the monitor's name and address there")
			break
		}
	}
}
