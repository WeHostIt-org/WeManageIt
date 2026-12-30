package inventory

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
)

// Which Stacks use which database: the Databases overlay of the service map
// and Used By on a database's page.

// knownDatabase is an instance of the Databases page, as far as a Stack may
// name it.
type knownDatabase struct {
	id, env, container, stack, host, source string
	port                                    int
}

func (m *Module) knownDatabases(ctx context.Context) []knownDatabase {
	var exists bool
	if m.DB.QueryRow(ctx, `SELECT to_regclass('database_instances') IS NOT NULL`).Scan(&exists) != nil || !exists {
		return nil
	}
	// Core's own databases serve Core alone.
	rows, err := m.DB.Query(ctx, `SELECT id::text,environment_id,container,stack_id,lower(host),source,port FROM database_instances WHERE NOT gone AND source<>'core' ORDER BY id`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []knownDatabase
	for rows.Next() {
		var d knownDatabase
		if rows.Scan(&d.id, &d.env, &d.container, &d.stack, &d.host, &d.source, &d.port) == nil {
			out = append(out, d)
		}
	}
	return out
}

// runs says whether a database's container is a Compose service's.
func (d knownDatabase) runs(project, service, containerName string) bool {
	if containerName != "" {
		return d.container == containerName
	}
	return regexp.MustCompile(`^` + regexp.QuoteMeta(project) + `[-_]` + regexp.QuoteMeta(service) + `[-_]\d+$`).MatchString(d.container)
}

// databaseEdge finds the database a service's setting names: a service of
// its own Stack, a container on the same Server, or the address a database
// was added by. The first and last are certain; a container's name may mean
// something else on another network, so it is only suggested.
func databaseEdge(list []knownDatabase, env, stack, project string, file composeFile, host string, port int) (string, Edge, bool) {
	if s, ok := file.Services[host]; ok {
		for _, d := range list {
			if d.stack == stack && d.runs(project, host, s.ContainerName) {
				return d.id, Edge{Rule: "database.service"}, true
			}
		}
		return "", Edge{}, false
	}
	for _, d := range list {
		if d.source == "manual" && d.host == host && (port == 0 || port == d.port) && !loopback(host) {
			return d.id, Edge{Rule: "database.address"}, true
		}
	}
	for _, d := range list {
		if d.env == env && d.container == host {
			return d.id, Edge{Origin: Inferred, Confidence: 0.8, Rule: "infer.database-container"}, true
		}
	}
	return "", Edge{}, false
}

func loopback(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || (ip != nil && ip.IsLoopback())
}

// portOf is the port of an address, or 0 when it names none.
func portOf(raw string) int {
	raw = strings.TrimSpace(raw)
	if !strings.Contains(raw, "://") {
		raw = "x://" + raw
	}
	if u, err := url.Parse(raw); err == nil {
		n, _ := strconv.Atoi(u.Port())
		return n
	}
	return 0
}

// DatabaseUse is a database and the Stacks that use it.
type DatabaseUse struct {
	// ID is the asset's; DatabaseID is the instance's on the Databases page.
	ID         string        `json:"id"`
	DatabaseID string        `json:"databaseId"`
	Name       string        `json:"name"`
	Engine     string        `json:"engine"`
	Health     string        `json:"health"`
	Stacks     []DatabaseFor `json:"stacks"`
	// Hidden counts the Stacks the caller may not read.
	Hidden int `json:"hidden"`
}

// DatabaseFor is a Stack that uses a database.
type DatabaseFor struct {
	ID      string `json:"id"`
	StackID string `json:"stackId"`
	Name    string `json:"name"`
	// Services are those whose settings name the database.
	Services []string `json:"services"`
	// Own says that the database is part of the Stack.
	Own bool `json:"own"`
	// Suggested says that this was worked out from a container's name and
	// nobody confirmed it.
	Suggested bool `json:"suggested"`
}

func (m *Module) databaseUse(w http.ResponseWriter, r *http.Request) {
	d, err := m.prepare(r)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	out := []DatabaseUse{}
	at := map[string]int{}
	for id, n := range d.s.nodes {
		if n.kind == "database" && n.state != "removed" && d.s.canon(id) == id && d.vis.has(id) {
			engine, _ := n.facts["engine"].(string)
			_, ref, _ := strings.Cut(n.key, ":")
			out = append(out, DatabaseUse{ID: id, DatabaseID: ref, Name: n.name, Engine: engine, Health: d.summary(id).Health, Stacks: []DatabaseFor{}})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name+out[i].ID < out[j].Name+out[j].ID })
	for i, x := range out {
		at[x.ID] = i
	}
	rows, err := m.DB.Query(r.Context(), `SELECT e.from_id::text,e.to_id::text,e.type,e.state='suggested' FROM inventory_edges e
 JOIN inventory_assets a ON a.id=e.from_id JOIN inventory_assets b ON b.id=e.to_id
 WHERE e.state IN ('active','suggested') AND ((b.kind='database' AND e.type='depends-on') OR (a.kind='database' AND b.kind='stack' AND e.type='part-of')) ORDER BY e.state,e.id`)
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	defer rows.Close()
	type pair struct {
		database int
		stack    string
	}
	seen, hidden := map[pair]int{}, map[pair]bool{}
	for rows.Next() {
		var from, to, typ string
		var suggested bool
		if err = rows.Scan(&from, &to, &typ, &suggested); err != nil {
			break
		}
		own := typ == PartOf
		if own {
			from, to = to, from
		}
		i, ok := at[d.s.canon(to)]
		stack, service := d.s.stackOf(from)
		if !ok || stack == "" {
			continue
		}
		k := pair{i, stack}
		if !d.vis.has(stack) {
			if !hidden[k] {
				hidden[k] = true
				out[i].Hidden++
			}
			continue
		}
		n, found := seen[k]
		if !found {
			node := d.s.nodes[stack]
			_, ref, _ := strings.Cut(node.key, ":")
			n = len(out[i].Stacks)
			seen[k] = n
			out[i].Stacks = append(out[i].Stacks, DatabaseFor{ID: stack, StackID: ref, Name: node.name, Services: []string{}, Suggested: true})
		}
		s := &out[i].Stacks[n]
		s.Own = s.Own || own
		s.Suggested = s.Suggested && suggested
		if service != "" && !slices.Contains(s.Services, service) {
			s.Services = append(s.Services, service)
			sort.Strings(s.Services)
		}
	}
	if err == nil {
		err = rows.Err()
	}
	if err != nil {
		platform.Error(w, 500, "Could not read the inventory")
		return
	}
	for i := range out {
		sort.Slice(out[i].Stacks, func(a, b int) bool { return out[i].Stacks[a].Name < out[i].Stacks[b].Name })
	}
	platform.JSON(w, 200, out)
}

// stackOf is the Stack an asset is, or is part of, with the service it is
// there.
func (s *snapshot) stackOf(id string) (stack, service string) {
	n := s.nodes[id]
	if n == nil {
		return "", ""
	}
	if n.kind == "stack" {
		return s.canon(id), ""
	}
	if n.kind == "stack-service" {
		service = n.key[strings.LastIndex(n.key, "/")+1:]
	}
	for _, from := range []string{id, s.canon(id)} {
		for _, l := range s.out[from] {
			if o := s.nodes[l.other]; l.typ == PartOf && o != nil {
				if o.kind == "stack" {
					return s.canon(l.other), service
				}
				if o.kind == "stack-service" && n.kind != "stack-service" {
					if stack, service = s.stackOf(l.other); stack != "" {
						return stack, service
					}
				}
			}
		}
	}
	return "", ""
}
