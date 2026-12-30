package appcatalog

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"wemanageit/internal/appmanifest"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/scram"
)

// DatabaseOption puts the app's database on a database server that is
// installed from the catalog and that several apps share.
type DatabaseOption struct {
	// Install is the database server's installation; "" is a database of
	// the app's own.
	Install string `json:"install"`
	// Host, Name and Network are filled in when the app is reviewed: where
	// its containers find the server, and its database and user there.
	Host    string `json:"host"`
	Name    string `json:"name"`
	Network string `json:"network"`
}

// DatabaseServer is an installed database server apps can share.
type DatabaseServer struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Engine string `json:"engine"`
	App    string `json:"app"`
}

// shared is the app as this installation runs it: without its own database
// when it uses a shared server.
func (o Options) shared(a *appmanifest.Manifest) *appmanifest.Manifest {
	if o.Database.Install == "" {
		return a
	}
	return a.External()
}

// databaseServers lists the servers of an environment that apps can share.
func (m *Module) databaseServers(ctx context.Context, env string) ([]DatabaseServer, error) {
	list, err := m.installs(ctx, `WHERE i.environment_id=$1 AND i.state='active' ORDER BY i.name`, env)
	if err != nil {
		return nil, err
	}
	out := []DatabaseServer{}
	for _, i := range list {
		if s := i.manifest.Serves; s != nil {
			out = append(out, DatabaseServer{ID: i.id, Name: i.name, Engine: s.Engine, App: i.manifest.Name})
		}
	}
	return out, nil
}

// databaseUsers names the installed apps that use a database server.
func (m *Module) databaseUsers(ctx context.Context, server string) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT name FROM appcat_installs WHERE state<>'removed' AND options->'database'->>'install'=$1 ORDER BY name`, server)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// databaseName is an app's database and user on a shared server: at most
// the 32 characters a MariaDB user may have, and never one of the server's
// own.
func databaseName(install string) string {
	n := "app_" + strings.ReplaceAll(install, "-", "_")
	if len(n) > 32 {
		sum := sha256.Sum256([]byte(install))
		n = n[:23] + "_" + hex.EncodeToString(sum[:4])
	}
	return n
}

// chooseDatabase checks the chosen server for a new install and fills in
// where the app finds it.
func (m *Module) chooseDatabase(ctx context.Context, a *appmanifest.Manifest, in *InstallInput) error {
	o := &in.Options.Database
	*o = DatabaseOption{Install: o.Install}
	if o.Install == "" {
		return nil
	}
	if a.Database == nil {
		return errors.New(a.Name + " cannot use a shared database server")
	}
	s, err := m.load(ctx, o.Install)
	if err != nil || s.env != in.EnvironmentID || s.state != "active" || s.manifest.Serves == nil {
		return errors.New("Choose a database server that runs on the same server as the app")
	}
	if s.manifest.Serves.Engine != a.Database.Engine {
		return errors.New(a.Name + " needs " + engineNames[a.Database.Engine] + ", and " + s.name + " runs " + engineNames[s.manifest.Serves.Engine])
	}
	o.Host, o.Name, o.Network = s.name+"-"+s.manifest.Serves.Service+"-1", databaseName(in.Name), s.name+"_default"
	var taken string
	_ = m.DB.QueryRow(ctx, `SELECT name FROM appcat_installs WHERE state<>'removed' AND options->'database'->>'install'=$1 AND options->'database'->>'name'=$2 LIMIT 1`, o.Install, o.Name).Scan(&taken)
	if taken != "" {
		return errors.New("The database " + o.Name + " on " + s.name + " belongs to " + taken + ". Choose another name for this app")
	}
	return nil
}

var engineNames = map[string]string{"postgres": "PostgreSQL", "mariadb": "MariaDB"}

// planDatabase describes what is made on the shared server.
func (m *Module) planDatabase(ctx context.Context, v *platform.Review, in *InstallInput) {
	o := in.Options.Database
	if o.Install == "" {
		return
	}
	s, err := m.load(ctx, o.Install)
	if err != nil {
		v.Check("Database", platform.CheckUnmet, "That database server is no longer there")
		return
	}
	if h := m.health(ctx, s); h.State != "healthy" {
		v.Check("Database", platform.CheckUnmet, s.name+" is not ready: "+h.Detail)
		return
	}
	v.Check("Database", platform.CheckMet, s.name+" runs")
	v.Change(platform.ReviewChange{Name: o.Name, Kind: "Database", Effect: "create", Detail: "With a user of the same name that reaches nothing else there", Where: s.name})
	v.Effect("The app joins the network of " + s.name + ", where other apps that use it are too.")
	if m.policyOf(s) == "" {
		v.Check("Database Backup", platform.CheckWarning, "The app's database is backed up with "+s.name+", which has no backup policy")
	} else {
		v.Check("Database Backup", platform.CheckMet, "The app's database is backed up with "+s.name)
	}
}

// owner marks a database as an installation's.
func dbOwner(id string) string { return "wemanageit.app:" + id }

// sqlEngine says how a shared server is asked things: as its own
// administrator, from inside its container, so no password leaves it.
type sqlEngine struct {
	command string
	// look answers two lines: the database's comment, "-" for none and ""
	// when there is no such database, and the number of users of that name.
	look, create, password, lock, drop string
}

var sqlEngines = map[string]sqlEngine{
	"postgres": {
		command: `printf '%s' "$WMI_SQL" | psql -X -q -A -t -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d postgres`,
		look: `SELECT COALESCE((SELECT COALESCE(shobj_description(oid,'pg_database'),'-') FROM pg_database WHERE datname='{name}'),'');
SELECT count(*) FROM pg_roles WHERE rolname='{name}';`,
		create: `CREATE DATABASE {name};
COMMENT ON DATABASE {name} IS '{owner}';
REVOKE ALL ON DATABASE {name} FROM PUBLIC;`,
		password: `DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname='{name}') THEN CREATE ROLE {name}; END IF; END $$;
ALTER ROLE {name} LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION PASSWORD '{password}';
ALTER DATABASE {name} OWNER TO {name};
COMMENT ON DATABASE {name} IS '{owner}';`,
		lock: `ALTER ROLE {name} NOLOGIN;`,
		drop: `DROP DATABASE IF EXISTS {name} WITH (FORCE);
DROP ROLE IF EXISTS {name};`,
	},
	"mariadb": {
		command: `printf '%s' "$WMI_SQL" | MYSQL_PWD="$MARIADB_ROOT_PASSWORD" mariadb -uroot -N -B`,
		look: `SELECT COALESCE((SELECT IF(SCHEMA_COMMENT='','-',SCHEMA_COMMENT) FROM information_schema.SCHEMATA WHERE SCHEMA_NAME='{name}'),'');
SELECT count(*) FROM mysql.global_priv WHERE User='{name}';`,
		create: `CREATE DATABASE {name} CHARACTER SET utf8mb4 COMMENT '{owner}';`,
		password: `CREATE USER IF NOT EXISTS '{name}'@'%';
ALTER USER '{name}'@'%' IDENTIFIED BY '{password}' ACCOUNT UNLOCK;
GRANT ALL PRIVILEGES ON ` + "`{pattern}`" + `.* TO '{name}'@'%';
ALTER DATABASE {name} COMMENT '{owner}';`,
		lock: `ALTER USER '{name}'@'%' ACCOUNT LOCK;`,
		drop: `DROP DATABASE IF EXISTS {name};
DROP USER IF EXISTS '{name}'@'%';`,
	},
}

// literal is a password as it goes into the engine's SQL string.
func literal(engine, password string) (string, error) {
	if engine == "postgres" {
		// PostgreSQL keeps this verifier, and never sees the password.
		return scram.Verifier(password)
	}
	if password == "" {
		return "", errors.New("the password is empty")
	}
	return strings.NewReplacer(`\`, `\\`, `'`, `''`).Replace(password), nil
}

// databaseServer opens the shared server an app uses.
func (m *Module) databaseServer(ctx context.Context, i *install) (*install, error) {
	s, err := m.load(ctx, i.options.Database.Install)
	if err != nil || s.manifest.Serves == nil {
		return nil, errors.New("The database server the app uses is gone")
	}
	return s, nil
}

// sql runs statements on a shared server and answers its output lines.
func (m *Module) sql(ctx context.Context, s *install, i *install, statements, password string) ([]string, error) {
	if m.RunIn == nil {
		return nil, errors.New("Commands cannot be run in containers here")
	}
	engine := s.manifest.Serves.Engine
	secret := ""
	if password != "" {
		var err error
		if secret, err = literal(engine, password); err != nil {
			return nil, err
		}
	}
	name := i.options.Database.Name
	text := strings.NewReplacer("{name}", name, "{pattern}", strings.ReplaceAll(name, "_", `\_`), "{owner}", dbOwner(i.id), "{password}", secret).Replace(statements)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var out bytes.Buffer
	if err := m.RunIn(ctx, s.env, s.name, s.manifest.Serves.Service, []string{"sh", "-c", sqlEngines[engine].command}, []string{"WMI_SQL=" + text}, &out); err != nil {
		said := strings.TrimSpace(out.String())
		for _, v := range []string{secret, password} {
			if v != "" {
				said = strings.ReplaceAll(said, v, "***")
			}
		}
		if len(said) > 500 {
			said = said[:500]
		}
		return nil, fmt.Errorf("%s refused: %s (%w)", s.name, strings.ToValidUTF8(said, ""), err)
	}
	return strings.Split(strings.ReplaceAll(out.String(), "\r", ""), "\n"), nil
}

// ours says whether the database is this installation's to use or to drop.
// One that an uninstalled app left behind may be taken over; anything else
// of the name is somebody's.
func (m *Module) ours(ctx context.Context, s, i *install) (exists bool, err error) {
	lines, err := m.sql(ctx, s, i, sqlEngines[s.manifest.Serves.Engine].look, "")
	if err != nil {
		return false, err
	}
	if len(lines) < 2 {
		return false, errors.New(s.name + " did not say which databases it has")
	}
	owner, users, name := strings.TrimSpace(lines[0]), strings.TrimSpace(lines[1]), i.options.Database.Name
	switch {
	case owner == "" && users == "0":
		return false, nil
	case owner == "":
		return false, errors.New(s.name + " already has a user named " + name + " that is not this app's")
	case owner == dbOwner(i.id):
		return true, nil
	}
	if id, found := strings.CutPrefix(owner, dbOwner("")); found && uuidPattern.MatchString(id) {
		var left bool
		if err := m.DB.QueryRow(ctx, `SELECT NOT EXISTS(SELECT 1 FROM appcat_installs WHERE id=$1 AND state<>'removed')`, id).Scan(&left); err != nil {
			return false, errors.New("The installed apps could not be read")
		}
		if left {
			return true, nil
		}
	}
	return false, errors.New(s.name + " already has a database named " + name + " that is not this app's")
}

// provide makes the app's database and user on its shared server, or sets
// the user's password again. It can run any number of times.
func (m *Module) provide(ctx context.Context, i *install, values map[string]string) error {
	s, err := m.databaseServer(ctx, i)
	if err != nil {
		return err
	}
	if i.manifest.Database == nil {
		return errors.New(i.manifest.Name + " " + i.manifest.Version + " cannot use a shared database server")
	}
	exists, err := m.ours(ctx, s, i)
	if err != nil {
		return err
	}
	engine := sqlEngines[s.manifest.Serves.Engine]
	statements := engine.password
	if !exists {
		statements = engine.create + "\n" + statements
	}
	_, err = m.sql(ctx, s, i, statements, values[i.manifest.Database.Password])
	return err
}

// provideDatabase is provide as a step of an installation.
func (m *Module) provideDatabase(ctx context.Context, x *run) error {
	i := x.i
	if i.options.Database.Install == "" {
		return nil
	}
	if m.Jobs != nil {
		m.Jobs.Mask(ctx, jobs.ExecutionID(ctx), i.secrets()...)
	}
	if err := m.provide(ctx, i, i.sealed.Values); err != nil {
		fmt.Fprintf(x.out, "%s: %s\n", stepLabels["database"], err)
		i.mark("database", "failed", err.Error(), "")
		return errors.Join(err, m.save(ctx, i))
	}
	detail := i.options.Database.Name + " on " + i.options.Database.Host
	fmt.Fprintf(x.out, "%s: %s\n", stepLabels["database"], detail)
	i.mark("database", "done", detail, i.options.Database.Name)
	return m.save(ctx, i)
}

// dropDatabase deletes an uninstalled app's database, or leaves it with its
// user locked so nobody signs in with the old password.
func (m *Module) dropDatabase(ctx context.Context, x *run, data bool) error {
	i := x.i
	n := slices.IndexFunc(i.steps, func(s Step) bool { return s.Key == "database" })
	if i.options.Database.Install == "" || n < 0 || i.steps[n].State == "skipped" {
		return nil
	}
	s, err := m.databaseServer(ctx, i)
	if err != nil {
		i.mark("database", "skipped", err.Error(), "")
		return nil
	}
	exists, err := m.ours(ctx, s, i)
	if err != nil && i.steps[n].State == "done" && !data {
		// Nothing is lost by going on, and a server that is stopped must not
		// hold up an uninstall that keeps the data.
		fmt.Fprintf(x.out, "%s: %s\n", stepLabels["database"], err)
		i.mark("database", "skipped", "Kept on "+s.name+". Its user could not be locked", "")
		return nil
	}
	if err != nil && i.steps[n].State == "done" {
		return fmt.Errorf("%s: %w", stepLabels["database"], err)
	}
	if err != nil || !exists {
		i.mark("database", "skipped", "Nothing of the app was on "+s.name, "")
		return nil
	}
	engine, detail := sqlEngines[s.manifest.Serves.Engine], "Kept on "+s.name+", with its user locked"
	statements := engine.lock
	if data {
		statements, detail = engine.drop, "Deleted from "+s.name
	}
	if _, err := m.sql(ctx, s, i, statements, ""); err != nil {
		return fmt.Errorf("%s: %w", stepLabels["database"], err)
	}
	fmt.Fprintf(x.out, "%s: %s\n", stepLabels["database"], detail)
	i.mark("database", "skipped", detail, "")
	return nil
}
