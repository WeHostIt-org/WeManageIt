package pgmaint

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/selfupgrade"
)

// Image is the PostgreSQL image with pgvector that Core moves its bundled
// database to. WMI_POSTGRES_IMAGE overrides it (a mirror, say).
const Image = "pgvector/pgvector:0.8.6-pg18-bookworm"

// TargetImage is the image to move to.
func TargetImage() string {
	if v := strings.TrimSpace(os.Getenv("WMI_POSTGRES_IMAGE")); v != "" {
		return v
	}
	return Image
}

const switchSchema = `CREATE TABLE IF NOT EXISTS core_postgres_switch (
 id int PRIMARY KEY DEFAULT 1 CHECK (id = 1),
 version text NOT NULL,
 container text NOT NULL DEFAULT '',
 from_image text NOT NULL DEFAULT '',
 to_image text NOT NULL DEFAULT '',
 status text NOT NULL CHECK (status IN ('switched','failed')),
 detail text NOT NULL DEFAULT '',
 config_hash text NOT NULL DEFAULT '',
 at timestamptz NOT NULL DEFAULT now()
)`

// Database is Core's bundled database container, found through Docker.
type Database struct {
	ID, Name string
	// Image is the reference it was created from; ImageID what it runs.
	Image, ImageID string
	// ConfigHash is Compose's hash of the service's configuration.
	ConfigHash string
}

type inspected struct {
	ID     string `json:"Id"`
	Name   string
	Image  string
	Config struct {
		Image  string
		Labels map[string]string
	}
	Mounts []struct{ Type, Name, Source, Destination string }
}

func inspect(ctx context.Context, e *containers.Engine, id string) (inspected, error) {
	var in inspected
	b, err := e.Call(ctx, "GET", "/containers/"+url.PathEscape(id)+"/json", nil)
	if err == nil {
		err = json.Unmarshal(b, &in)
	}
	in.Name = strings.TrimPrefix(in.Name, "/")
	return in, err
}

// officialPostgres18 reports whether image is the official postgres image
// at major version 18, such as postgres:18-alpine.
func officialPostgres18(image string) bool {
	repo := selfupgrade.Repository(image)
	if repo != "postgres" && repo != "library/postgres" && repo != "docker.io/library/postgres" {
		return false
	}
	return strings.HasPrefix(selfupgrade.Tag(image), "18")
}

// Engine opens the Docker engine on socket.
func Engine(ctx context.Context, socket string) (*containers.Engine, error) {
	return containers.NewEngine(ctx, environments.Environment{Name: "Core", Endpoint: "unix://" + socket}, nil)
}

// FindDatabase finds the container running Core's database: in Core's
// Compose project, on the official postgres 18 image, and either sharing
// the volume Core reaches its socket through (host is a directory) or
// named after host as a Compose service. It returns why not otherwise.
func FindDatabase(ctx context.Context, e *containers.Engine, self, host string) (*Database, string, error) {
	own, err := inspect(ctx, e, self)
	if err != nil {
		return nil, "", err
	}
	project := own.Config.Labels["com.docker.compose.project"]
	if project == "" {
		return nil, "Core does not run from Docker Compose", nil
	}
	socketVolume := ""
	for _, m := range own.Mounts {
		if strings.HasPrefix(host, "/") && m.Type == "volume" && m.Destination == strings.TrimRight(host, "/") {
			socketVolume = m.Name
		}
	}
	filter, _ := json.Marshal(map[string][]string{"label": {"com.docker.compose.project=" + project}})
	b, err := e.Call(ctx, "GET", "/containers/json?all=true&filters="+url.QueryEscape(string(filter)), nil)
	if err != nil {
		return nil, "", err
	}
	var list []struct {
		ID     string `json:"Id"`
		Labels map[string]string
		Mounts []struct{ Type, Name string }
	}
	if err = json.Unmarshal(b, &list); err != nil {
		return nil, "", err
	}
	var found []string
	for _, c := range list {
		if c.ID == own.ID {
			continue
		}
		match := c.Labels["com.docker.compose.service"] == host
		for _, m := range c.Mounts {
			if socketVolume != "" && m.Type == "volume" && m.Name == socketVolume {
				match = true
			}
		}
		if match {
			found = append(found, c.ID)
		}
	}
	if len(found) != 1 {
		return nil, fmt.Sprintf("Core's database container was not found in Compose project %s (%d candidates)", project, len(found)), nil
	}
	in, err := inspect(ctx, e, found[0])
	if err != nil {
		return nil, "", err
	}
	d := &Database{ID: in.ID, Name: in.Name, Image: in.Config.Image, ImageID: in.Image, ConfigHash: in.Config.Labels["com.docker.compose.config-hash"]}
	return d, "", nil
}

// PullProgress is a pull's progress so far.
type PullProgress struct {
	BytesDone, BytesTotal int64
}

// Pull pulls image, reporting downloaded bytes over every layer whose
// size Docker has announced.
func Pull(ctx context.Context, e *containers.Engine, image string, report func(PullProgress)) error {
	req, err := http.NewRequestWithContext(ctx, "POST", e.Base+e.Prefix+"/images/create?fromImage="+url.QueryEscape(image), nil)
	if err != nil {
		return err
	}
	client := *e.HTTP
	client.Timeout = 0
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("Cannot connect to Docker: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		var msg struct{ Message string }
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		_ = json.Unmarshal(b, &msg)
		return fmt.Errorf("The pull of %s failed: %s", image, strings.TrimSpace(msg.Message))
	}
	return readPull(res.Body, image, report)
}

// readPull follows Docker's pull stream.
func readPull(r io.Reader, image string, report func(PullProgress)) error {
	type layer struct{ done, total int64 }
	layers := map[string]*layer{}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	last := time.Time{}
	for scanner.Scan() {
		var ev struct {
			ID, Status, Error string
			ProgressDetail    struct{ Current, Total int64 } `json:"progressDetail"`
		}
		if json.Unmarshal(scanner.Bytes(), &ev) != nil {
			continue
		}
		if ev.Error != "" {
			return fmt.Errorf("The pull of %s failed: %s", image, ev.Error)
		}
		if ev.ID == "" {
			continue
		}
		l := layers[ev.ID]
		if l == nil {
			l = &layer{}
			layers[ev.ID] = l
		}
		switch {
		case ev.Status == "Downloading" && ev.ProgressDetail.Total > 0:
			l.done, l.total = ev.ProgressDetail.Current, ev.ProgressDetail.Total
		case ev.Status == "Download complete" || ev.Status == "Pull complete" || ev.Status == "Already exists":
			l.done = l.total
		default:
			continue
		}
		if time.Since(last) < 500*time.Millisecond {
			continue
		}
		last = time.Now()
		var p PullProgress
		for _, l := range layers {
			p.BytesDone += l.done
			p.BytesTotal += l.total
		}
		report(p)
	}
	return scanner.Err()
}

// lastSwitch is the last recorded attempt.
type lastSwitch struct {
	Version, Status, Detail, ConfigHash, ToImage string
}

func readSwitch(ctx context.Context, db *pgxpool.Pool) (*lastSwitch, error) {
	if err := ensure(ctx, db, switchSchema); err != nil {
		return nil, err
	}
	var s lastSwitch
	err := db.QueryRow(ctx, `SELECT version,status,detail,config_hash,to_image FROM core_postgres_switch`).Scan(&s.Version, &s.Status, &s.Detail, &s.ConfigHash, &s.ToImage)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &s, err
}

func writeSwitch(ctx context.Context, db *pgxpool.Pool, version string, d *Database, to, status, detail, hash string) error {
	_, err := db.Exec(ctx, `INSERT INTO core_postgres_switch (id,version,container,from_image,to_image,status,detail,config_hash) VALUES (1,$1,$2,$3,$4,$5,$6,$7)
 ON CONFLICT (id) DO UPDATE SET version=EXCLUDED.version, container=EXCLUDED.container, from_image=EXCLUDED.from_image, to_image=EXCLUDED.to_image,
   status=EXCLUDED.status, detail=EXCLUDED.detail, config_hash=EXCLUDED.config_hash, at=now()`, version, d.Name, d.Image, to, status, detail, hash)
	return err
}

// Notice is shown in Settings → Versions after Core moved its database
// container: the Compose file still names the old image until the db
// service is recreated from a changed file.
type Notice struct {
	Container string `json:"container"`
	Image     string `json:"image"`
	FileImage string `json:"fileImage"`
}

// ComposeNotice reports whether the notice applies: the last switch
// succeeded and the database container still carries the Compose
// configuration hash it had then.
func ComposeNotice(ctx context.Context, db *pgxpool.Pool, socket, host string) (*Notice, error) {
	var s lastSwitch
	var from string
	err := db.QueryRow(ctx, `SELECT status,config_hash,to_image,from_image FROM core_postgres_switch`).Scan(&s.Status, &s.ConfigHash, &s.ToImage, &from)
	if err != nil || s.Status != "switched" || s.ConfigHash == "" {
		return nil, nil
	}
	self := selfupgrade.OwnContainer()
	if self == "" {
		return nil, nil
	}
	e, err := Engine(ctx, socket)
	if err != nil {
		return nil, err
	}
	defer e.Close()
	d, _, err := FindDatabase(ctx, e, self, host)
	if err != nil || d == nil || d.ConfigHash != s.ConfigHash {
		return nil, err
	}
	return &Notice{Container: d.Name, Image: s.ToImage, FileImage: from}, nil
}

// SwitchStatus is what Core last did to its database container, for
// Settings → Versions.
type SwitchStatus struct {
	// Status is switched or failed.
	Status string    `json:"status"`
	Image  string    `json:"image"`
	From   string    `json:"from"`
	Detail string    `json:"detail"`
	At     time.Time `json:"at"`
	// Notice: the Compose file still names the previous image.
	Notice *Notice `json:"notice"`
}

// Status reads the last switch, if any. socket and host find the database
// container for the notice.
func Status(ctx context.Context, db *pgxpool.Pool, socket, host string) (*SwitchStatus, error) {
	var s SwitchStatus
	err := db.QueryRow(ctx, `SELECT status,to_image,from_image,detail,at FROM core_postgres_switch`).Scan(&s.Status, &s.Image, &s.From, &s.Detail, &s.At)
	if err != nil {
		// No switch yet, or not even its table.
		return nil, nil
	}
	if s.Status == "switched" {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		s.Notice, _ = ComposeNotice(ctx, db, socket, host)
	}
	return &s, nil
}
