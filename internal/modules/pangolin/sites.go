package pangolin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/platform"
)

const sitesSchema = `CREATE TABLE IF NOT EXISTS pangolin_connectors(connection_id uuid NOT NULL REFERENCES pangolin_connections(id) ON DELETE CASCADE,site_id text NOT NULL,
 environment_id uuid NOT NULL REFERENCES environments(id) ON DELETE CASCADE,container text NOT NULL,image text NOT NULL DEFAULT '',adopted boolean NOT NULL DEFAULT false,
 secret_value text NOT NULL DEFAULT '',newt_id text NOT NULL DEFAULT '',spec jsonb,state text NOT NULL DEFAULT '',detail text NOT NULL DEFAULT '',deployed_at timestamptz,rotated_at timestamptz,
 created_at timestamptz NOT NULL DEFAULT now(),PRIMARY KEY(connection_id,site_id));`

// NewtImage is the connector image deployed by default: a Newt release at
// least two weeks old when chosen, pinned rather than latest.
const NewtImage = "fosrl/newt:1.17.0"

// Connector is a site's connector (Newt) on a server: deployed by
// WeManageIt, or adopted as it was and left unchanged.
type Connector struct {
	SiteID        string     `json:"siteId"`
	EnvironmentID string     `json:"environmentId"`
	Container     string     `json:"container"`
	Image         string     `json:"image"`
	Adopted       bool       `json:"adopted"`
	SecretValue   string     `json:"secretValue"`
	NewtID        string     `json:"newtId"`
	State         string     `json:"state"`
	Detail        string     `json:"detail"`
	DeployedAt    *time.Time `json:"deployedAt"`
	RotatedAt     *time.Time `json:"rotatedAt"`
	// Running is whether its container runs now, and Online whether
	// Pangolin sees the site, from the last import.
	Running *bool  `json:"running"`
	Online  *bool  `json:"online"`
	Version string `json:"version"`
}

// ProvisionInput creates a site for a server and deploys its connector.
type ProvisionInput struct {
	Name          string `json:"name"`
	EnvironmentID string `json:"environmentId"`
	Image         string `json:"image"`
	// Network is a Docker network for the connector, so it reaches the
	// workloads published through it by name.
	Network string `json:"network"`
}

var (
	imagePattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9._/-]*(:[A-Za-z0-9._-]+)?(@sha256:[a-f0-9]{64})?$`)
	newtIDPattern  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
	networkPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
)

// connectorName is the container name for a site's connector.
func connectorName(niceID string) string {
	name := strings.ToLower(regexp.MustCompile(`[^A-Za-z0-9_.-]`).ReplaceAllString(niceID, "-"))
	if len(name) > 50 {
		name = name[:50]
	}
	return "pangolin-newt-" + name
}

// secretName is the shared value holding a site's connector secret.
func secretName(siteID string) string { return "PANGOLIN_SITE_" + siteID + "_NEWT_SECRET" }

// setSecret saves a connector secret as a secret shared value.
func (m *Module) setSecret(ctx context.Context, name, value string) error {
	_, err := m.DB.Exec(ctx, `INSERT INTO stack_values(name,value,secret) VALUES($1,$2,true) ON CONFLICT(name) DO UPDATE SET value=EXCLUDED.value,secret=true,version=stack_values.version+1`, name, m.Vault.Seal(value))
	return err
}

// connectorSpec is the connector's container: Newt with Pangolin's address,
// its ID, and its secret bound from the shared value.
func connectorSpec(name, image, endpoint, newtID, secretValue, network string) containers.CreateInput {
	return containers.CreateInput{Name: name, Image: image, Start: true, Pull: true, Restart: "unless-stopped", Network: network,
		Env: []string{"PANGOLIN_ENDPOINT=" + endpoint, "NEWT_ID=" + newtID}, Bindings: map[string]string{"NEWT_SECRET": secretValue},
		Labels: map[string]string{"wemanageit.pangolin.connector": "true"}, Ports: []containers.Port{}, Mounts: []containers.Mount{}, Command: []string{}}
}

func (m *Module) connectors(ctx context.Context, connectionID string) (map[string]Connector, error) {
	rows, err := m.DB.Query(ctx, `SELECT site_id,environment_id::text,container,image,adopted,secret_value,newt_id,state,detail,deployed_at,rotated_at FROM pangolin_connectors WHERE connection_id::text=$1`, connectionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Connector{}
	for rows.Next() {
		var c Connector
		if err := rows.Scan(&c.SiteID, &c.EnvironmentID, &c.Container, &c.Image, &c.Adopted, &c.SecretValue, &c.NewtID, &c.State, &c.Detail, &c.DeployedAt, &c.RotatedAt); err != nil {
			return nil, err
		}
		out[c.SiteID] = c
	}
	return out, rows.Err()
}

// Connectors lists a connection's connectors with their containers' state
// and Pangolin's view of each site.
func (m *Module) Connectors(ctx context.Context, connectionID string) ([]Connector, error) {
	list, err := m.connectors(ctx, connectionID)
	if err != nil {
		return nil, err
	}
	inv, _ := m.Inventory(ctx, connectionID)
	sites := map[string]SiteView{}
	for _, s := range inv.Sites {
		sites[strconv.Itoa(s.SiteID)] = s
	}
	running := map[string]map[string]bool{}
	out := []Connector{}
	for _, c := range list {
		if s, found := sites[c.SiteID]; found {
			online := s.Online
			c.Online, c.Version = &online, s.NewtVersion
		}
		if m.Containers != nil {
			if running[c.EnvironmentID] == nil {
				running[c.EnvironmentID] = map[string]bool{}
				if cs, err := m.Containers(ctx, c.EnvironmentID); err == nil {
					for _, x := range cs {
						running[c.EnvironmentID][x.Name] = x.State == "running"
					}
				}
			}
			r := running[c.EnvironmentID][c.Container]
			c.Running = &r
		}
		out = append(out, c)
	}
	return out, nil
}

// siteJob is a site change to carry out.
type siteJob struct {
	ConnectionID string         `json:"connectionId"`
	Action       string         `json:"action"`
	SiteID       string         `json:"siteId"`
	Provision    ProvisionInput `json:"provision"`
	NewtID       string         `json:"newtId"`
	Image        string         `json:"image"`
	Actor        string         `json:"actor"`
}

// waitOnline polls a site until Pangolin reports it online.
func (m *Module) waitOnline(ctx context.Context, c *Client, siteID string, out io.Writer) bool {
	limit := m.OnlineWait
	if limit == 0 {
		limit = 2 * time.Minute
	}
	deadline := time.Now().Add(limit)
	for {
		var site struct {
			Online bool `json:"online"`
		}
		if err := c.Get(ctx, "/site/"+url.PathEscape(siteID), &site); err == nil && site.Online {
			fmt.Fprintln(out, "Pangolin sees the site online.")
			return true
		}
		if time.Now().After(deadline) {
			fmt.Fprintf(out, "Pangolin does not see the site online after %s; the connector may still be connecting. Check its logs.\n", limit)
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(time.Second):
		}
	}
}

func (m *Module) runSite(ctx context.Context, raw json.RawMessage, out io.Writer) error {
	var job siteJob
	if err := json.Unmarshal(raw, &job); err != nil {
		return err
	}
	c, conn, err := m.Connect(ctx, job.ConnectionID)
	if err != nil {
		return err
	}
	if m.Deploy == nil {
		return errors.New("Connector deployment is unavailable")
	}
	switch job.Action {
	case "provision":
		return m.provision(ctx, c, conn, job, out)
	case "rotate", "update":
		return m.redeploy(ctx, c, conn, job, out)
	}
	return errors.New("Unknown site action")
}

// provision creates a site with fresh credentials, keeps the secret as a
// secret shared value, deploys the connector on the server and links them.
// Nothing is published through the new site.
func (m *Module) provision(ctx context.Context, c *Client, conn Connection, job siteJob, out io.Writer) error {
	in := job.Provision
	p, err := m.Profile(ctx, c, conn)
	if err != nil {
		return err
	}
	if err := p.Require("createSites", "Creating a site"); err != nil {
		return err
	}
	op, err := m.Begin(ctx, conn.ID, "provision-site", in.Name, job.Actor)
	if err != nil {
		return err
	}
	err = func() error {
		var defaults struct {
			NewtID        string `json:"newtId"`
			NewtSecret    string `json:"newtSecret"`
			ClientAddress string `json:"clientAddress"`
		}
		org := "/org/" + url.PathEscape(conn.OrgID)
		if err := c.Get(ctx, org+"/pick-site-defaults", &defaults); err != nil {
			return Explain("Creating a site", err)
		}
		var site struct {
			SiteID int    `json:"siteId"`
			NiceID string `json:"niceId"`
		}
		if err := c.Do(ctx, "PUT", org+"/site", map[string]any{"name": in.Name, "type": "newt", "newtId": defaults.NewtID, "secret": defaults.NewtSecret, "address": defaults.ClientAddress}, &site); err != nil {
			return Explain("Creating a site", err)
		}
		id := strconv.Itoa(site.SiteID)
		if err := op.Record(ctx, Step{Action: "create", Object: "site", ID: id, Undo: "/site/" + id}); err != nil {
			return err
		}
		fmt.Fprintf(out, "Created site %s (%d).\n", in.Name, site.SiteID)
		value := secretName(id)
		if err := m.setSecret(ctx, value, defaults.NewtSecret); err != nil {
			return err
		}
		fmt.Fprintf(out, "Saved its secret as shared value %s.\n", value)
		image := in.Image
		if image == "" {
			image = NewtImage
		}
		spec := connectorSpec(connectorName(site.NiceID), image, conn.DashboardURL, defaults.NewtID, value, in.Network)
		raw, _ := json.Marshal(spec)
		if _, err := m.DB.Exec(ctx, `INSERT INTO pangolin_connectors(connection_id,site_id,environment_id,container,image,secret_value,newt_id,spec,state) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'deploying')`,
			conn.ID, id, in.EnvironmentID, spec.Name, image, value, defaults.NewtID, raw); err != nil {
			return err
		}
		if _, err := m.DB.Exec(ctx, `INSERT INTO pangolin_site_links(connection_id,site_id,environment_id,linked_by) VALUES($1,$2,$3,$4) ON CONFLICT(connection_id,site_id) DO UPDATE SET environment_id=EXCLUDED.environment_id`,
			conn.ID, id, in.EnvironmentID, job.Actor); err != nil {
			return err
		}
		if _, err := m.Deploy(ctx, in.EnvironmentID, spec, out); err != nil {
			m.connectorState(ctx, conn.ID, id, "failed", err.Error())
			return fmt.Errorf("Deploying the connector: %w", err)
		}
		fmt.Fprintf(out, "Deployed connector %s (%s).\n", spec.Name, image)
		online := m.waitOnline(ctx, c, id, out)
		state, detail := "running", "Online in Pangolin"
		if !online {
			state, detail = "connecting", "Deployed; Pangolin did not see it online yet"
		}
		_, _ = m.DB.Exec(ctx, `UPDATE pangolin_connectors SET state=$3,detail=$4,deployed_at=now() WHERE connection_id=$1 AND site_id=$2`, conn.ID, id, state, detail)
		return nil
	}()
	op.Finish(ctx, err)
	if err == nil {
		err = m.sync(ctx, c, conn)
	}
	return err
}

func (m *Module) connectorState(ctx context.Context, connectionID, siteID, state, detail string) {
	_, _ = m.DB.Exec(context.WithoutCancel(ctx), `UPDATE pangolin_connectors SET state=$3,detail=$4 WHERE connection_id=$1 AND site_id=$2`, connectionID, siteID, state, detail)
}

// redeploy replaces a deployed connector: with a new secret (rotate) or a
// new image (update). The previous one is kept as a backup until the new
// one runs, and restored when it does not.
func (m *Module) redeploy(ctx context.Context, c *Client, conn Connection, job siteJob, out io.Writer) error {
	list, err := m.connectors(ctx, conn.ID)
	if err != nil {
		return err
	}
	cur, found := list[job.SiteID]
	if !found {
		return errors.New("WeManageIt has no connector for this site")
	}
	if cur.Adopted {
		return errors.New("This connector was adopted as it was; WeManageIt does not change its configuration")
	}
	var spec containers.CreateInput
	var raw []byte
	_ = m.DB.QueryRow(ctx, `SELECT spec FROM pangolin_connectors WHERE connection_id::text=$1 AND site_id=$2`, conn.ID, job.SiteID).Scan(&raw)
	if json.Unmarshal(raw, &spec) != nil {
		return errors.New("The connector's deployment is unreadable")
	}
	switch job.Action {
	case "rotate":
		// The new secret is already saved as the shared value; the new ID
		// replaces the old in the container's environment.
		if job.NewtID != "" {
			spec.Env = []string{spec.Env[0], "NEWT_ID=" + job.NewtID}
		}
		fmt.Fprintln(out, "Redeploying the connector with its new credentials.")
	case "update":
		spec.Image = job.Image
		fmt.Fprintf(out, "Updating the connector from %s to %s.\n", cur.Image, job.Image)
	}
	m.connectorState(ctx, conn.ID, job.SiteID, "deploying", "")
	backup, err := m.Deploy(ctx, cur.EnvironmentID, spec, out)
	if err != nil {
		m.connectorState(ctx, conn.ID, job.SiteID, "failed", err.Error())
		return err
	}
	online := m.waitOnline(ctx, c, job.SiteID, out)
	state, detail := "running", "Online in Pangolin"
	switch {
	case !online && backup != "":
		state, detail = "connecting", "Deployed; Pangolin did not see it online yet. The previous connector is kept stopped as "+backup
	case !online:
		state, detail = "connecting", "Deployed; Pangolin did not see it online yet"
	case backup != "" && m.Remove != nil:
		// A connector keeps no data, and the backup's configuration holds
		// the old credentials: once the new one is online it goes.
		if err := m.Remove(ctx, cur.EnvironmentID, backup); err != nil {
			fmt.Fprintf(out, "Could not remove the previous connector %s: %v\n", backup, err)
			detail = "Online in Pangolin; remove the stopped previous connector " + backup
		} else {
			fmt.Fprintf(out, "Removed the previous connector %s.\n", backup)
		}
	}
	raw, _ = json.Marshal(spec)
	newtID := cur.NewtID
	if job.NewtID != "" {
		newtID = job.NewtID
	}
	rotated := "rotated_at"
	if job.Action == "rotate" {
		rotated = "now()"
	}
	_, err = m.DB.Exec(ctx, `UPDATE pangolin_connectors SET spec=$3,image=$4,newt_id=$5,state=$6,detail=$7,deployed_at=now(),rotated_at=`+rotated+` WHERE connection_id::text=$1 AND site_id=$2`,
		conn.ID, job.SiteID, raw, spec.Image, newtID, state, detail)
	if err == nil {
		err = m.sync(ctx, c, conn)
	}
	return err
}

func (m *Module) queueSite(w http.ResponseWriter, r *http.Request, job siteJob, label string) {
	u := platform.CurrentUser(r)
	job.Actor = u.Username
	j, err := m.Jobs.Enqueue(r.Context(), u, "pangolin.site", "pangolin:"+job.ConnectionID+":site:"+job.SiteID+job.Provision.Name, label, job)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	platform.Audit(m.DB, r, "pangolin.site."+job.Action, job.ConnectionID+"/"+job.SiteID+job.Provision.Name, "queued")
	platform.JSON(w, 202, j)
}

func (m *Module) provisionSite(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in ProvisionInput
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name, in.Image, in.Network = strings.TrimSpace(in.Name), strings.TrimSpace(in.Image), strings.TrimSpace(in.Network)
	conn, err := m.Get(r.Context(), r.PathValue("id"))
	switch {
	case err != nil:
		platform.Error(w, 404, err.Error())
		return
	case in.Name == "" || len(in.Name) > 255:
		platform.Error(w, 400, "Name the site")
		return
	case in.Image != "" && !imagePattern.MatchString(in.Image):
		platform.Error(w, 400, "Enter the connector image as name:tag")
		return
	case in.Network != "" && !networkPattern.MatchString(in.Network):
		platform.Error(w, 400, "Enter a Docker network name")
		return
	case conn.DashboardURL == "":
		platform.Error(w, 400, "Set the connection's dashboard address first: connectors connect to it")
		return
	}
	if _, _, err := m.Environments.Get(r.Context(), in.EnvironmentID); err != nil {
		platform.Error(w, 400, "Choose an existing server")
		return
	}
	m.queueSite(w, r, siteJob{ConnectionID: conn.ID, Action: "provision", Provision: in}, "Create Pangolin site "+in.Name)
}

// adoptSite records an existing connector container as a site's, linking
// the site to its server. Its configuration is left unchanged and nothing
// is published.
func (m *Module) adoptSite(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		EnvironmentID string `json:"environmentId"`
		Container     string `json:"container"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	id, site := r.PathValue("id"), r.PathValue("site")
	var exists bool
	_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM pangolin_objects WHERE connection_id::text=$1 AND kind='site' AND external_id=$2)`, id, site).Scan(&exists)
	if !exists {
		platform.Error(w, 404, "Site not found; import the inventory first")
		return
	}
	if m.Containers == nil {
		platform.Error(w, 503, "Container inventory is unavailable")
		return
	}
	list, err := m.Containers(r.Context(), in.EnvironmentID)
	if err != nil {
		platform.Error(w, 400, "Could not read the server's containers: "+err.Error())
		return
	}
	var found *Container
	for i := range list {
		if list[i].Name == in.Container {
			found = &list[i]
		}
	}
	switch {
	case found == nil:
		platform.Error(w, 400, "The server has no container "+in.Container)
		return
	case !strings.Contains(found.Image, "newt"):
		platform.Error(w, 400, in.Container+" does not run a Newt image")
		return
	}
	_, err = m.DB.Exec(r.Context(), `INSERT INTO pangolin_connectors(connection_id,site_id,environment_id,container,image,adopted,state,detail) VALUES($1,$2,$3,$4,$5,true,'adopted','Adopted as it was')
 ON CONFLICT(connection_id,site_id) DO UPDATE SET environment_id=EXCLUDED.environment_id,container=EXCLUDED.container,image=EXCLUDED.image,adopted=true,state='adopted',detail='Adopted as it was'`,
		id, site, in.EnvironmentID, in.Container, found.Image)
	if err == nil {
		_, err = m.DB.Exec(r.Context(), `INSERT INTO pangolin_site_links(connection_id,site_id,environment_id,linked_by) VALUES($1,$2,$3,$4) ON CONFLICT(connection_id,site_id) DO UPDATE SET environment_id=EXCLUDED.environment_id`,
			id, site, in.EnvironmentID, platform.CurrentUser(r).Username)
	}
	if err != nil {
		platform.Error(w, 500, "Could not record the connector")
		return
	}
	_ = m.Map(r.Context(), id)
	platform.Audit(m.DB, r, "pangolin.site.adopt", id+"/"+site, "success")
	out, _ := m.Connectors(r.Context(), id)
	platform.JSON(w, 200, out)
}

// rotateSite takes a site's new credentials, regenerated in Pangolin (its
// Integration API cannot regenerate them), saves the secret as the shared
// value and redeploys the connector with them.
func (m *Module) rotateSite(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		NewtID string `json:"newtId"`
		Secret string `json:"secret"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	id, site := r.PathValue("id"), r.PathValue("site")
	list, err := m.connectors(r.Context(), id)
	cur, found := list[site]
	switch {
	case err != nil || !found:
		platform.Error(w, 404, "WeManageIt has no connector for this site")
		return
	case cur.Adopted:
		platform.Error(w, 409, "This connector was adopted as it was; rotate its credentials where it is managed")
		return
	case len(in.Secret) < 16 || len(in.Secret) > 512 || strings.ContainsAny(in.Secret, " \r\n\x00"):
		platform.Error(w, 400, "Enter the new secret Pangolin showed")
		return
	case in.NewtID != "" && !newtIDPattern.MatchString(in.NewtID):
		platform.Error(w, 400, "Enter the Newt ID Pangolin showed")
		return
	}
	if err := m.setSecret(r.Context(), cur.SecretValue, in.Secret); err != nil {
		platform.Error(w, 500, "Could not save the secret")
		return
	}
	m.queueSite(w, r, siteJob{ConnectionID: id, Action: "rotate", SiteID: site, NewtID: in.NewtID}, "Rotate Pangolin site "+site+" credentials")
}

// updateSite moves a deployed connector to another image.
func (m *Module) updateSite(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in struct {
		Image string `json:"image"`
	}
	if !platform.Decode(w, r, &in) {
		return
	}
	id, site := r.PathValue("id"), r.PathValue("site")
	list, err := m.connectors(r.Context(), id)
	cur, found := list[site]
	switch {
	case err != nil || !found:
		platform.Error(w, 404, "WeManageIt has no connector for this site")
		return
	case cur.Adopted:
		platform.Error(w, 409, "This connector was adopted as it was; update it where it is managed")
		return
	case !imagePattern.MatchString(in.Image) || !strings.Contains(in.Image, ":") && !strings.Contains(in.Image, "@"):
		platform.Error(w, 400, "Enter the connector image with a version tag or digest, such as "+NewtImage)
		return
	case in.Image == cur.Image:
		platform.Error(w, 400, "The connector already runs "+in.Image)
		return
	}
	m.queueSite(w, r, siteJob{ConnectionID: id, Action: "update", SiteID: site, Image: in.Image}, "Update Pangolin site "+site+" connector")
}

func (m *Module) connectorsList(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	out, err := m.Connectors(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 500, "Could not load connectors")
		return
	}
	platform.JSON(w, 200, out)
}
