package secrets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/secretref"
	"wemanageit/internal/sharedvalues"
)

// stackFilesSchema is migration 16: the Stacks deployed with values as
// files, and which versions of them, per Server. No value is in it.
const stackFilesSchema = `
CREATE TABLE secret_stack_files(
 stack_id text NOT NULL, server_id text NOT NULL, path text NOT NULL DEFAULT '', versions text NOT NULL DEFAULT '', delivered_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(stack_id,server_id));
INSERT INTO module_migrations VALUES('secrets',16);`

// stackConsumerSchema is migration 18: what the values of a Stack's files
// were given to, when that was not the saved Stack itself.
const stackConsumerSchema = `
ALTER TABLE secret_stack_files ADD COLUMN consumer jsonb;
INSERT INTO module_migrations VALUES('secrets',18);`

// revokedSchema is migration 19: the files whose agreement somebody
// revoked, and requests for access by the name people typed, which need not
// be one of a secret.
const revokedSchema = `
ALTER TABLE secret_stack_files ADD COLUMN revoked boolean NOT NULL DEFAULT false;
ALTER TABLE secret_access_grants ALTER COLUMN secret_id DROP NOT NULL, ADD COLUMN asked_name text NOT NULL DEFAULT '';
INSERT INTO module_migrations VALUES('secrets',19);`

// StackFiles is what a Stack's bindings say about files.
type StackFiles struct {
	StackID, Server string
	// Bindings are variable to secret, Deliveries variable to "file" or
	// "memory".
	Bindings, Deliveries map[string]string
	UID, GID             int
	Deploy               bool
}

var stackFolderName = regexp.MustCompile(`^stack-[0-9a-f]{8}-[0-9a-f-]{27}$`)

func stackFolder(id string) string { return "stack-" + id }

func (x StackFiles) memory() map[string]string {
	out := map[string]string{}
	for key, how := range x.Deliveries {
		if name, ok := x.Bindings[key]; ok && how == "memory" {
			out[key] = name
		}
	}
	return out
}

// everyPath is every file of a Stack's, each of which is the value of a binding.
func everyPath(files []agentprotocol.SecretFile) []string {
	out := []string{}
	for _, f := range files {
		out = append(out, f.Path)
	}
	return out
}

// files are the memory bindings' values as files only their owner reads.
func (m *Module) stackFiles(ctx context.Context, x StackFiles) ([]agentprotocol.SecretFile, error) {
	// Whoever saved the Stack was asked then (disclosed).
	values, err := sharedvalues.Resolve(sharedvalues.Settled(ctx), m.DB, m.Vault, x.memory())
	if err != nil {
		return nil, err
	}
	out := []agentprotocol.SecretFile{}
	for _, key := range slices.Sorted(maps.Keys(values)) {
		out = append(out, agentprotocol.SecretFile{Path: key, Mode: 0o400, UID: x.UID, GID: x.GID, Content: []byte(values[key])})
	}
	return out, agentprotocol.SecretFiles{Name: stackFolder(x.StackID), Files: out}.Check()
}

// versions name the values a Stack gets as files. known is false when one
// is kept in a backend: Core cannot tell whether it changed there.
func (m *Module) versions(ctx context.Context, x StackFiles) (text string, known bool, err error) {
	names := []string{}
	for key := range x.Deliveries {
		if n := x.Bindings[key]; !secretref.Is(n) {
			names = append(names, n)
		} else {
			return "", false, nil
		}
	}
	rows, err := m.DB.Query(ctx, `SELECT name,version,reference FROM stack_values WHERE name=ANY($1)`, names)
	if err != nil {
		return "", false, err
	}
	defer rows.Close()
	at := map[string]int{}
	for rows.Next() {
		var name string
		var version int
		var reference bool
		if err = rows.Scan(&name, &version, &reference); err != nil {
			return "", false, err
		}
		if reference {
			return "", false, nil
		}
		at[name] = version
	}
	list := []string{}
	for _, key := range slices.Sorted(maps.Keys(x.Deliveries)) {
		list = append(list, fmt.Sprintf("%s:%s=%s@%d", key, x.Deliveries[key], x.Bindings[key], at[x.Bindings[key]]))
	}
	return strings.Join(list, "\n"), true, rows.Err()
}

// PlaceStackFiles delivers a Stack's files into its Server's memory before
// a deployment. It answers where they are, whether the containers have to be
// made again to get what changed, and what records that they were.
func (m *Module) PlaceStackFiles(ctx context.Context, x StackFiles) (dir string, changed bool, done func(context.Context), err error) {
	ctx = tenant.AsPlatform(ctx)
	var last string
	_ = m.DB.QueryRow(ctx, `SELECT path,versions FROM secret_stack_files WHERE stack_id=$1 AND server_id=$2`, x.StackID, x.Server).Scan(&dir, &last)
	memory := len(x.memory()) > 0
	if !x.Deploy {
		if memory && dir == "" {
			dir = "/run/wemanageit-files/" + stackFolder(x.StackID)
		}
		return dir, false, nil, nil
	}
	now, known, err := m.versions(ctx, x)
	if err != nil {
		return "", false, nil, errors.New("The versions of the Stack's secrets could not be read")
	}
	if memory {
		if dir, err = m.deliverStack(ctx, x); err != nil {
			return "", false, nil, err
		}
	}
	return dir, !known || now != last, func(ctx context.Context) {
		if _, err := m.DB.Exec(context.WithoutCancel(ctx), `INSERT INTO secret_stack_files(stack_id,server_id,versions) VALUES($1,$2,$3)
 ON CONFLICT(stack_id,server_id) DO UPDATE SET versions=$3`, x.StackID, x.Server, now); err != nil {
			slog.WarnContext(ctx, "Secrets: a Stack's secret versions were not recorded", "error", err)
		}
	}, nil
}

func (m *Module) deliverStack(ctx context.Context, x StackFiles) (string, error) {
	var own bool
	_ = m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM environments WHERE id::text=$1 AND tenant_id=1)`, x.Server).Scan(&own)
	if !own || m.Deliver == nil || !stackFolderName.MatchString(stackFolder(x.StackID)) {
		return "", errors.New("Files in memory are not available on this Server")
	}
	s, err := m.settings(ctx, m.DB)
	if err != nil {
		return "", errors.New("The secrets settings could not be read")
	}
	files, err := m.stackFiles(ctx, x)
	if err != nil {
		return "", err
	}
	m.delivering.Lock()
	defer m.delivering.Unlock()
	folder := stackFolder(x.StackID)
	// Later rounds ask again for what the values were given to, so an
	// agreement somebody revoked ends there too. Nobody is asked for a new
	// one then: no person is there.
	var owner []byte
	if c, ok := sharedvalues.ConsumerOf(ctx); ok {
		c.User, c.Job = platform.User{}, ""
		if owner, err = json.Marshal(c); err != nil {
			return "", errors.New("The delivery could not be recorded")
		}
	}
	// Noted first: what is there is found and removed again.
	if _, err = m.DB.Exec(ctx, `INSERT INTO secret_stack_files(stack_id,server_id,consumer) VALUES($1,$2,$3) ON CONFLICT(stack_id,server_id) DO UPDATE SET delivered_at=now(),consumer=EXCLUDED.consumer,revoked=false`, x.StackID, x.Server, owner); err != nil {
		return "", errors.New("The delivery could not be recorded")
	}
	drop := map[string][]string{}
	if s.FilesDropSensitive {
		drop[folder] = everyPath(files)
	}
	state, err := m.Deliver(ctx, x.Server, "sync", agentprotocol.SecretFiles{Name: folder, Files: files, KeepHours: s.FilesKeepHours, DropOnStop: s.FilesDropOnStop, Drop: drop, Ends: map[string]time.Time{}})
	m.filesAudit(ctx, "secret.files.deliver", x.Server, folder, nil, err)
	if err != nil {
		return "", errors.New("The Stack's files in memory could not be delivered: " + clipped(err.Error(), 300))
	}
	dir := strings.TrimRight(state.Dir, "/") + "/" + folder
	_, err = m.DB.Exec(ctx, `UPDATE secret_stack_files SET path=$3 WHERE stack_id=$1 AND server_id=$2`, x.StackID, x.Server, dir)
	return dir, err
}

// wantStacks adds the folders of Stacks deployed with files in memory to
// what Servers should have, with the values they have now. It answers the
// Servers that may still have one.
func (m *Module) wantStacks(ctx context.Context, add func(server, folder string, x *wanted)) ([]string, error) {
	rows, err := m.DB.Query(ctx, `SELECT f.server_id,f.stack_id,COALESCE(s.configuration,''),f.consumer,f.revoked FROM secret_stack_files f LEFT JOIN stacks s ON s.id::text=f.stack_id AND s.environment_id::text=f.server_id WHERE f.path<>''`)
	if err != nil {
		return nil, err
	}
	type row struct {
		server, stack, configuration string
		consumer                     *sharedvalues.Consumer
		revoked                      bool
	}
	list := []row{}
	for rows.Next() {
		var r row
		if err = rows.Scan(&r.server, &r.stack, &r.configuration, &r.consumer, &r.revoked); err != nil {
			rows.Close()
			return nil, err
		}
		list = append(list, r)
	}
	rows.Close()
	if err = rows.Err(); err != nil {
		return nil, err
	}
	servers := []string{}
	for _, r := range list {
		servers = append(servers, r.server)
		if r.configuration == "" {
			continue
		}
		var c struct {
			Bindings, Deliveries map[string]string
			SecretOwner          string
		}
		folder := stackFolder(r.stack)
		x := &wanted{a: FileAssignment{Folder: folder}, stack: r.stack}
		if json.Unmarshal([]byte(m.unseal(r.configuration)), &c) != nil {
			x.problem = "its Stack could not be read"
			add(r.server, folder, x)
			continue
		}
		files := StackFiles{StackID: r.stack, Bindings: c.Bindings, Deliveries: c.Deliveries}
		_, _ = fmt.Sscanf(c.SecretOwner, "%d:%d", &files.UID, &files.GID)
		if len(files.memory()) == 0 {
			continue
		}
		given := ctx
		if r.consumer != nil {
			// Whoever had the files checked now did not deploy the Stack.
			given = sharedvalues.WithConsumer(platform.WithUser(ctx, platform.User{}), *r.consumer)
		}
		if x.files, err = m.stackFiles(given, files); err != nil {
			x.files, x.problem, x.remove = nil, clipped(err.Error(), 300), r.revoked && sharedvalues.Waiting(err)
		} else {
			x.digest, x.sensitive = agentprotocol.Digest(x.files), everyPath(x.files)
		}
		add(r.server, folder, x)
	}
	return servers, nil
}

// Folders are where a Server's agent keeps files with secrets, as it last
// said.
func (m *Module) Folders(ctx context.Context, server string) ([]string, error) {
	rows, err := m.DB.Query(tenant.AsPlatform(ctx), `SELECT path FROM config_deliveries WHERE server_id=$1 AND path<>'' UNION SELECT path FROM secret_stack_files WHERE server_id=$1 AND path<>''`, server)
	if err != nil {
		return nil, err
	}
	list, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return list, err
}
