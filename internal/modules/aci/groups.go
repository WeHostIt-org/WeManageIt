package aci

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/settings"
	"wemanageit/internal/platform"
)

// Group is a container group as WeManageIt shows it.
type Group struct {
	ID            string           `json:"id"`
	Name          string           `json:"name"`
	ResourceGroup string           `json:"resourceGroup"`
	Location      string           `json:"location"`
	State         string           `json:"state"`
	Provisioning  string           `json:"provisioningState"`
	OSType        string           `json:"osType"`
	RestartPolicy string           `json:"restartPolicy"`
	IP            string           `json:"ip"`
	FQDN          string           `json:"fqdn"`
	Ports         []Port           `json:"ports"`
	Containers    []GroupContainer `json:"containers"`
	Events        []Event          `json:"events,omitempty"`
	// Managed is set for groups WeManageIt created.
	Managed bool `json:"managed"`
}

type Port struct {
	Port     int    `json:"port"`
	Protocol string `json:"protocol"`
}

type GroupContainer struct {
	Name         string  `json:"name"`
	Image        string  `json:"image"`
	CPU          float64 `json:"cpu"`
	MemoryGB     float64 `json:"memoryGb"`
	Ports        []Port  `json:"ports"`
	State        string  `json:"state"`
	Detail       string  `json:"detail"`
	RestartCount int     `json:"restartCount"`
	ExitCode     *int    `json:"exitCode,omitempty"`
	StartTime    string  `json:"startTime,omitempty"`
}

type Event struct {
	Type    string `json:"type"`
	Name    string `json:"name"`
	Message string `json:"message"`
	Count   int    `json:"count"`
	Last    string `json:"lastTimestamp"`
}

// armGroup is the Resource Manager shape of a container group.
type armGroup struct {
	ID         string            `json:"id"`
	Name       string            `json:"name"`
	Location   string            `json:"location"`
	Tags       map[string]string `json:"tags"`
	Properties struct {
		ProvisioningState string `json:"provisioningState"`
		OSType            string `json:"osType"`
		RestartPolicy     string `json:"restartPolicy"`
		IPAddress         *struct {
			IP    string `json:"ip"`
			FQDN  string `json:"fqdn"`
			Ports []Port `json:"ports"`
		} `json:"ipAddress"`
		InstanceView struct {
			State  string `json:"state"`
			Events []struct {
				Type, Name, Message string
				Count               int
				LastTimestamp       string `json:"lastTimestamp"`
			} `json:"events"`
		} `json:"instanceView"`
		Containers []struct {
			Name       string `json:"name"`
			Properties struct {
				Image     string `json:"image"`
				Ports     []Port `json:"ports"`
				Resources struct {
					Requests struct {
						CPU      float64 `json:"cpu"`
						MemoryGB float64 `json:"memoryInGB"`
					} `json:"requests"`
				} `json:"resources"`
				InstanceView *struct {
					RestartCount int `json:"restartCount"`
					CurrentState struct {
						State        string `json:"state"`
						StartTime    string `json:"startTime"`
						ExitCode     *int   `json:"exitCode"`
						DetailStatus string `json:"detailStatus"`
					} `json:"currentState"`
				} `json:"instanceView"`
			} `json:"properties"`
		} `json:"containers"`
	} `json:"properties"`
}

var groupPath = regexp.MustCompile(`/resourceGroups/([^/]+)/providers/`)

func fromARM(a armGroup) Group {
	g := Group{ID: a.ID, Name: a.Name, Location: a.Location, State: a.Properties.InstanceView.State, Provisioning: a.Properties.ProvisioningState,
		OSType: a.Properties.OSType, RestartPolicy: a.Properties.RestartPolicy, Ports: []Port{}, Containers: []GroupContainer{}, Managed: a.Tags["managed-by"] == "wemanageit"}
	if m := groupPath.FindStringSubmatch(a.ID); m != nil {
		g.ResourceGroup, _ = url.PathUnescape(m[1])
	}
	if g.State == "" {
		g.State = a.Properties.ProvisioningState
	}
	if ip := a.Properties.IPAddress; ip != nil {
		g.IP, g.FQDN = ip.IP, ip.FQDN
		if ip.Ports != nil {
			g.Ports = ip.Ports
		}
	}
	for _, c := range a.Properties.Containers {
		gc := GroupContainer{Name: c.Name, Image: c.Properties.Image, CPU: c.Properties.Resources.Requests.CPU, MemoryGB: c.Properties.Resources.Requests.MemoryGB, Ports: c.Properties.Ports}
		if gc.Ports == nil {
			gc.Ports = []Port{}
		}
		if v := c.Properties.InstanceView; v != nil {
			gc.State, gc.Detail, gc.RestartCount, gc.ExitCode, gc.StartTime = v.CurrentState.State, v.CurrentState.DetailStatus, v.RestartCount, v.CurrentState.ExitCode, v.CurrentState.StartTime
		}
		g.Containers = append(g.Containers, gc)
	}
	for _, e := range a.Properties.InstanceView.Events {
		g.Events = append(g.Events, Event{Type: e.Type, Name: e.Name, Message: e.Message, Count: e.Count, Last: e.LastTimestamp})
	}
	return g
}

func (m *Module) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/aci/connections", m.listConnections)
	mux.HandleFunc("POST /api/aci/connections", m.saveConnection)
	mux.HandleFunc("PUT /api/aci/connections/{id}", m.saveConnection)
	mux.HandleFunc("DELETE /api/aci/connections/{id}", m.removeConnection)
	mux.HandleFunc("POST /api/aci/connections/{id}/check", m.check)
	mux.HandleFunc("GET /api/aci/connections/{id}/groups", m.listGroups)
	mux.HandleFunc("POST /api/aci/connections/{id}/groups", m.createGroup)
	mux.HandleFunc("GET /api/aci/connections/{id}/groups/{rg}/{name}", m.getGroup)
	mux.HandleFunc("DELETE /api/aci/connections/{id}/groups/{rg}/{name}", m.deleteGroup)
	mux.HandleFunc("POST /api/aci/connections/{id}/groups/{rg}/{name}/{action}", m.groupAction)
	mux.HandleFunc("GET /api/aci/connections/{id}/groups/{rg}/{name}/containers/{container}/logs", m.logs)
}

func (m *Module) listConnections(w http.ResponseWriter, r *http.Request) {
	rows, err := m.DB.Query(r.Context(), `SELECT `+columns+` ORDER BY name`)
	if err != nil {
		platform.Error(w, 500, "Could not load Azure connections")
		return
	}
	defer rows.Close()
	out := []Connection{}
	for rows.Next() {
		c, err := scan(rows)
		if err != nil {
			platform.Error(w, 500, "Could not read Azure connections")
			return
		}
		out = append(out, c)
	}
	platform.JSON(w, 200, out)
}

func validConnection(c *Connection) error {
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len(c.Name) > 80 {
		return errors.New("Name the connection (up to 80 characters)")
	}
	if !guid.MatchString(c.TenantID) || !guid.MatchString(c.ClientID) || !guid.MatchString(c.SubscriptionID) {
		return errors.New("Tenant, client (application) and subscription IDs are GUIDs, such as 00000000-0000-0000-0000-000000000000")
	}
	if c.ResourceGroup != "" && !resourceGroup.MatchString(c.ResourceGroup) {
		return errors.New("Enter a valid resource group name")
	}
	if c.Location != "" && !location.MatchString(c.Location) {
		return errors.New("Enter an Azure region name, such as eastus or westeurope")
	}
	if len(c.ClientSecret) > 1024 {
		return errors.New("The client secret is too long")
	}
	return nil
}

func (m *Module) saveConnection(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in Connection
	if !platform.Decode(w, r, &in) {
		return
	}
	if err := validConnection(&in); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	id := r.PathValue("id")
	sealed := ""
	if in.ClientSecret != "" {
		sealed = m.Vault.Seal(in.ClientSecret)
	} else if id != "" {
		_ = m.DB.QueryRow(r.Context(), `SELECT client_secret FROM aci_connections WHERE id::text=$1`, id).Scan(&sealed)
	}
	if sealed == "" {
		platform.Error(w, 400, "Enter the client secret")
		return
	}
	u := platform.CurrentUser(r)
	var version int
	var err error
	if id == "" {
		id, version = platform.ID(), 1
		_, err = m.DB.Exec(r.Context(), `INSERT INTO aci_connections(id,name,tenant_id,client_id,client_secret,subscription_id,resource_group,location,updated_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
			id, in.Name, in.TenantID, in.ClientID, sealed, in.SubscriptionID, in.ResourceGroup, in.Location, u.Username)
	} else {
		err = m.DB.QueryRow(r.Context(), `UPDATE aci_connections SET name=$3,tenant_id=$4,client_id=$5,client_secret=$6,subscription_id=$7,resource_group=$8,location=$9,updated_by=$10,updated_at=now(),version=version+1
 WHERE id::text=$1 AND version=$2 RETURNING version`, id, in.Version, in.Name, in.TenantID, in.ClientID, sealed, in.SubscriptionID, in.ResourceGroup, in.Location, u.Username).Scan(&version)
		if errors.Is(err, pgx.ErrNoRows) {
			platform.Error(w, 409, "This connection changed or was deleted; reload it")
			return
		}
	}
	if err != nil {
		if strings.Contains(err.Error(), "aci_connections_name_key") {
			platform.Error(w, 409, "Another connection already uses this name")
			return
		}
		platform.Error(w, 500, "Could not save the connection")
		return
	}
	platform.Audit(m.DB, r, "aci.connection.save", id, "success")
	platform.JSON(w, 200, map[string]any{"id": id, "version": version})
}

func (m *Module) removeConnection(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	tag, err := m.DB.Exec(r.Context(), `DELETE FROM aci_connections WHERE id::text=$1`, r.PathValue("id"))
	if err != nil || tag.RowsAffected() == 0 {
		platform.Error(w, 404, "Azure connection not found")
		return
	}
	platform.Audit(m.DB, r, "aci.connection.delete", r.PathValue("id"), "success")
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// check signs in and reads the subscription.
func (m *Module) check(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	_, c, err := m.connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	if err = c.call(r.Context(), "GET", "/providers/Microsoft.ContainerInstance/containerGroups", nil, nil); err != nil {
		platform.JSON(w, 200, map[string]any{"ok": false, "message": err.Error()})
		return
	}
	platform.JSON(w, 200, map[string]any{"ok": true, "message": "Signed in; container groups in the subscription can be read"})
}

func (m *Module) fail(w http.ResponseWriter, err error) {
	var e *armError
	if errors.As(err, &e) && (e.Status == 404 || e.Status == 400 || e.Status == 409 || e.Status == 403) {
		platform.Error(w, e.Status, err.Error())
		return
	}
	platform.Error(w, 502, err.Error())
}

func (m *Module) listGroups(w http.ResponseWriter, r *http.Request) {
	_, c, err := m.connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	out := []Group{}
	// seen drops a group a later page repeats, as Azure's pages can when
	// groups change while they are listed.
	seen := map[string]bool{}
	path := "/providers/Microsoft.ContainerInstance/containerGroups"
	// Follow nextLink pages, at most 20.
	for page := 0; page < 20 && path != ""; page++ {
		var res struct {
			Value    []armGroup `json:"value"`
			NextLink string     `json:"nextLink"`
		}
		if err = c.call(r.Context(), "GET", path, nil, &res); err != nil {
			m.fail(w, err)
			return
		}
		for _, a := range res.Value {
			g := fromARM(a)
			if key := strings.ToLower(g.ID); !seen[key] {
				seen[key] = true
				out = append(out, g)
			}
		}
		path = ""
		if res.NextLink != "" {
			if u, err := url.Parse(res.NextLink); err == nil {
				prefix := "/subscriptions/" + c.subscription
				if p := strings.TrimPrefix(u.Path, prefix); p != u.Path {
					q := u.Query()
					q.Del("api-version")
					path = p + "?" + q.Encode()
				}
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ResourceGroup != out[j].ResourceGroup {
			return out[i].ResourceGroup < out[j].ResourceGroup
		}
		return out[i].Name < out[j].Name
	})
	platform.JSON(w, 200, out)
}

func groupURL(rg, name string) string {
	return "/resourceGroups/" + url.PathEscape(rg) + "/providers/Microsoft.ContainerInstance/containerGroups/" + url.PathEscape(name)
}

var groupName = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]{0,61}[a-z0-9])?$`)

func validTarget(w http.ResponseWriter, r *http.Request) bool {
	if !resourceGroup.MatchString(r.PathValue("rg")) || !groupName.MatchString(r.PathValue("name")) {
		platform.Error(w, 400, "Invalid resource group or container group name")
		return false
	}
	return true
}

func (m *Module) getGroup(w http.ResponseWriter, r *http.Request) {
	if !validTarget(w, r) {
		return
	}
	_, c, err := m.connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	var a armGroup
	if err = c.call(r.Context(), "GET", groupURL(r.PathValue("rg"), r.PathValue("name")), nil, &a); err != nil {
		m.fail(w, err)
		return
	}
	platform.JSON(w, 200, fromARM(a))
}

// groupAction starts, stops or restarts a container group. Azure starts and
// restarts asynchronously; the group's state follows.
func (m *Module) groupAction(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin", "operator") || !validTarget(w, r) {
		return
	}
	action := r.PathValue("action")
	switch action {
	case "start", "stop", "restart":
	default:
		platform.Error(w, 400, "Choose start, stop or restart")
		return
	}
	_, c, err := m.connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	err = c.call(r.Context(), "POST", groupURL(r.PathValue("rg"), r.PathValue("name"))+"/"+action, nil, nil)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	platform.Audit(m.DB, r, "aci.group."+action, r.PathValue("rg")+"/"+r.PathValue("name"), outcome)
	if err != nil {
		m.fail(w, err)
		return
	}
	platform.JSON(w, 202, map[string]bool{"ok": true})
}

func (m *Module) deleteGroup(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") || !validTarget(w, r) {
		return
	}
	_, c, err := m.connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	err = c.call(r.Context(), "DELETE", groupURL(r.PathValue("rg"), r.PathValue("name")), nil, nil)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	platform.Audit(m.DB, r, "aci.group.delete", r.PathValue("rg")+"/"+r.PathValue("name"), outcome)
	if err != nil {
		m.fail(w, err)
		return
	}
	platform.JSON(w, 200, map[string]bool{"ok": true})
}

// logs reads a container's recent output; who may read it follows the
// workspace's log setting.
func (m *Module) logs(w http.ResponseWriter, r *http.Request) {
	if !validTarget(w, r) || !groupName.MatchString(r.PathValue("container")) {
		platform.Error(w, 400, "Invalid container name")
		return
	}
	if _, ok := settings.Require(w, r, m.DB, func(g settings.General) string { return g.LogsRole }, "Logs"); !ok {
		return
	}
	tail := 200
	if raw := r.URL.Query().Get("tail"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > 10000 {
			platform.Error(w, 400, "tail is 1–10000 lines")
			return
		}
		tail = n
	}
	_, c, err := m.connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	var res struct {
		Content string `json:"content"`
	}
	if err = c.call(r.Context(), "GET", groupURL(r.PathValue("rg"), r.PathValue("name"))+"/containers/"+url.PathEscape(r.PathValue("container"))+"/logs?tail="+strconv.Itoa(tail), nil, &res); err != nil {
		m.fail(w, err)
		return
	}
	platform.JSON(w, 200, map[string]string{"content": res.Content})
}

// CreateInput is a new container group.
type CreateInput struct {
	Name          string `json:"name"`
	ResourceGroup string `json:"resourceGroup"`
	Location      string `json:"location"`
	// RestartPolicy is Always, OnFailure or Never.
	RestartPolicy string `json:"restartPolicy"`
	// Public gives the group a public IP with the containers' ports, and
	// DNSLabel a name under <location>.azurecontainer.io.
	Public     bool              `json:"public"`
	DNSLabel   string            `json:"dnsLabel"`
	Containers []ContainerInput  `json:"containers"`
	Registry   *RegistryInput    `json:"registry,omitempty"`
	Tags       map[string]string `json:"tags,omitempty"`
}

type ContainerInput struct {
	Name     string  `json:"name"`
	Image    string  `json:"image"`
	CPU      float64 `json:"cpu"`
	MemoryGB float64 `json:"memoryGb"`
	Ports    []Port  `json:"ports"`
	// Env values are plain; Secrets become secure environment variables
	// that Azure never returns.
	Env     map[string]string `json:"env"`
	Secrets map[string]string `json:"secrets"`
	Command []string          `json:"command"`
}

type RegistryInput struct {
	Server   string `json:"server"`
	Username string `json:"username"`
	Password string `json:"password"`
}

var (
	envName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,127}$`)
	dnsLabel = regexp.MustCompile(`^[a-z][a-z0-9-]{1,61}[a-z0-9]$`)
	server   = regexp.MustCompile(`^[a-z0-9]([a-z0-9.-]*[a-z0-9])?(:[0-9]{1,5})?$`)
)

// build checks a new group and returns its Resource Manager body.
func (in *CreateInput) build(defaults Connection) (map[string]any, error) {
	if in.ResourceGroup == "" {
		in.ResourceGroup = defaults.ResourceGroup
	}
	if in.Location == "" {
		in.Location = defaults.Location
	}
	if in.RestartPolicy == "" {
		in.RestartPolicy = "Always"
	}
	switch {
	case !groupName.MatchString(in.Name):
		return nil, errors.New("Use a group name of lowercase letters, digits and hyphens (up to 63)")
	case !resourceGroup.MatchString(in.ResourceGroup):
		return nil, errors.New("Choose a resource group")
	case !location.MatchString(in.Location):
		return nil, errors.New("Choose a region, such as eastus")
	case in.RestartPolicy != "Always" && in.RestartPolicy != "OnFailure" && in.RestartPolicy != "Never":
		return nil, errors.New("Restart policy is Always, OnFailure or Never")
	case len(in.Containers) == 0 || len(in.Containers) > 60:
		return nil, errors.New("Add 1–60 containers")
	case in.DNSLabel != "" && (!in.Public || !dnsLabel.MatchString(in.DNSLabel)):
		return nil, errors.New("A DNS name label needs a public address and 3–63 lowercase letters, digits and hyphens")
	}
	public := []Port{}
	seen := map[string]bool{}
	containers := []map[string]any{}
	for _, c := range in.Containers {
		switch {
		case !groupName.MatchString(c.Name) || seen[c.Name]:
			return nil, fmt.Errorf("Container names must be unique lowercase names (%q)", c.Name)
		case strings.TrimSpace(c.Image) == "" || len(c.Image) > 512 || strings.ContainsAny(c.Image, " \t\r\n"):
			return nil, fmt.Errorf("Container %s needs an image", c.Name)
		case c.CPU < 0.1 || c.CPU > 4:
			return nil, fmt.Errorf("Container %s: CPU is 0.1–4 cores", c.Name)
		case c.MemoryGB < 0.1 || c.MemoryGB > 16:
			return nil, fmt.Errorf("Container %s: memory is 0.1–16 GB", c.Name)
		}
		seen[c.Name] = true
		ports := []map[string]any{}
		for _, p := range c.Ports {
			if p.Port < 1 || p.Port > 65535 {
				return nil, fmt.Errorf("Container %s: ports are 1–65535", c.Name)
			}
			if p.Protocol == "" {
				p.Protocol = "TCP"
			}
			p.Protocol = strings.ToUpper(p.Protocol)
			if p.Protocol != "TCP" && p.Protocol != "UDP" {
				return nil, fmt.Errorf("Container %s: protocol is TCP or UDP", c.Name)
			}
			ports = append(ports, map[string]any{"port": p.Port, "protocol": p.Protocol})
			public = append(public, p)
		}
		env := []map[string]any{}
		for _, kv := range [][2]any{{c.Env, "value"}, {c.Secrets, "secureValue"}} {
			for k, v := range kv[0].(map[string]string) {
				if !envName.MatchString(k) || len(v) > 16384 {
					return nil, fmt.Errorf("Container %s: invalid variable %q", c.Name, k)
				}
				env = append(env, map[string]any{"name": k, kv[1].(string): v})
			}
		}
		sort.Slice(env, func(i, j int) bool { return env[i]["name"].(string) < env[j]["name"].(string) })
		props := map[string]any{"image": c.Image, "ports": ports, "environmentVariables": env,
			"resources": map[string]any{"requests": map[string]any{"cpu": c.CPU, "memoryInGB": c.MemoryGB}}}
		if len(c.Command) > 0 {
			props["command"] = c.Command
		}
		containers = append(containers, map[string]any{"name": c.Name, "properties": props})
	}
	props := map[string]any{"osType": "Linux", "restartPolicy": in.RestartPolicy, "containers": containers}
	if in.Public {
		if len(public) == 0 {
			return nil, errors.New("A public address needs at least one container port")
		}
		ip := map[string]any{"type": "Public", "ports": public}
		if in.DNSLabel != "" {
			ip["dnsNameLabel"] = in.DNSLabel
		}
		props["ipAddress"] = ip
	}
	if reg := in.Registry; reg != nil && reg.Server != "" {
		if !server.MatchString(reg.Server) || reg.Username == "" || reg.Password == "" {
			return nil, errors.New("Registry credentials need a server name, username and password")
		}
		props["imageRegistryCredentials"] = []map[string]any{{"server": reg.Server, "username": reg.Username, "password": reg.Password}}
	}
	tags := map[string]string{"managed-by": "wemanageit"}
	for k, v := range in.Tags {
		if len(tags) >= 15 || k == "" || len(k) > 512 || len(v) > 256 {
			return nil, errors.New("Use up to 15 tags")
		}
		tags[k] = v
	}
	return map[string]any{"location": in.Location, "properties": props, "tags": tags}, nil
}

// createGroup creates a container group. An existing group of the same
// name is not replaced.
func (m *Module) createGroup(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CreateInput
	if !platform.Decode(w, r, &in) {
		return
	}
	conn, c, err := m.connect(r.Context(), r.PathValue("id"))
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	body, err := in.build(conn)
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	path := groupURL(in.ResourceGroup, in.Name)
	var existing armGroup
	err = c.call(r.Context(), "GET", path, nil, &existing)
	var e *armError
	switch {
	case err == nil:
		platform.Error(w, 409, "A container group named "+in.Name+" already exists in "+in.ResourceGroup)
		return
	case !errors.As(err, &e) || e.Status != 404:
		m.fail(w, err)
		return
	}
	var created armGroup
	err = c.call(r.Context(), "PUT", path, body, &created)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	platform.Audit(m.DB, r, "aci.group.create", in.ResourceGroup+"/"+in.Name, outcome)
	if err != nil {
		m.fail(w, err)
		return
	}
	platform.JSON(w, 201, fromARM(created))
}
