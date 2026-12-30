package appmanifest

import (
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Database is the database an app brings, which a database server that
// several apps share can take the place of.
type Database struct {
	// Engine is postgres or mariadb.
	Engine string `yaml:"engine" json:"engine"`
	// Service is the app's own database, left out when it uses a shared one.
	Service string `yaml:"service" json:"service"`
	// Name and User are what the app's own database is made with.
	Name string `yaml:"name" json:"name"`
	User string `yaml:"user" json:"user"`
	// Password is the secret variable with the user's password.
	Password string `yaml:"password" json:"password"`
	// Clients are services that use the database without ${DB_HOST}, such as
	// one that reads a configuration file another service wrote.
	Clients []string `yaml:"clients,omitempty" json:"clients"`
	// Unused are the variables only the app's own database takes. They are
	// worked out, and not asked for when the app uses a shared server.
	Unused []string `yaml:"-" json:"unused"`
}

// Serves makes an app a database server other apps on the same server can
// share.
type Serves struct {
	Engine  string `yaml:"engine" json:"engine"`
	Service string `yaml:"service" json:"service"`
}

// Engines are the databases that can be shared.
var Engines = []string{"postgres", "mariadb"}

// databaseNames are names the Compose file of an app with a database may
// use: where its database is, its name and its user.
var databaseNames = []string{"DB_HOST", "DB_NAME", "DB_USER"}

// own are the names' values with the app's own database.
func (d *Database) own() map[string]string {
	return map[string]string{"DB_HOST": d.Service, "DB_NAME": d.Name, "DB_USER": d.User}
}

func (m *Manifest) validateDatabase(services []string, bad func(string, string, ...any)) {
	if d := m.Database; d != nil {
		d.Unused = []string{}
		if !slices.Contains(Engines, d.Engine) {
			bad("database.engine", "is one of %s", strings.Join(Engines, ", "))
		}
		if !slices.Contains(services, d.Service) || (m.Web != nil && m.Web.Service == d.Service) {
			bad("database.service", "name the service that runs the app's own database")
		}
		if d.Name == "" || d.User == "" || !text(d.Name, 63, false) || !text(d.User, 63, false) {
			bad("database", "needs the name and the user of the app's own database")
		}
		if v := m.variable(d.Password); v == nil || v.Type != "secret" {
			bad("database.password", "name the secret variable with the user's password")
		}
		for _, c := range d.Clients {
			if !slices.Contains(services, c) || c == d.Service {
				bad("database.clients", "the Compose file has no other service %q", c)
			}
		}
		for _, n := range databaseNames {
			if !strings.Contains(m.Compose, "${"+n+"}") {
				bad("database", "the Compose file does not use ${%s}", n)
			}
			if m.variable(n) != nil {
				bad("variables."+n, "this name is reserved for an app with a database")
			}
		}
		if e := m.External(); e == m || len(e.clients()) == 0 {
			bad("database", "no other service uses ${DB_HOST}")
		} else if _, err := e.Preview(); err != nil {
			bad("database", "without the service %s: %s", d.Service, err)
		} else {
			for _, v := range m.Variables {
				if e.variable(v.Name) == nil {
					d.Unused = append(d.Unused, v.Name)
				}
			}
		}
	}
	if s := m.Serves; s != nil {
		if !slices.Contains(Engines, s.Engine) || !slices.Contains(services, s.Service) {
			bad("serves", "name an engine (%s) and the service that runs it", strings.Join(Engines, ", "))
		}
	}
}

// External is the app without its own database service, for one that uses a
// shared database server. An app without a database is returned as it is.
func (m *Manifest) External() *Manifest {
	d := m.Database
	if d == nil {
		return m
	}
	var doc yaml.Node
	if yaml.Unmarshal([]byte(m.Compose), &doc) != nil || len(doc.Content) != 1 {
		return m
	}
	root := pairs(doc.Content[0])
	services := root["services"]
	if services == nil || pairs(services)[d.Service] == nil {
		return m
	}
	remove(services, d.Service)
	for _, s := range pairs(services) {
		on := pairs(s)["depends_on"]
		if on == nil {
			continue
		}
		if on.Kind == yaml.SequenceNode {
			on.Content = slices.DeleteFunc(on.Content, func(n *yaml.Node) bool { return n.Value == d.Service })
		} else {
			remove(on, d.Service)
		}
		if len(on.Content) == 0 {
			remove(s, "depends_on")
		}
	}
	out := *m
	var err error
	if out.Compose, err = encode(&doc); err != nil {
		return m
	}
	// Volumes only the database had, and settings only it used, go with it.
	if volumes := root["volumes"]; volumes != nil {
		used := map[string]bool{}
		for _, s := range pairs(services) {
			list := pairs(s)["volumes"]
			if list == nil {
				continue
			}
			for _, n := range list.Content {
				source := n.Value
				if n.Kind == yaml.MappingNode && pairs(n)["source"] != nil {
					source = pairs(n)["source"].Value
				}
				source, _, _ = strings.Cut(source, ":")
				used[source] = true
			}
		}
		for name := range pairs(volumes) {
			if !used[name] {
				remove(volumes, name)
			}
		}
		if len(volumes.Content) == 0 {
			remove(doc.Content[0], "volumes")
		}
		if out.Compose, err = encode(&doc); err != nil {
			return m
		}
		out.Backup.Volumes = slices.DeleteFunc(slices.Clone(m.Backup.Volumes), func(v string) bool { return !used[v] })
	}
	out.Backup.Dumps = slices.DeleteFunc(slices.Clone(m.Backup.Dumps), func(x Dump) bool { return x.Service == d.Service })
	out.Variables = slices.DeleteFunc(slices.Clone(m.Variables), func(v Variable) bool { return !strings.Contains(out.Compose, "${"+v.Name+"}") })
	return &out
}

// clients are the services that use the database.
func (m *Manifest) clients() []string {
	out := []string{}
	_, _ = edit(m.Compose, func(name string, n *yaml.Node) {
		if b, err := yaml.Marshal(n); err == nil && (strings.Contains(string(b), "${DB_HOST}") || slices.Contains(m.Database.Clients, name)) {
			out = append(out, name)
		}
	})
	return out
}

// Reach joins the services that use the database to the network its shared
// server is on.
func (m *Manifest) Reach(rendered, network string) (string, error) {
	var err error
	for _, s := range m.clients() {
		if rendered, err = join(rendered, s, "wmi-database", network); err != nil {
			return "", err
		}
	}
	return rendered, nil
}
