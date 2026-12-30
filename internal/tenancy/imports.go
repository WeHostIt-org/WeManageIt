package tenancy

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"wemanageit/internal/platform"
	"wemanageit/internal/platform/perfcache"
	"wemanageit/internal/platform/tenant"
)

// Making a tenant from another install's full copy (docs/TENANTS.md "Import
// a Tenant"). The file is checked first, against its own manifest, and says
// what it would bring; only then is a new tenant made of it. A file is
// somebody else's words: it only ever fills the tables listed here, only
// rows of the new tenant, under IDs made here, and nothing it brings runs
// until a person turns it on.

// importLimit is the largest file taken, importOpened the most it may hold
// once opened, and importLine the longest record.
const (
	importLimit  = 4 << 30
	importOpened = 20 << 30
	importLine   = 64 << 20
	importHours  = 24
)

// importTable is a table an import fills. Set gives columns a value in
// place of the file's, and parent names the column with which rows refer to
// others of the same table, which go in first.
type importTable struct {
	name   string
	set    map[string]any
	parent string
	// owner columns get the importing person when theirs is not here.
	owner []string
	// only keeps the rows whose column has one of these values.
	only map[string][]string
}

// importPart is a line of the dialog: what the file has of it, and what
// happens to it.
type importPart struct {
	key, label, what string
	// count is the table whose records are counted.
	count  string
	tables []importTable
}

// importParts are in the order their rows refer to each other.
var importParts = []importPart{
	{key: "settings", label: "Settings", what: "Copied: roles, groups, branding, sections and the security policy.", count: "tenant_roles", tables: []importTable{
		{name: "tenant_roles"}, {name: "tenant_groups", set: map[string]any{"servers": nil}},
		{name: "tenant_policies", set: map[string]any{"sso_required": false, "ip_allow": "{}"}}, {name: "tenant_branding"}, {name: "tenant_sections"},
	}},
	{key: "docs", label: "Docs", what: "Copied, with files and earlier versions.", count: "docs_pages", tables: []importTable{
		{name: "docs_spaces", set: map[string]any{"home_page_id": later}},
		{name: "docs_pages", parent: "parent_id", set: map[string]any{"links_indexed": false, "links_retry_at": nil, "search_lang": ""}},
		{name: "docs_page_versions"},
		{name: "docs_blobs"}, {name: "docs_attachments", set: map[string]any{"scan": "unscanned", "meta_checked": false, "scanned_at": nil}},
		{name: "docs_redirects"}, {name: "docs_permissions"}, {name: "docs_comments", parent: "parent_id"},
	}},
	{key: "flows", label: "Flows", what: "Copied, turned off. Save each one to turn on its schedules and webhooks.", count: "flows", tables: []importTable{
		{name: "flows", set: map[string]any{"folder_id": nil}}, {name: "flow_versions"},
	}},
	{key: "runbooks", label: "Runbooks", what: "Copied. Earlier runs stay in the file.", count: "runbooks", tables: []importTable{
		{name: "runbooks", set: map[string]any{"folder_id": nil}, owner: []string{"owner_id"}}, {name: "runbook_versions"},
	}},
	{key: "oncall", label: "On-Call", what: "Schedules and escalations are copied, for the members who are here.", count: "oncall_schedules", tables: []importTable{
		{name: "oncall_schedules", set: map[string]any{"team_id": nil, "on_call_user": nil, "on_call_since": nil}}, {name: "oncall_layers"},
		{name: "escalation_policies", set: map[string]any{"team_id": nil, "alerter_ids": "{}"}}, {name: "escalation_steps", set: map[string]any{"alerter_ids": "{}"}},
	}},
	{key: "status-page", label: "Status Page", what: "Copied, unpublished, with its checks paused.", count: "uptime_monitors", tables: []importTable{
		{name: "uptime_monitors", set: map[string]any{"active": false, "parent_id": nil, "proxy_id": nil, "alerters": "{}", "vantage": `{"where":"core"}`, "secrets": "", "resource": nil},
			only: map[string][]string{"type": {"http", "keyword", "port"}}},
		{name: "uptime_pages", set: map[string]any{"published": false, "css": "", "logo": nil, "template": "", "slug": slugged, "name": slugged}},
		{name: "uptime_page_groups"}, {name: "uptime_page_monitors"},
	}},
}

// Values of importTable.set that are worked out.
type importValue int

const (
	// later is filled in once every row of the table is there.
	later importValue = iota + 1
	// slugged is the status page's address.
	slugged
)

// ImportPart is one kind of thing in a file.
type ImportPart struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int64  `json:"count"`
	// What says what happens to it.
	What string `json:"what"`
}

// ImportMember is a member the file names.
type ImportMember struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
	// Known says an account with that email address is here.
	Known bool `json:"known"`
	id    string
	user  string
}

// ImportCheck is a checked file.
type ImportCheck struct {
	ID string `json:"id"`
	// Name and Slug are the tenant's in the file, and Suggested a slug that
	// is free here.
	Name      string    `json:"name"`
	Slug      string    `json:"slug"`
	Suggested string    `json:"suggested"`
	MadeAt    time.Time `json:"madeAt"`
	Version   string    `json:"version"`
	// Here says this install made the file.
	Here    bool           `json:"here"`
	Parts   []ImportPart   `json:"parts"`
	Members []ImportMember `json:"members"`
	Secrets []string       `json:"secrets"`
}

// importFile is an opened copy.
type importFile struct {
	z     *zip.Reader
	files map[string]*zip.File
	man   Manifest
	here  bool
}

func badFile(why string) error {
	return refusal{400, "This is not a full export of a tenant that can be imported: " + why}
}

func (f *importFile) read(path string, most int64) ([]byte, error) {
	x := f.files[path]
	if x == nil {
		return nil, badFile("it has no " + path)
	}
	r, err := x.Open()
	if err != nil {
		return nil, badFile(path + " cannot be read")
	}
	defer r.Close()
	b, err := io.ReadAll(io.LimitReader(r, most+1))
	if err != nil {
		return nil, badFile(path + " is damaged")
	}
	if int64(len(b)) > most {
		return nil, badFile(path + " is too large")
	}
	return b, nil
}

// rows calls do with every record of a table in the file.
func (f *importFile) rows(table string, do func(line []byte, row map[string]any) error) error {
	path := "data/" + table + ".jsonl"
	x := f.files[path]
	if x == nil {
		return nil
	}
	r, err := x.Open()
	if err != nil {
		return badFile(path + " cannot be read")
	}
	defer r.Close()
	s := bufio.NewScanner(r)
	s.Buffer(make([]byte, 64<<10), importLine)
	for s.Scan() {
		if len(bytes.TrimSpace(s.Bytes())) == 0 {
			continue
		}
		row, err := decodeRow(s.Bytes())
		if err != nil {
			return badFile(path + " has a line that is not a record")
		}
		if err = do(s.Bytes(), row); err != nil {
			return err
		}
	}
	if s.Err() != nil {
		return badFile(path + " is damaged or has a record that is too long")
	}
	return nil
}

func decodeRow(b []byte) (map[string]any, error) {
	var row map[string]any
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	err := d.Decode(&row)
	if err == nil && row == nil {
		err = errors.New("no record")
	}
	return row, err
}

// openImport opens a kept file and checks every part of it against its
// manifest.
func (m *Module) openImport(ctx context.Context, id string, whole bool) (*importFile, error) {
	var size int64
	err := m.DB.QueryRow(ctx, `SELECT size FROM tenant_exports WHERE id=$1 AND kind='import' AND status='ready' AND expires_at>now()`, id).Scan(&size)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, refusal{404, "That file is no longer here; choose it again"}
	}
	if err != nil {
		return nil, err
	}
	z, err := zip.NewReader(&partsReader{m: m, ctx: ctx, id: id, size: size}, size)
	if err != nil {
		return nil, badFile("it is not a complete zip file")
	}
	f := &importFile{z: z, files: map[string]*zip.File{}}
	var opened uint64
	for _, x := range z.File {
		if f.files[x.Name] != nil {
			return nil, badFile("it names " + clipText(x.Name, 80) + " twice")
		}
		f.files[x.Name] = x
		if opened += x.UncompressedSize64; opened > importOpened || x.UncompressedSize64 > importOpened {
			return nil, badFile("it holds more than 20 GiB")
		}
	}
	raw, err := f.read("manifest.json", 256<<20)
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(raw, &f.man) != nil {
		return nil, badFile("its manifest cannot be read")
	}
	switch {
	case f.man.Format == activityFormat:
		return nil, badFile("it holds only an Activity")
	case f.man.Format != fullFormat:
		return nil, badFile("its format is not " + fullFormat)
	}
	var sig Signature
	sb, err := f.read("signature.json", 64<<10)
	if err != nil {
		return nil, err
	}
	if json.Unmarshal(sb, &sig) != nil || !VerifySigned(raw, sig) {
		return nil, badFile("its signature does not fit its manifest, so it was changed after it was made")
	}
	mine, err := m.sign(raw, "")
	if err != nil {
		return nil, err
	}
	f.here = mine.PublicKey == sig.PublicKey
	if !whole {
		return f, nil
	}
	listed := map[string]bool{"manifest.json": true, "signature.json": true}
	for _, want := range f.man.Files {
		x := f.files[want.Path]
		if x == nil {
			return nil, badFile("it has no " + clipText(want.Path, 80))
		}
		r, err := x.Open()
		if err != nil {
			return nil, badFile("it cannot be read")
		}
		h := sha256.New()
		n, err := io.Copy(h, io.LimitReader(r, want.Size+1))
		r.Close()
		if err != nil || n != want.Size || hex.EncodeToString(h.Sum(nil)) != want.SHA256 {
			return nil, badFile(clipText(want.Path, 80) + " is not what the manifest says")
		}
		listed[want.Path] = true
	}
	for name := range f.files {
		if !listed[name] {
			return nil, badFile("its manifest does not name " + clipText(name, 80))
		}
	}
	return f, nil
}

// importMembers reads the file's members and finds those with an account
// here, by email address.
func (m *Module) importMembers(ctx context.Context, q querier, f *importFile) ([]ImportMember, error) {
	out, emails := []ImportMember{}, []string{}
	err := f.rows("members", func(_ []byte, row map[string]any) error {
		s := func(k string) string { v, _ := row[k].(string); return v }
		if row["removed_at"] != nil {
			return nil
		}
		name := s("display_name")
		if name == "" {
			name = s("username")
		}
		out = append(out, ImportMember{Name: clipText(name, 100), Email: strings.ToLower(strings.TrimSpace(clipText(s("email"), 254))), Role: s("role"), id: strings.ToLower(s("id"))})
		if len(out) > 5000 {
			return badFile("it has too many members")
		}
		emails = append(emails, out[len(out)-1].Email)
		return nil
	})
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT lower(email),min(id::text) FROM users WHERE status='active' AND email<>'' AND lower(email)=ANY($1) GROUP BY 1 HAVING count(*)=1`, emails)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	known := map[string]string{}
	for rows.Next() {
		var e, id string
		if err := rows.Scan(&e, &id); err != nil {
			return nil, err
		}
		known[e] = id
	}
	for i := range out {
		out[i].user = known[out[i].Email]
		out[i].Known = out[i].user != ""
	}
	return out, rows.Err()
}

func (m *Module) freeSlug(ctx context.Context, slug string) string {
	base := strings.Trim(clipSlugTo(NormalizeSlug(slug), SlugMax-3), "-")
	for i := 1; i < 100; i++ {
		s := base
		if i > 1 {
			s = fmt.Sprintf("%s-%d", base, i)
		}
		var taken bool
		if SlugProblem(s) == "" && m.DB.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM tenants WHERE slug=$1)`, s).Scan(&taken) == nil && !taken {
			return s
		}
	}
	return ""
}

func clipSlugTo(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

func (m *Module) checkImport(ctx context.Context, id string, f *importFile) (ImportCheck, error) {
	out := ImportCheck{ID: id, Name: clipText(f.man.Tenant.Name, 200), Slug: clipText(f.man.Tenant.Slug, SlugMax), MadeAt: f.man.MadeAt, Version: clipText(f.man.Version, 40), Here: f.here, Parts: []ImportPart{}, Secrets: []string{}}
	out.Suggested = m.freeSlug(ctx, out.Slug)
	var err error
	if out.Members, err = m.importMembers(ctx, m.DB, f); err != nil {
		return out, err
	}
	counts := map[string]int64{}
	for _, t := range f.man.Tables {
		counts[t.Name] = t.Records
	}
	known := 0
	for _, x := range out.Members {
		if x.Known {
			known++
		}
	}
	what := "Each gets an invitation link to pass on."
	if known > 0 {
		what = fmt.Sprintf("%d by email address have an account here and join. The others get an invitation link to pass on.", known)
	}
	out.Parts = append(out.Parts, ImportPart{Key: "members", Label: "Members", Count: int64(len(out.Members)), What: what})
	for _, p := range importParts {
		out.Parts = append(out.Parts, ImportPart{Key: p.key, Label: p.label, Count: counts[p.count], What: p.what})
	}
	if err = f.rows("tenant_secrets", func(_ []byte, row map[string]any) error {
		if n, _ := row["name"].(string); n != "" {
			out.Secrets = append(out.Secrets, clipText(n, 100))
		}
		return nil
	}); err != nil {
		return out, err
	}
	sort.Strings(out.Secrets)
	servers := counts["tenant_nodes"]
	return out, func() error {
		out.Parts = append(out.Parts,
			ImportPart{Key: "secrets", Label: "Secrets", Count: int64(len(out.Secrets)), What: "Names only. Type each value again."},
			ImportPart{Key: "servers", Label: "Servers", Count: servers, What: "Not copied. Connect them again; their containers and volumes stay on them."},
			ImportPart{Key: "stacks", Label: "Stacks", Count: counts["stacks"], What: "Not deployed. The file has their Compose files, under stacks."})
		return nil
	}()
}

// UploadImport keeps a file and answers what is in it.
func (m *Module) UploadImport(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, true) {
		return
	}
	ctx := tenant.AsPlatform(r.Context())
	if !m.Enabled(ctx) {
		platform.Error(w, 409, "Turn tenancy on before importing tenants")
		return
	}
	if r.ContentLength > importLimit {
		platform.Error(w, 413, "Choose a file of up to 4 GiB")
		return
	}
	id, by := platform.ID(), platform.CurrentUser(r)
	if !m.change(w, r, "Could not keep the file", func(ctx context.Context, tx pgx.Tx) error {
		if err := sweepExports(ctx, tx); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM tenant_exports WHERE kind='import'`).Scan(&n); err != nil {
			return err
		}
		if n >= maxExports {
			return refusal{409, "Several files wait to be imported already. Import or cancel one first"}
		}
		_, err := tx.Exec(ctx, `INSERT INTO tenant_exports(id,kind,by_platform,created_by,expires_at) VALUES($1,'import',true,$2,now()+make_interval(hours=>$3))`, id, by.Username, importHours)
		return err
	}) {
		return
	}
	drop := func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_, _ = m.DB.Exec(ctx, `DELETE FROM tenant_exports WHERE id=$1 AND kind='import'`, id)
	}
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(time.Hour))
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(time.Hour + 10*time.Minute))
	p := m.newParts(ctx, id)
	_, err := io.Copy(p, http.MaxBytesReader(w, r.Body, importLimit))
	if err == nil {
		err = p.flush()
	}
	if err != nil {
		drop()
		var large *http.MaxBytesError
		if errors.As(err, &large) {
			platform.Error(w, 413, "Choose a file of up to 4 GiB")
			return
		}
		platform.Error(w, 400, "The file did not arrive completely; try again")
		return
	}
	if _, err = m.DB.Exec(ctx, `UPDATE tenant_exports SET status='ready',size=$2,sha256=$3,updated_at=now() WHERE id=$1`, id, p.size, p.digest()); err != nil {
		drop()
		platform.Error(w, 500, "Could not keep the file")
		return
	}
	f, err := m.openImport(ctx, id, true)
	var out ImportCheck
	if err == nil {
		out, err = m.checkImport(ctx, id, f)
	}
	if err != nil {
		drop()
		answer(w, err, "Could not check the file")
		return
	}
	platform.JSON(w, 201, out)
}

// CancelImport deletes a kept file.
func (m *Module) CancelImport(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") {
		return
	}
	id := r.PathValue("upload")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "File not found")
		return
	}
	if _, err := m.DB.Exec(tenant.AsPlatform(r.Context()), `DELETE FROM tenant_exports WHERE id=$1 AND kind='import'`, id); err != nil {
		platform.Error(w, 500, "Could not delete the file")
		return
	}
	w.WriteHeader(204)
}

// ImportInput names the new tenant.
type ImportInput struct {
	Name string `json:"name"`
	Slug string `json:"slug"`
}

// ImportInvite is a member without an account here, with the link that
// lets them in, shown this once.
type ImportInvite struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Role  string `json:"role"`
	Path  string `json:"path"`
}

// Imported is the tenant made of a file.
type Imported struct {
	Tenant Record `json:"tenant"`
	// Joined counts the members who have an account here, and Invited lists
	// the others.
	Joined  int            `json:"joined"`
	Invited []ImportInvite `json:"invited"`
	// Records and Skipped count the records copied and left out: ones that
	// name something which is not in the new tenant.
	Records int64 `json:"records"`
	Skipped int64 `json:"skipped"`
	// Secrets are the names of the Secrets to type again.
	Secrets []string `json:"secrets"`
}

// ImportTenant makes a tenant of a kept file, all of it or none.
func (m *Module) ImportTenant(w http.ResponseWriter, r *http.Request) {
	if !m.platformStaff(w, r, "tenants.manage") || !m.stepUp(w, r, true) {
		return
	}
	var in ImportInput
	if !platform.Decode(w, r, &in) {
		return
	}
	// The import brings people and their roles.
	defer perfcache.AccessChanged(r.Context())
	t := TenantInput{Slug: in.Slug, Name: in.Name}
	if p := t.clean(true); p != "" {
		platform.Error(w, 400, p)
		return
	}
	id := r.PathValue("upload")
	if !uuidPattern.MatchString(id) {
		platform.Error(w, 404, "That file is no longer here; choose it again")
		return
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Minute))
	var out Imported
	if m.change(w, r, "Could not import the tenant", func(ctx context.Context, tx pgx.Tx) error {
		f, err := m.openImport(ctx, id, false)
		if err != nil {
			return err
		}
		if out, err = m.importTenant(ctx, tx, r, f, t); err != nil {
			var no refusal
			if hit, full := platform.QuotaError(err); full {
				return refusal{409, platform.QuotaMessage(hit)}
			} else if !errors.As(err, &no) {
				slog.WarnContext(ctx, "Tenancy: a tenant was not imported", "error", err)
			}
			return err
		}
		_, err = tx.Exec(ctx, `DELETE FROM tenant_exports WHERE id=$1`, id)
		return err
	}) {
		platform.JSON(w, 201, out)
	}
}

var anyUUID = regexp.MustCompile(`(?i)[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)

// importKey is a reference from a column to another table's id.
type importKey struct{ column, table string }

func importKeys(ctx context.Context, q querier) (map[string][]importKey, error) {
	rows, err := q.Query(ctx, `SELECT c.relname::text,a.attname::text,p.relname::text FROM pg_constraint x JOIN pg_class c ON c.oid=x.conrelid JOIN pg_class p ON p.oid=x.confrelid
 JOIN pg_attribute a ON a.attrelid=x.conrelid AND a.attnum=x.conkey[1] JOIN pg_attribute k ON k.attrelid=x.confrelid AND k.attnum=x.confkey[1]
 WHERE x.contype='f' AND cardinality(x.conkey)=1 AND k.attname='id' AND c.relnamespace=current_schema()::regnamespace`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]importKey{}
	for rows.Next() {
		var t string
		var k importKey
		if err := rows.Scan(&t, &k.column, &k.table); err != nil {
			return nil, err
		}
		out[t] = append(out[t], k)
	}
	return out, rows.Err()
}

// importer holds what an import knows while it runs.
type importer struct {
	id tenant.ID
	by platform.User
	// page is the address of the status page, which no other page has.
	page string
	// homes are the home pages of Spaces, set once there are pages.
	homes map[string]string
	// ids are the new IDs of the file's rows and people, users those of
	// people alone, and made the new IDs each table really has.
	ids   map[string]string
	users map[string]bool
	made  map[string]map[string]bool
	keys  map[string][]importKey
	shape map[string]ownedTable
}

func (m *Module) importTenant(ctx context.Context, tx pgx.Tx, r *http.Request, f *importFile, in TenantInput) (Imported, error) {
	out := Imported{Invited: []ImportInvite{}, Secrets: []string{}}
	by := platform.CurrentUser(r)
	x := importer{by: by, homes: map[string]string{}, ids: map[string]string{}, users: map[string]bool{by.ID: true}, made: map[string]map[string]bool{}, shape: map[string]ownedTable{}}
	if _, err := tx.Exec(ctx, `SET LOCAL statement_timeout='10min'`); err != nil {
		return out, err
	}
	var id int64
	err := tx.QueryRow(ctx, `INSERT INTO tenants(slug,name,created_by,status_changed_at,status_changed_by) VALUES($1,$2,$3,now(),$3) RETURNING id`, in.Slug, in.Name, by.Username).Scan(&id)
	if uniqueViolation(err) {
		return out, refusal{409, "That slug is taken; choose another"}
	}
	if err != nil {
		return out, err
	}
	x.id = tenant.ID(id)
	x.page = in.Slug
	for i, taken := 1, true; ; i++ {
		if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM uptime_pages WHERE slug=$1 OR name=$1||' (tenant)')`, x.page).Scan(&taken); err != nil {
			return out, err
		}
		if !taken {
			break
		}
		x.page = fmt.Sprintf("%s-status-%d", clipSlugTo(in.Slug, 40), i)
	}
	tables, err := ownedTables(ctx, tx)
	if err != nil {
		return out, err
	}
	for _, t := range tables {
		x.shape[t.Name] = t
	}
	if x.keys, err = importKeys(ctx, tx); err != nil {
		return out, err
	}
	// Every ID first, so that a record may name one that comes later. The
	// workspaces tenants' Flows and Runbooks stand in are named after the
	// tenant.
	for _, ws := range []string{"00000000-0000-4000-9001-%012x", "00000000-0000-4000-9000-%012x"} {
		x.ids[fmt.Sprintf(ws, f.man.Tenant.ID)] = fmt.Sprintf(ws, id)
	}
	members, err := m.importMembers(ctx, tx, f)
	if err != nil {
		return out, err
	}
	for _, p := range members {
		if p.user != "" && uuidPattern.MatchString(p.id) {
			x.ids[p.id], x.users[p.user] = p.user, true
		}
	}
	for _, p := range importParts {
		for _, t := range p.tables {
			if c, ok := x.shape[t.name].column("id"); !ok || c.Type != "uuid" {
				continue
			}
			if err = f.rows(t.name, func(_ []byte, row map[string]any) error {
				old, _ := row["id"].(string)
				if !uuidPattern.MatchString(old) {
					return badFile(t.name + " has a record without an ID")
				}
				x.ids[strings.ToLower(old)] = platform.ID()
				return nil
			}); err != nil {
				return out, err
			}
		}
	}
	for _, p := range importParts {
		for _, t := range p.tables {
			n, skipped, err := x.fill(ctx, tx, f, t)
			if err != nil {
				return out, err
			}
			out.Records, out.Skipped = out.Records+n, out.Skipped+skipped
		}
	}
	if err = x.finish(ctx, tx); err != nil {
		return out, err
	}
	if err = m.importPeople(ctx, tx, x, f, members, &out); err != nil {
		return out, err
	}
	if err = f.rows("tenant_secrets", func(_ []byte, row map[string]any) error {
		if n, _ := row["name"].(string); n != "" {
			out.Secrets = append(out.Secrets, clipText(n, 100))
		}
		return nil
	}); err != nil {
		return out, err
	}
	sort.Strings(out.Secrets)
	if err = both(ctx, tx, x.id, platform.Entry(r, "tenancy.tenant.import", in.Slug, "success", map[string]any{"name": in.Name, "from": clipText(f.man.Tenant.Slug, SlugMax), "madeAt": f.man.MadeAt, "records": out.Records, "skipped": out.Skipped, "joined": out.Joined, "invited": len(out.Invited)})); err != nil {
		return out, err
	}
	out.Tenant, err = m.tenantByID(ctx, tx, x.id)
	return out, err
}

// fill copies one table's records into the new tenant.
func (x *importer) fill(ctx context.Context, tx pgx.Tx, f *importFile, t importTable) (n, skipped int64, err error) {
	shape, ok := x.shape[t.name]
	if !ok {
		return 0, 0, nil
	}
	x.made[t.name] = map[string]bool{}
	// Rows that wait for the one they refer to go in the next pass; what is
	// left when a pass adds none stands on its own.
	done, wait, last := map[int]bool{}, 0, t.parent == ""
	for {
		at, before := 0, n
		wait = 0
		err = f.rows(t.name, func(line []byte, _ map[string]any) error {
			at++
			if done[at] {
				return nil
			}
			took, landed, err := x.row(ctx, tx, f, t, shape, line, last)
			switch {
			case err != nil:
				return err
			case !took:
				wait++
				return nil
			case landed:
				n++
			default:
				skipped++
			}
			if !last {
				done[at] = true
			}
			return nil
		})
		if err != nil || last || wait == 0 {
			return n, skipped, err
		}
		last = n == before
	}
}

// row copies one record. It is not taken while the row it refers to is
// still to come, unless this is the last pass.
func (x *importer) row(ctx context.Context, tx pgx.Tx, f *importFile, t importTable, shape ownedTable, line []byte, last bool) (took, landed bool, err error) {
	// The new IDs, wherever the record names an old one.
	row, err := decodeRow(anyUUID.ReplaceAllFunc(line, func(old []byte) []byte {
		if id, ok := x.ids[strings.ToLower(string(old))]; ok {
			return []byte(id)
		}
		return old
	}))
	if err != nil {
		return false, false, badFile(t.name + " has a line that is not a record")
	}
	for col, may := range t.only {
		v, _ := row[col].(string)
		if !containsString(may, v) {
			return true, false, nil
		}
	}
	if up, _ := row[t.parent].(string); t.parent != "" && up != "" && !x.made[t.name][up] {
		if !last {
			return false, false, nil
		}
		row[t.parent] = nil
	}
	cols, args, good, err := x.values(f, t, shape, row)
	if err != nil || !good {
		return true, false, err
	}
	names, holes := []string{}, []string{}
	for i, c := range cols {
		names = append(names, pgx.Identifier{c.Name}.Sanitize())
		hole := fmt.Sprintf("$%d", i+1)
		if c.Type != "bytea" {
			// Through JSON, as the copy wrote it: every type Core uses
			// reads its own to_jsonb back.
			hole = fmt.Sprintf(`(jsonb_populate_record(NULL::%s,$%d::jsonb)).%s`, pgx.Identifier{t.name}.Sanitize(), i+1, names[i])
		}
		holes = append(holes, hole)
	}
	err = pgx.BeginFunc(ctx, tx, func(sp pgx.Tx) error {
		tag, err := sp.Exec(ctx, `INSERT INTO `+pgx.Identifier{t.name}.Sanitize()+`(`+strings.Join(names, ",")+`) VALUES(`+strings.Join(holes, ",")+`) ON CONFLICT DO NOTHING`, args...)
		landed = tag.RowsAffected() == 1
		return err
	})
	var pg *pgconn.PgError
	if errors.As(err, &pg) && (strings.HasPrefix(pg.Code, "22") || strings.HasPrefix(pg.Code, "23")) {
		if _, full := platform.QuotaError(err); !full {
			return true, false, badFile("a record of " + t.name + " does not fit: " + clipText(pg.Message, 200))
		}
	}
	if err != nil || !landed {
		return true, false, err
	}
	if id, _ := row["id"].(string); id != "" {
		x.made[t.name][id] = true
		if home, _ := row["home_page_id"].(string); t.name == "docs_spaces" && home != "" {
			x.homes[id] = home
		}
	}
	return true, true, nil
}

// values are the columns a record sets. It is not good when it names
// something the new tenant does not have and cannot do without.
func (x *importer) values(f *importFile, t importTable, shape ownedTable, row map[string]any) (cols []ownedColumn, args []any, good bool, err error) {
	refs := map[string]string{}
	for _, k := range x.keys[t.name] {
		refs[k.column] = k.table
	}
	for _, c := range shape.Columns {
		v, there := row[c.Name]
		if c.Name == Column {
			v, there = int64(x.id), true
		} else if fixed, ok := t.set[c.Name]; ok {
			v, there = fixed, true
			switch fixed {
			case later:
				v = nil
			case slugged:
				if v = x.page; c.Name == "name" {
					v = x.page + " (tenant)"
				}
			}
			if s, ok := v.(string); ok && (strings.HasPrefix(s, "{") && strings.HasSuffix(s, "}")) {
				if v = json.RawMessage(s); s == "{}" && strings.HasSuffix(c.Type, "[]") {
					v = []string{}
				}
			}
		}
		if !there || c.Made || c.Type == "tsvector" || c.Name != Column && c.Name == "id" && c.Type == "bigint" {
			continue
		}
		if ref := refs[c.Name]; ref != "" && ref != "tenants" && v != nil {
			id, _ := v.(string)
			known := x.made[ref][id]
			if ref == "users" {
				known = x.users[id]
			}
			switch {
			case known:
			case ref == "users" && containsString(t.owner, c.Name):
				v = x.by.ID
			case c.Nullable:
				v = nil
			default:
				return nil, nil, false, nil
			}
		}
		// Lists of people keep those who are here.
		if list, ok := v.([]any); ok && c.Type == "uuid[]" {
			kept := []any{}
			for _, id := range list {
				if s, _ := id.(string); x.users[s] {
					kept = append(kept, s)
				}
			}
			v = kept
		}
		if v == nil && !c.Nullable {
			continue // the column's own default
		}
		if c.Type == "bytea" {
			var b []byte
			if ref, ok := v.(map[string]any); ok {
				path, _ := ref["$file"].(string)
				if !strings.HasPrefix(path, "files/") {
					return nil, nil, false, badFile("a record names a file outside files")
				}
				if b, err = f.read(path, importLine); err != nil {
					return nil, nil, false, err
				}
			}
			cols, args = append(cols, c), append(args, b)
			continue
		}
		one, err := json.Marshal(map[string]any{c.Name: v})
		if err != nil {
			return nil, nil, false, err
		}
		cols, args = append(cols, c), append(args, string(one))
	}
	return cols, args, true, nil
}

// finish fills in what rows of one table say of each other.
func (x *importer) finish(ctx context.Context, tx pgx.Tx) error {
	for space, page := range x.homes {
		if x.made["docs_pages"][page] {
			if _, err := tx.Exec(ctx, `UPDATE docs_spaces SET home_page_id=$3 WHERE tenant_id=$1 AND id=$2`, int64(x.id), space, page); err != nil {
				return err
			}
		}
	}
	_, err := tx.Exec(ctx, `INSERT INTO uptime_state(tenant_id,monitor_id,status) SELECT tenant_id,id,'paused' FROM uptime_monitors WHERE tenant_id=$1 ON CONFLICT DO NOTHING`, int64(x.id))
	return err
}

// importPeople makes the file's members members, or invites them.
func (m *Module) importPeople(ctx context.Context, tx pgx.Tx, x importer, f *importFile, members []ImportMember, out *Imported) error {
	owners := 0
	for _, p := range members {
		role := p.Role
		if own, custom := strings.CutPrefix(role, customPrefix); custom {
			role = customPrefix + x.ids[strings.ToLower(own)]
		}
		if ok, err := knownRole(ctx, tx, x.id, role); err != nil {
			return err
		} else if !ok {
			role = "viewer"
		}
		if p.user != "" && lockUser(ctx, tx, p.user) {
			err := addMember(ctx, tx, x.id, p.user, role, x.by.Username+" (import)")
			if err == nil {
				out.Joined++
				if role == "owner" {
					owners++
				}
				continue
			} else if !errors.Is(err, errElsewhere) {
				return err
			}
		}
		inv, err := m.invite(ctx, tx, x.id, role, clipText("Imported: "+p.Name, 200), 14, x.by.Username)
		if err != nil {
			return err
		}
		if role == "owner" {
			owners++
		}
		out.Invited = append(out.Invited, ImportInvite{Name: p.Name, Email: p.Email, Role: role, Path: inv.Path})
	}
	if owners == 0 {
		inv, err := m.invite(ctx, tx, x.id, "owner", "First owner", 14, x.by.Username)
		if err != nil {
			return err
		}
		out.Invited = append(out.Invited, ImportInvite{Name: "First owner", Role: "owner", Path: inv.Path})
	}
	// Groups keep the members who joined.
	return f.rows("tenant_group_members", func(_ []byte, row map[string]any) error {
		g, _ := row["group_id"].(string)
		u, _ := row["user_id"].(string)
		g, u = x.ids[strings.ToLower(g)], x.ids[strings.ToLower(u)]
		if !x.made["tenant_groups"][g] || !x.users[u] {
			return nil
		}
		_, err := tx.Exec(ctx, `INSERT INTO tenant_group_members(group_id,user_id) SELECT $1::uuid,user_id FROM tenant_members WHERE tenant_id=$2 AND user_id=$3::uuid AND removed_at IS NULL ON CONFLICT DO NOTHING`, g, int64(x.id), u)
		return err
	})
}
