package databases

import (
	"context"
	"strings"

	"wemanageit/internal/platform"
)

// Found is a database a container runs.
type Found struct {
	Engine    string
	Container string
	Image     string
	Project   string
	// Host and Port are where Core first tries it: the server's loopback
	// through its agent when the port is published, else the container's
	// own address.
	Host         string
	Port         int
	ThroughAgent bool
}

// imageName is an image's repository without registry, tag or digest,
// in lower case: "docker.io/library/postgres:18" is "library/postgres".
func imageName(image string) string {
	s := strings.ToLower(image)
	if i := strings.Index(s, "@"); i >= 0 {
		s = s[:i]
	}
	if i := strings.LastIndex(s, ":"); i > strings.LastIndex(s, "/") {
		s = s[:i]
	}
	if parts := strings.SplitN(s, "/", 2); len(parts) == 2 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		s = parts[1]
	}
	return s
}

// tools are images named like a database that are not one.
var tools = []string{"exporter", "insight", "commander", "admin", "operator", "sentinel", "backup", "bouncer", "proxy", "pgbackrest", "dump"}

// engineOf says which engine an image runs, or "".
func engineOf(image string) string {
	name := imageName(image)
	last := name[strings.LastIndex(name, "/")+1:]
	for _, t := range tools {
		if strings.Contains(last, t) {
			return ""
		}
	}
	switch {
	case strings.Contains(last, "postgres") || strings.Contains(last, "postgis") || strings.Contains(last, "timescaledb") || strings.Contains(last, "pgvector"):
		return "postgres"
	case strings.Contains(last, "valkey"):
		return "valkey"
	case strings.Contains(last, "redis"):
		return "redis"
	}
	return ""
}

// classify reads a container (docker /containers/json) and says whether
// it runs a database Core knows: by image, and by its default port when the
// container lists ports at all.
func classify(row map[string]any) (Found, bool) {
	image, _ := row["Image"].(string)
	engine := engineOf(image)
	if engine == "" {
		return Found{}, false
	}
	f := Found{Engine: engine, Image: image, Container: containerName(row), Port: defaultPort(engine)}
	if labels, ok := row["Labels"].(map[string]any); ok {
		f.Project, _ = labels["com.docker.compose.project"].(string)
	}
	ports, _ := row["Ports"].([]any)
	listed := false
	for _, p := range ports {
		pm, _ := p.(map[string]any)
		priv, _ := pm["PrivatePort"].(float64)
		if int(priv) != f.Port {
			continue
		}
		listed = true
		if pub, _ := pm["PublicPort"].(float64); pub > 0 {
			f.Host, f.Port, f.ThroughAgent = "127.0.0.1", int(pub), true
			break
		}
	}
	if len(ports) > 0 && !listed {
		return Found{}, false
	}
	if !f.ThroughAgent {
		if ns, ok := row["NetworkSettings"].(map[string]any); ok {
			nets, _ := ns["Networks"].(map[string]any)
			for _, v := range nets {
				vm, _ := v.(map[string]any)
				if ip, _ := vm["IPAddress"].(string); ip != "" {
					f.Host = ip
					break
				}
			}
		}
	}
	return f, f.Container != ""
}

func containerName(row map[string]any) string {
	if names, ok := row["Names"].([]any); ok && len(names) > 0 {
		n, _ := names[0].(string)
		return strings.TrimPrefix(n, "/")
	}
	return ""
}

// Discover lists every Docker server's containers once and records the
// databases they run: new ones as found, not monitored; ones no longer
// there as gone. A server that cannot be listed keeps its instances as
// they were.
func (m *Module) Discover(ctx context.Context) error {
	if m.Containers == nil {
		return nil
	}
	rows, err := m.DB.Query(ctx, `SELECT e.id::text,COALESCE(a.id IS NOT NULL OR e.endpoint LIKE 'agent://%',false) FROM environments e LEFT JOIN agents a ON a.id=e.id
 WHERE e.kind<>'kubernetes' AND COALESCE(a.approved,true) AND NOT COALESCE(a.revoked,false)`)
	if err != nil {
		return err
	}
	type env struct {
		id    string
		agent bool
	}
	var envs []env
	for rows.Next() {
		var e env
		if rows.Scan(&e.id, &e.agent) == nil {
			envs = append(envs, e)
		}
	}
	rows.Close()
	for _, e := range envs {
		lctx, cancel := context.WithTimeout(ctx, 10e9)
		list, err := m.Containers(lctx, e.id)
		cancel()
		if err != nil {
			continue
		}
		seen := []string{}
		for _, row := range list {
			f, ok := classify(row)
			if !ok {
				continue
			}
			if !e.agent {
				f.ThroughAgent = false
			}
			seen = append(seen, f.Container)
			if _, err := m.DB.Exec(ctx, `INSERT INTO database_instances(id,name,engine,source,environment_id,container,image,stack_id,host,port,through_agent,allow_private,seen_at)
 VALUES($1,$2,$3,'discovered',$4,$2,$5,COALESCE((SELECT id::text FROM stacks WHERE environment_id::text=$4 AND name=$6 LIMIT 1),''),$7,$8,$9,true,now())
 ON CONFLICT(environment_id,container) WHERE source='discovered' DO UPDATE SET image=EXCLUDED.image,stack_id=EXCLUDED.stack_id,seen_at=now(),gone=false,
 engine=CASE WHEN database_instances.password='' THEN EXCLUDED.engine ELSE database_instances.engine END`,
				platform.ID(), f.Container, f.Engine, e.id, f.Image, f.Project, f.Host, f.Port, f.ThroughAgent); err != nil {
				return err
			}
		}
		if _, err := m.DB.Exec(ctx, `UPDATE database_instances SET gone=true WHERE source='discovered' AND environment_id=$1 AND NOT container=ANY($2) AND NOT gone`, e.id, seen); err != nil {
			return err
		}
	}
	return nil
}
