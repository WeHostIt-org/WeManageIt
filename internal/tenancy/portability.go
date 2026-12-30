package tenancy

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"gopkg.in/yaml.v3"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/tenant"
	"wemanageit/internal/version"
)

// A tenant's data as a whole (docs/TENANTS.md "A Tenant's Data"): which
// rows are its, how a copy of them is written, and how the copy is signed.
// exports.go keeps the copies, erase.go deletes the rows and imports.go
// makes a tenant from a copy.

// portabilityTables hold the copies (as parts, so that any Core of the
// install serves them and none is a file on a disk), the signed reports of
// erasures, and each tenant's health (health.go).
const portabilityTables = `
ALTER TABLE tenants ADD COLUMN IF NOT EXISTS erased_at timestamptz;
CREATE TABLE IF NOT EXISTS tenant_health(
 tenant_id bigint PRIMARY KEY REFERENCES tenants(id) ON DELETE CASCADE,
 score integer NOT NULL CHECK(score BETWEEN 0 AND 100),
 findings jsonb NOT NULL DEFAULT '[]',
 checked_at timestamptz NOT NULL DEFAULT now());
CREATE TABLE IF NOT EXISTS tenant_exports(
 id uuid PRIMARY KEY,
 tenant_id bigint REFERENCES tenants(id) ON DELETE CASCADE,
 kind text NOT NULL CHECK(kind IN ('full','activity','import')),
 status text NOT NULL DEFAULT 'running' CHECK(status IN ('running','ready','failed')),
 problem text NOT NULL DEFAULT '',
 from_day date, to_day date,
 tables integer NOT NULL DEFAULT 0, records bigint NOT NULL DEFAULT 0, files integer NOT NULL DEFAULT 0, size bigint NOT NULL DEFAULT 0,
 sha256 text NOT NULL DEFAULT '',
 by_platform boolean NOT NULL DEFAULT false,
 created_by text NOT NULL, created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz NOT NULL,
 CHECK((kind='import')=(tenant_id IS NULL)));
CREATE INDEX IF NOT EXISTS tenant_exports_tenant ON tenant_exports(tenant_id,created_at);
CREATE UNIQUE INDEX IF NOT EXISTS tenant_exports_running ON tenant_exports(tenant_id,kind) WHERE status='running';
CREATE TABLE IF NOT EXISTS tenant_export_parts(
 export_id uuid NOT NULL REFERENCES tenant_exports(id) ON DELETE CASCADE,
 part integer NOT NULL, data bytea NOT NULL,
 PRIMARY KEY(export_id,part));
CREATE TABLE IF NOT EXISTS tenant_erasures(
 tenant_id bigint PRIMARY KEY REFERENCES tenants(id) ON DELETE RESTRICT,
 status text NOT NULL DEFAULT 'running' CHECK(status IN ('running','done','failed')),
 problem text NOT NULL DEFAULT '',
 report text NOT NULL DEFAULT '', signature text NOT NULL DEFAULT '', public_key text NOT NULL DEFAULT '',
 started_by text NOT NULL, started_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(), finished_at timestamptz);
`

// ownedColumn is a column of a table with a tenant's rows.
type ownedColumn struct {
	Name, Type string
	Nullable   bool
	// Made is a value the database computes.
	Made bool
}

// ownedTable is a table whose rows each belong to one tenant.
type ownedTable struct {
	Name    string
	Columns []ownedColumn
}

func (t ownedTable) column(name string) (ownedColumn, bool) {
	for _, c := range t.Columns {
		if c.Name == name {
			return c, true
		}
	}
	return ownedColumn{}, false
}

// ownedTables reads the tables with a tenant column from the catalog, so a
// table added later is never forgotten: neither in an export nor, worse, in
// an erasure.
func ownedTables(ctx context.Context, q querier) ([]ownedTable, error) {
	rows, err := q.Query(ctx, `SELECT c.relname::text,a.attname::text,format_type(a.atttypid,a.atttypmod),NOT a.attnotnull,a.attgenerated<>''
 FROM pg_class c JOIN pg_attribute a ON a.attrelid=c.oid AND a.attnum>0 AND NOT a.attisdropped
 WHERE c.relnamespace=current_schema()::regnamespace AND c.relkind IN ('r','p') AND NOT c.relispartition
 AND EXISTS(SELECT 1 FROM pg_attribute x WHERE x.attrelid=c.oid AND x.attname='`+Column+`' AND x.atttypid='bigint'::regtype AND NOT x.attisdropped)
 ORDER BY c.relname,a.attnum`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ownedTable{}
	for rows.Next() {
		var name string
		var c ownedColumn
		if err := rows.Scan(&name, &c.Name, &c.Type, &c.Nullable, &c.Made); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].Name != name {
			out = append(out, ownedTable{Name: name})
		}
		t := &out[len(out)-1]
		t.Columns = append(t.Columns, c)
	}
	return out, rows.Err()
}

// countOwned counts tenant id's rows in each of tables, leaving out those
// with none.
func countOwned(ctx context.Context, q interface {
	SendBatch(context.Context, *pgx.Batch) pgx.BatchResults
}, tables []ownedTable, id tenant.ID) (map[string]int64, error) {
	b := &pgx.Batch{}
	for _, t := range tables {
		b.Queue(`SELECT count(*) FROM `+pgx.Identifier{t.Name}.Sanitize()+` WHERE `+Column+`=$1`, int64(id))
	}
	res := q.SendBatch(ctx, b)
	defer res.Close()
	out := map[string]int64{}
	for _, t := range tables {
		var n int64
		if err := res.QueryRow().Scan(&n); err != nil {
			return nil, fmt.Errorf("%s: %w", t.Name, err)
		}
		if n > 0 {
			out[t.Name] = n
		}
	}
	return out, res.Close()
}

// notExported are tables with a tenant's rows that a copy leaves out: keys,
// sign-ins, what Core works out again, and the platform's own notes about
// the tenant.
var notExported = map[string]bool{
	"tenant_data_keys": true, "tenant_sessions": true, "tenant_domain_sessions": true, "tenant_password_checks": true,
	"tenant_exports": true, "tenant_erasures": true, "tenant_health": true,
	"tenant_billing_links": true, "tenant_billing_signals": true, "tenant_billing_events": true,
	"search_docs": true, "search_blind": true, "agent_keys": true, "agent_certificates": true, "job_masks": true,
	"flow_binary_blobs": true,
}

// secretColumn names columns that hold a secret, a digest of one or
// something sealed; withheldName the same inside JSON values.
var (
	secretColumn = regexp.MustCompile(`(?i)(secret|password|passphrase|token|digest|sealed|wrapped|credential|private|cookie|otp|(^|_)salt(_|$)|cipher|session_id)`)
	withheldName = regexp.MustCompile(`(?i)(secret|password|passphrase|passwd|token|api[_-]?key|credential|private[_-]?key|authorization|cookie|community)`)
	base64Shape  = regexp.MustCompile(`^[A-Za-z0-9+/]{38,}={0,2}$`)
)

// sealedText reports whether s is something Core sealed: bound to a
// purpose, or an older value the vault opens.
func (m *Module) sealedText(s string) bool {
	if strings.HasPrefix(s, "v2:") {
		return true
	}
	if m.Open == nil || !base64Shape.MatchString(s) {
		return false
	}
	_, err := m.Open(s)
	return err == nil
}

// withoutSecrets returns v without secret values, and how many it took out.
func (m *Module) withoutSecrets(v any) (any, int) {
	switch t := v.(type) {
	case map[string]any:
		n := 0
		for k, x := range t {
			if s, ok := x.(string); ok && s != "" && withheldName.MatchString(k) {
				t[k] = ""
				n++
				continue
			}
			c, took := m.withoutSecrets(x)
			t[k], n = c, n+took
		}
		return t, n
	case []any:
		n := 0
		for i, x := range t {
			c, took := m.withoutSecrets(x)
			t[i], n = c, n+took
		}
		return t, n
	case string:
		if m.sealedText(t) {
			return "", 1
		}
	}
	return v, 0
}

// Copied describes a table in a copy.
type Copied struct {
	Name    string `json:"name"`
	Records int64  `json:"records"`
	// LeftOut are the columns with secrets, which the copy has not.
	LeftOut []string `json:"leftOut,omitempty"`
}

// CopiedFile is a file of a copy, by its path in it.
type CopiedFile struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

// Manifest is manifest.json, which a copy's signature covers: with the
// digest of every other file it vouches for all of them.
type Manifest struct {
	Format  string    `json:"format"`
	MadeAt  time.Time `json:"madeAt"`
	MadeBy  string    `json:"madeBy"`
	Version string    `json:"version"`
	Tenant  struct {
		ID   int64  `json:"id"`
		Slug string `json:"slug"`
		Name string `json:"name"`
	} `json:"tenant"`
	// From and To are the days an activity export covers.
	From    string       `json:"from,omitempty"`
	To      string       `json:"to,omitempty"`
	Tables  []Copied     `json:"tables,omitempty"`
	Records int64        `json:"records"`
	Secrets int          `json:"secretsLeftOut"`
	Files   []CopiedFile `json:"files"`
}

const (
	fullFormat     = "wemanageit.tenant/2"
	activityFormat = "wemanageit.tenant-activity/1"
	signedPrefix   = "wemanageit-tenant-data\n"
)

// Signature is signature.json, and what an erasure's report is signed with.
type Signature struct {
	Algorithm string `json:"algorithm"`
	PublicKey string `json:"publicKey"`
	Signature string `json:"signature"`
	// Covers says what was signed.
	Covers string `json:"covers"`
}

// sign signs b as this install.
func (m *Module) sign(b []byte, covers string) (Signature, error) {
	if len(m.SigningSeed) != ed25519.SeedSize {
		return Signature{}, errors.New("this Core has no key to sign with")
	}
	k := ed25519.NewKeyFromSeed(m.SigningSeed)
	return Signature{Algorithm: "Ed25519", PublicKey: base64.StdEncoding.EncodeToString(k.Public().(ed25519.PublicKey)),
		Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(k, append([]byte(signedPrefix), b...))), Covers: covers}, nil
}

// VerifySigned checks b against a signature this or another install made.
func VerifySigned(b []byte, s Signature) bool {
	key, err := base64.StdEncoding.DecodeString(s.PublicKey)
	sig, err2 := base64.StdEncoding.DecodeString(s.Signature)
	return err == nil && err2 == nil && len(key) == ed25519.PublicKeySize && ed25519.Verify(ed25519.PublicKey(key), append([]byte(signedPrefix), b...), sig)
}

// copyWriter writes a copy's zip and keeps the manifest.
type copyWriter struct {
	z   *zip.Writer
	man Manifest
	has map[string]bool
}

func (c *copyWriter) open(path string) (io.Writer, func() error, error) {
	w, err := c.z.CreateHeader(&zip.FileHeader{Name: path, Method: zip.Deflate, Modified: c.man.MadeAt})
	if err != nil {
		return nil, nil, err
	}
	h := sha256.New()
	n := &counter{w: io.MultiWriter(w, h)}
	return n, func() error {
		c.man.Files = append(c.man.Files, CopiedFile{Path: path, SHA256: hex.EncodeToString(h.Sum(nil)), Size: n.n})
		return nil
	}, nil
}

func (c *copyWriter) write(path string, b []byte) error {
	w, done, err := c.open(path)
	if err != nil {
		return err
	}
	if _, err = w.Write(b); err != nil {
		return err
	}
	return done()
}

// blob writes a stored file under its digest, once, and returns its path.
func (c *copyWriter) blob(b []byte) (string, error) {
	sum := sha256.Sum256(b)
	path := "files/" + hex.EncodeToString(sum[:])
	if c.has[path] {
		return path, nil
	}
	c.has[path] = true
	return path, c.write(path, b)
}

type counter struct {
	w io.Writer
	n int64
}

func (c *counter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

// finish writes the manifest and its signature.
func (m *Module) finish(c *copyWriter) error {
	sort.Slice(c.man.Files, func(i, j int) bool { return c.man.Files[i].Path < c.man.Files[j].Path })
	b, err := json.MarshalIndent(c.man, "", "  ")
	if err != nil {
		return err
	}
	s, err := m.sign(b, "manifest.json")
	if err != nil {
		return err
	}
	sb, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	for _, f := range []struct {
		name string
		b    []byte
	}{{"manifest.json", b}, {"signature.json", append(sb, '\n')}} {
		w, err := c.z.Create(f.name)
		if err != nil {
			return err
		}
		if _, err = w.Write(f.b); err != nil {
			return err
		}
	}
	return c.z.Close()
}

const copyReadMe = `A copy of one WeManageIt tenant.

tenant.yaml      Its settings, to read: details, security policy, members, roles.
data/*.jsonl     Its records, one JSON object per line, one file per table.
stacks/*.yaml    The Compose files of its Stacks.
files/*          Its uploaded files, named by their SHA-256. A record names one
                 as {"$file": "files/..."}.
manifest.json    What the copy holds, with the SHA-256 of every other file.
signature.json   An Ed25519 signature of the bytes "wemanageit-tenant-data",
                 a line feed, and manifest.json as it is here.

Not in the copy: the values of stored secrets, passwords, tokens and keys
(manifest.json lists the columns), its logs and metrics (Usage has their own
download), and what is inside the containers and volumes on its servers.
Text somebody typed into a page, a Flow or another field is kept as typed.
`

const activityReadMe = `The Activity of one WeManageIt tenant.

activity.jsonl   One JSON object per line, oldest first.
manifest.json    The period and the number of records, with the SHA-256 of
                 activity.jsonl.
signature.json   An Ed25519 signature of the bytes "wemanageit-tenant-data",
                 a line feed, and manifest.json as it is here.
`

func (m *Module) newCopy(ctx context.Context, tx pgx.Tx, w io.Writer, id tenant.ID, format, by string) (*copyWriter, error) {
	c := &copyWriter{z: zip.NewWriter(w), has: map[string]bool{}}
	c.man.Format, c.man.MadeAt, c.man.MadeBy, c.man.Version = format, time.Now().UTC().Truncate(time.Second), by, version.Version
	c.man.Tenant.ID = int64(id)
	return c, tx.QueryRow(ctx, `SELECT slug,name FROM tenants WHERE id=$1 AND id<>1`, int64(id)).Scan(&c.man.Tenant.Slug, &c.man.Tenant.Name)
}

// writeActivity writes a tenant's Activity of the days from and to.
func (m *Module) writeActivity(ctx context.Context, tx pgx.Tx, w io.Writer, id tenant.ID, by string, from, to time.Time) (Manifest, error) {
	c, err := m.newCopy(ctx, tx, w, id, activityFormat, by)
	if err != nil {
		return Manifest{}, err
	}
	c.man.From, c.man.To = from.Format(time.DateOnly), to.Format(time.DateOnly)
	if err = c.write("README.txt", []byte(activityReadMe)); err != nil {
		return Manifest{}, err
	}
	out, done, err := c.open("activity.jsonl")
	if err != nil {
		return Manifest{}, err
	}
	rows, err := tx.Query(ctx, `SELECT id,created_at,COALESCE(actor,''),action,resource,outcome,details FROM audit WHERE tenant_id=$1 AND tenant_id<>1 AND created_at>=$2 AND created_at<$3 ORDER BY id`,
		int64(id), from, to.AddDate(0, 0, 1))
	if err != nil {
		return Manifest{}, err
	}
	defer rows.Close()
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	for rows.Next() {
		var e Event
		var details []byte
		if err = rows.Scan(&e.ID, &e.At, &e.Actor, &e.Action, &e.Resource, &e.Outcome, &details); err != nil {
			return Manifest{}, err
		}
		if len(details) > 0 {
			e.Details = json.RawMessage(details)
		}
		if err = enc.Encode(e); err != nil {
			return Manifest{}, err
		}
		c.man.Records++
	}
	if err = rows.Err(); err != nil {
		return Manifest{}, err
	}
	if err = done(); err != nil {
		return Manifest{}, err
	}
	return c.man, m.finish(c)
}

// writeCopy writes everything of tenant id but its secrets.
func (m *Module) writeCopy(ctx context.Context, tx pgx.Tx, w io.Writer, id tenant.ID, by string) (Manifest, error) {
	c, err := m.newCopy(ctx, tx, w, id, fullFormat, by)
	if err != nil {
		return Manifest{}, err
	}
	if err = c.write("README.txt", []byte(copyReadMe)); err != nil {
		return Manifest{}, err
	}
	summary, err := m.summary(ctx, tx, id)
	if err != nil {
		return Manifest{}, err
	}
	if err = c.write("tenant.yaml", summary); err != nil {
		return Manifest{}, err
	}
	tables, err := ownedTables(ctx, tx)
	if err != nil {
		return Manifest{}, err
	}
	counts, err := countOwned(ctx, tx, tables, id)
	if err != nil {
		return Manifest{}, err
	}
	for _, t := range tables {
		if counts[t.Name] == 0 || notExported[t.Name] {
			continue
		}
		if err = m.copyTable(ctx, tx, c, t, id); err != nil {
			return Manifest{}, fmt.Errorf("%s: %w", t.Name, err)
		}
	}
	// Whom its records name: the members, and who its groups hold.
	for _, q := range [][2]string{
		{"members", `SELECT u.id,u.username,u.display_name,COALESCE(u.email,'') AS email,x.role,x.added_at,x.removed_at FROM tenant_members x JOIN users u ON u.id=x.user_id WHERE x.tenant_id=$1 ORDER BY x.added_at,u.id`},
		{"tenant_group_members", `SELECT g.group_id,g.user_id FROM tenant_group_members g JOIN tenant_groups x ON x.id=g.group_id WHERE x.tenant_id=$1 ORDER BY 1,2`},
	} {
		rows, err := tx.Query(ctx, `SELECT to_jsonb(x) FROM (`+q[1]+`) x`, int64(id))
		if err != nil {
			return Manifest{}, err
		}
		lines, err := pgx.CollectRows(rows, pgx.RowTo[json.RawMessage])
		if err != nil {
			return Manifest{}, err
		}
		if len(lines) == 0 {
			continue
		}
		var b bytes.Buffer
		for _, l := range lines {
			b.Write(l)
			b.WriteByte('\n')
		}
		if err = c.write("data/"+q[0]+".jsonl", b.Bytes()); err != nil {
			return Manifest{}, err
		}
		c.man.Records += int64(len(lines))
		c.man.Tables = append(c.man.Tables, Copied{Name: q[0], Records: int64(len(lines))})
	}
	if err = m.copyStacks(ctx, tx, c, id); err != nil {
		return Manifest{}, err
	}
	return c.man, m.finish(c)
}

// copyTable writes tenant id's rows of one table, and the files in them.
func (m *Module) copyTable(ctx context.Context, tx pgx.Tx, c *copyWriter, t ownedTable, id tenant.ID) error {
	about := Copied{Name: t.Name}
	plain, blobs := []string{}, []string{}
	for _, col := range t.Columns {
		switch {
		case col.Name == Column || col.Made || col.Type == "tsvector":
		case secretColumn.MatchString(col.Name) || t.Name == "tenant_secrets" && col.Name == "value":
			about.LeftOut = append(about.LeftOut, col.Name)
		case col.Type == "bytea":
			blobs = append(blobs, col.Name)
		default:
			plain = append(plain, "t."+pgx.Identifier{col.Name}.Sanitize())
		}
	}
	sql := `SELECT (SELECT to_jsonb(x) FROM (SELECT ` + strings.Join(plain, ",") + `) x)`
	for _, b := range blobs {
		sql += ",t." + pgx.Identifier{b}.Sanitize()
	}
	rows, err := tx.Query(ctx, sql+` FROM `+pgx.Identifier{t.Name}.Sanitize()+` t WHERE t.`+Column+`=$1`, int64(id))
	if err != nil {
		return err
	}
	defer rows.Close()
	// A zip holds one open entry at a time: the records of a table with
	// files wait in memory, without the files, until its files are written.
	path := "data/" + t.Name + ".jsonl"
	var held bytes.Buffer
	var out io.Writer = &held
	done := func() error { return c.write(path, held.Bytes()) }
	if len(blobs) == 0 {
		if out, done, err = c.open(path); err != nil {
			return err
		}
	}
	enc := json.NewEncoder(out)
	enc.SetEscapeHTML(false)
	files := make([][]byte, len(blobs))
	var raw []byte
	dest := []any{&raw}
	for i := range files {
		dest = append(dest, &files[i])
	}
	for rows.Next() {
		if err = rows.Scan(dest...); err != nil {
			return err
		}
		var row map[string]any
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		if err = d.Decode(&row); err != nil {
			return err
		}
		for k, v := range row {
			if k == "definition" && t.Name == "stacks" {
				row[k] = "" // stacks/ has the file
				continue
			}
			x, took := m.withoutSecrets(v)
			row[k], c.man.Secrets = x, c.man.Secrets+took
		}
		for i, b := range files {
			if b == nil {
				row[blobs[i]] = nil
				continue
			}
			p, err := c.blob(b)
			if err != nil {
				return err
			}
			row[blobs[i]] = map[string]string{"$file": p}
		}
		if err = enc.Encode(row); err != nil {
			return err
		}
		about.Records++
	}
	if err = rows.Err(); err != nil {
		return err
	}
	c.man.Tables, c.man.Records = append(c.man.Tables, about), c.man.Records+about.Records
	return done()
}

// copyStacks writes the Compose files of a tenant's Stacks, whose
// environment values with a secret's name are left empty.
func (m *Module) copyStacks(ctx context.Context, tx pgx.Tx, c *copyWriter, id tenant.ID) error {
	if m.Open == nil {
		return nil
	}
	rows, err := tx.Query(ctx, `SELECT s.name,e.name,s.definition FROM stacks s JOIN environments e ON e.id=s.environment_id WHERE s.tenant_id=$1 AND s.definition<>'' ORDER BY s.name,e.name`, int64(id))
	if err != nil {
		return err
	}
	type stack struct{ Name, Server, Definition string }
	list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[stack])
	if err != nil {
		return err
	}
	safe := regexp.MustCompile(`[^A-Za-z0-9._-]+`)
	for _, s := range list {
		def, err := m.Open(s.Definition)
		if err != nil {
			return fmt.Errorf("the Stack %s could not be opened: %w", s.Name, err)
		}
		clean, took := composeWithoutSecrets(def)
		c.man.Secrets += took
		if err = c.write("stacks/"+strings.Trim(safe.ReplaceAllString(s.Server+"-"+s.Name, "_"), ".")+".yaml", []byte(clean)); err != nil {
			return err
		}
	}
	return nil
}

// composeWithoutSecrets empties the environment values with a secret's
// name, keeping the rest of the file as it is written. A file that is not
// YAML is left out as a whole.
func composeWithoutSecrets(def string) (string, int) {
	var doc yaml.Node
	if yaml.Unmarshal([]byte(def), &doc) != nil {
		return "# This Compose file could not be read, so it was left out.\n", 1
	}
	n := 0
	var walk func(x *yaml.Node, env bool)
	walk = func(x *yaml.Node, env bool) {
		switch x.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(x.Content); i += 2 {
				k, v := x.Content[i], x.Content[i+1]
				if env && v.Kind == yaml.ScalarNode && withheldName.MatchString(k.Value) && !strings.HasPrefix(v.Value, "${") && v.Value != "" {
					v.SetString("")
					n++
					continue
				}
				walk(v, k.Value == "environment")
			}
		case yaml.SequenceNode:
			for _, v := range x.Content {
				if k, val, ok := strings.Cut(v.Value, "="); env && ok && withheldName.MatchString(k) && val != "" && !strings.HasPrefix(val, "${") {
					v.SetString(k + "=")
					n++
					continue
				}
				walk(v, false)
			}
		default:
			for _, v := range x.Content {
				walk(v, env)
			}
		}
	}
	walk(&doc, false)
	if n == 0 {
		return def, 0
	}
	b, err := yaml.Marshal(&doc)
	if err != nil {
		return "# This Compose file could not be written, so it was left out.\n", n
	}
	return string(b), n
}

// summary is tenant.yaml.
func (m *Module) summary(ctx context.Context, tx pgx.Tx, id tenant.ID) ([]byte, error) {
	t, err := m.tenantByID(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	type yes = map[string]any
	doc := yes{"tenant": yes{"name": t.Name, "slug": t.Slug, "status": t.Status, "ownerContact": t.OwnerContact, "createdAt": t.CreatedAt.UTC().Format(time.RFC3339)}}
	for name, sql := range map[string]string{
		"securityPolicy": `SELECT mfa_required AS "secondFactorRequired",sso_required AS "singleSignOnRequired",session_hours AS "sessionHours",ip_allow AS "allowedAddresses",password_min AS "shortestPassword",key_days AS "longestKeyDays",support_approval AS "supportNeedsApproval" FROM tenant_policies WHERE tenant_id=$1`,
		"members":        `SELECT u.username,u.display_name AS name,COALESCE(u.email,'') AS email,x.role FROM tenant_members x JOIN users u ON u.id=x.user_id WHERE x.tenant_id=$1 AND x.removed_at IS NULL ORDER BY x.added_at`,
		"roles":          `SELECT name,base,areas FROM tenant_roles WHERE tenant_id=$1 ORDER BY lower(name)`,
		"groups":         `SELECT name,role FROM tenant_groups WHERE tenant_id=$1 ORDER BY lower(name)`,
		"domains":        `SELECT domain,status FROM tenant_domains WHERE tenant_id=$1 AND removed_at IS NULL ORDER BY domain`,
		"secretNames":    `SELECT name FROM tenant_secrets WHERE tenant_id=$1 ORDER BY name`,
	} {
		var raw []byte
		if err := tx.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(to_jsonb(x)),'[]') FROM (`+sql+`) x`, int64(id)).Scan(&raw); err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		var v []any
		if err := json.Unmarshal(raw, &v); err != nil {
			return nil, err
		}
		if len(v) > 0 {
			doc[name] = v
		}
	}
	return yaml.Marshal(doc)
}

// record writes what was done with a tenant's data to both trails.
func (m *Module) record(ctx context.Context, q platform.Execer, id tenant.ID, by platform.User, action, resource string, details map[string]any) error {
	return both(ctx, q, id, platform.AuditEntry{Actor: by.Username, ActorID: by.ID, Action: action, Resource: resource, Outcome: "success", Details: details})
}
