package secanalytics

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/go-pdf/fpdf"

	"wemanageit/internal/pdflogo"
	"wemanageit/internal/platform"
)

// copySamples copies samples, so masking a Case's copy leaves the hit's.
func copySamples(in []map[string]string) []map[string]string {
	out := make([]map[string]string, 0, len(in))
	for _, s := range in {
		c := make(map[string]string, len(s))
		for k, v := range s {
			c[k] = v
		}
		out = append(out, c)
	}
	return out
}

// fullIPCutoff is when addresses stop being kept whole.
func (m *Module) fullIPCutoff(ctx context.Context) time.Time {
	_, days := m.retention(ctx)
	return m.now().Add(-time.Duration(days) * 24 * time.Hour)
}

// detectionEvidence copies a hit the viewer may read.
func (m *Module) detectionEvidence(ctx context.Context, v caseViewer, id int64) (newItem, int, error) {
	if id <= 0 {
		return newItem{}, 400, errors.New("Name a hit")
	}
	list, err := m.queryHits(ctx, hitFilter{scope: scope{Envs: v.envs, All: v.admin}, ID: id, Limit: 1, Samples: true})
	if err != nil {
		return newItem{}, 500, errors.New("Could not read the hit")
	}
	if len(list) == 0 {
		return newItem{}, 404, errors.New("No such hit")
	}
	d := list[0]
	d.Samples = copySamples(d.Samples)
	return detectionItem(d), 0, nil
}

// alertEvidence copies an alert the viewer may read: alerts of a Server
// they may read, and for administrators alerts of no Server.
func (m *Module) alertEvidence(ctx context.Context, v caseViewer, id int64) (newItem, int, error) {
	var typ, level, env, title, message, resource string
	var started time.Time
	var resolved *time.Time
	err := m.DB.QueryRow(ctx, `SELECT a.type,a.level,COALESCE(a.environment_id::text,''),a.title,a.message,a.resource_name,a.started_at,a.resolved_at FROM alerts a
 WHERE a.id=$1 AND ($2 OR a.environment_id::text=ANY($3::text[]))`, id, v.admin, v.envs).Scan(&typ, &level, &env, &title, &message, &resource, &started, &resolved)
	if err != nil {
		return newItem{}, 404, errors.New("No such alert")
	}
	data := map[string]string{"type": typ, "level": level, "message": message, "startedAt": started.UTC().Format(time.RFC3339)}
	if resource != "" {
		data["resource"] = resource
	}
	if resolved != nil {
		data["resolvedAt"] = resolved.UTC().Format(time.RFC3339)
	}
	redactSample(data)
	it := newItem{Kind: "alert", Ref: strconv.FormatInt(id, 10), Env: env, Title: title, Data: data, ObservedAt: &started}
	if started.Before(m.fullIPCutoff(ctx)) {
		it.Title, it.Body = maskCaseItem("", it.Data, nil, it.Title, "")
		it.Truncated = true
	}
	return it, 0, nil
}

// indicatorItem checks an indicator. A Server indicator ties the Case to
// the Server and needs read access to it.
func (m *Module) indicatorItem(ctx context.Context, v caseViewer, in Indicator) (newItem, int, error) {
	if !contains(IndicatorTypes, in.Type) {
		return newItem{}, 400, errors.New("An indicator is an ip, host, user or server")
	}
	value, err := validIndicator(in.Type, in.Value)
	if err != nil {
		return newItem{}, 400, err
	}
	it := newItem{Kind: "indicator", Source: in.Type, Title: value, Data: map[string]string{"type": in.Type, "value": value}}
	if in.Type == "server" {
		var name string
		if m.DB.QueryRow(ctx, `SELECT name FROM environments WHERE id::text=$1`, value).Scan(&name) != nil || (!v.admin && !contains(v.envs, value)) {
			return newItem{}, 404, errors.New("No such Server")
		}
		it.Env, it.Title = value, name
	}
	return it, 0, nil
}

// EvidenceSearch looks for stored records to add to a Case, in the
// reader's scope: security events, traffic, file changes, log lines or (for
// administrators) audit entries.
type EvidenceSearch struct {
	Source string `json:"source"`
	// Server narrows to one Server the reader may read.
	Server string `json:"server"`
	// Hours is how far back (1-168, 24 by default).
	Hours int `json:"hours"`
	// Where is a condition in the rules' language, such as srcIp = "203.0.113.5".
	Where string `json:"where"`
	Limit int    `json:"limit"`
}

// EvidenceRecord is a record found, latest first.
type EvidenceRecord struct {
	Key           string            `json:"key"`
	At            time.Time         `json:"at"`
	EnvironmentID string            `json:"environmentId,omitempty"`
	Server        string            `json:"server,omitempty"`
	Title         string            `json:"title"`
	Fields        map[string]string `json:"fields"`
}

// EvidenceResult is what a search found.
type EvidenceResult struct {
	Records []EvidenceRecord `json:"records"`
	// More says the search read its limit of records; narrow it.
	More bool `json:"more"`
}

const searchRead = 20000

// evidenceScope is the scope of a search: the reader's, or one Server.
func (m *Module) evidenceScope(ctx context.Context, v caseViewer, server string) (scope, error) {
	sc := scope{Envs: v.envs, All: v.admin}
	if server == "" {
		return sc, nil
	}
	if !isUUID(server) || !contains(v.envs, strings.ToLower(server)) {
		return sc, errors.New("No such Server")
	}
	return scope{Envs: []string{strings.ToLower(server)}}, nil
}

func (m *Module) searchEvidence(w http.ResponseWriter, r *http.Request) {
	v, ok := m.viewerOr500(w, r)
	if !ok {
		return
	}
	var in EvidenceSearch
	if !decode(w, r, maxBody, &in) {
		return
	}
	if in.Hours == 0 {
		in.Hours = 24
	}
	if in.Limit <= 0 || in.Limit > 200 {
		in.Limit = 100
	}
	switch {
	case !contains(Sources, in.Source):
		platform.Error(w, 400, "Search security events, flows, audit, logs or fim")
		return
	case in.Hours < 1 || in.Hours > 168:
		platform.Error(w, 400, "Search the last 1-168 hours")
		return
	case in.Source == "audit" && !v.admin:
		platform.Error(w, 403, "The audit trail is for administrators")
		return
	case !m.available(in.Source):
		platform.Error(w, 409, errNoLogs.Error())
		return
	}
	ctx := r.Context()
	sc, err := m.evidenceScope(ctx, v, in.Server)
	if err != nil {
		platform.Error(w, 404, err.Error())
		return
	}
	var where pred
	var push []pushdown
	if strings.TrimSpace(in.Where) != "" {
		p, node, err := CompileText(in.Source, in.Where)
		if err != nil {
			platform.Error(w, 400, "Condition: "+err.Error())
			return
		}
		where, push = p, pushdowns(in.Source, node)
	}
	now := m.now()
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	got, err := m.fetch(c, in.Source, read{scope: sc, From: now.Add(-time.Duration(in.Hours) * time.Hour), To: now.Add(time.Minute), Push: push, Limit: searchRead})
	if err != nil {
		platform.Error(w, 500, "Could not search: "+err.Error())
		return
	}
	out := EvidenceResult{Records: []EvidenceRecord{}, More: got.more}
	for i := len(got.recs) - 1; i >= 0 && len(out.Records) < in.Limit; i-- {
		rec := got.recs[i]
		if where != nil && !where(rec) {
			continue
		}
		f := sampleOf(rec)
		redactSample(f)
		out.Records = append(out.Records, EvidenceRecord{Key: rec.Key, At: rec.At, EnvironmentID: rec.Env, Server: rec.Server, Title: recordTitle(in.Source, f), Fields: f})
	}
	platform.JSON(w, 200, out)
}

// recordEvidence finds a record again, in the viewer's scope, and copies
// it.
func (m *Module) recordEvidence(ctx context.Context, v caseViewer, in ItemInput) (newItem, int, error) {
	if !contains(Sources, in.Source) || in.Key == "" || in.At.IsZero() {
		return newItem{}, 400, errors.New("Name a record from a search: its source, key and time")
	}
	if in.Source == "audit" && !v.admin {
		return newItem{}, 403, errors.New("The audit trail is for administrators")
	}
	sc, err := m.evidenceScope(ctx, v, in.Server)
	if err != nil {
		return newItem{}, 404, err
	}
	c, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	got, err := m.fetch(c, in.Source, read{scope: sc, From: in.At.Add(-time.Second), To: in.At.Add(time.Second), Limit: searchRead})
	if err != nil {
		return newItem{}, 500, errors.New("Could not read the record")
	}
	for _, rec := range got.recs {
		if rec.Key != in.Key {
			continue
		}
		f := sampleOf(rec)
		redactSample(f)
		at := rec.At
		it := newItem{Kind: "record", Source: in.Source, Ref: clip(rec.Key, 500), Env: rec.Env, Title: recordTitle(in.Source, f), Data: f, ObservedAt: &at}
		if at.Before(m.fullIPCutoff(ctx)) {
			it.Title, _ = maskCaseItem(in.Source, it.Data, nil, it.Title, "")
			it.Truncated = true
		}
		return it, 0, nil
	}
	return newItem{}, 404, errors.New("No such record")
}

// recordTitle is a one-line summary of a copied record.
func recordTitle(source string, f map[string]string) string {
	join := func(parts ...string) string {
		out := []string{}
		for _, p := range parts {
			if strings.TrimSpace(p) != "" {
				out = append(out, p)
			}
		}
		return clip(strings.Join(out, " "), 200)
	}
	switch source {
	case "events":
		from := f["srcIp"]
		if from != "" {
			from = "from " + from
		}
		port := f["port"]
		if port != "" {
			port = "port " + port
		}
		return join(f["source"], f["action"], from, port, f["path"])
	case "flows":
		to := f["remote"]
		if f["port"] != "" {
			to += ":" + f["port"]
		}
		return join(f["direction"], f["proto"], to, f["process"])
	case "fim":
		return join(f["change"], f["path"])
	case "audit":
		by := f["actor"]
		if by != "" {
			by = "by " + by
		}
		return join(f["action"], f["resource"], by, f["outcome"])
	case "logs":
		return join(f["body"])
	}
	return source
}

// Uploads.

// uploadKinds are the types of file a Case accepts, by what their
// contents start with (text by being valid UTF-8 without NUL bytes).
var uploadKinds = []struct {
	ext   []string
	magic [][]byte
	typ   string
}{
	{[]string{".pdf"}, [][]byte{[]byte("%PDF-")}, "application/pdf"},
	{[]string{".png"}, [][]byte{[]byte("\x89PNG\r\n\x1a\n")}, "image/png"},
	{[]string{".jpg", ".jpeg"}, [][]byte{[]byte("\xff\xd8\xff")}, "image/jpeg"},
	{[]string{".gif"}, [][]byte{[]byte("GIF87a"), []byte("GIF89a")}, "image/gif"},
	{[]string{".pcap", ".cap"}, [][]byte{{0xd4, 0xc3, 0xb2, 0xa1}, {0xa1, 0xb2, 0xc3, 0xd4}, {0x4d, 0x3c, 0xb2, 0xa1}, {0xa1, 0xb2, 0x3c, 0x4d}}, "application/vnd.tcpdump.pcap"},
	{[]string{".pcapng"}, [][]byte{{0x0a, 0x0d, 0x0d, 0x0a}}, "application/x-pcapng"},
	{[]string{".zip"}, [][]byte{[]byte("PK\x03\x04")}, "application/zip"},
	{[]string{".gz", ".tgz"}, [][]byte{{0x1f, 0x8b}}, "application/gzip"},
	{[]string{".txt", ".log", ".csv", ".json", ".yml", ".yaml", ".md", ".conf", ".eml"}, nil, "text/plain"},
}

// uploadType checks a file's name and contents; it refuses programs and
// scripts whatever they are called.
func uploadType(name string, head []byte) (string, error) {
	ext := strings.ToLower(path.Ext(name))
	for _, bad := range [][]byte{[]byte("MZ"), []byte("\x7fELF"), []byte("#!"), {0xcf, 0xfa, 0xed, 0xfe}, {0xfe, 0xed, 0xfa, 0xcf}, {0xca, 0xfe, 0xba, 0xbe}} {
		if bytes.HasPrefix(head, bad) {
			return "", errors.New("Programs and scripts cannot be uploaded")
		}
	}
	for _, k := range uploadKinds {
		if !contains(k.ext, ext) {
			continue
		}
		if k.magic == nil {
			trimmed := head
			// A cut multi-byte character at the end of the sample is fine.
			for i := 0; i < 3 && len(trimmed) > 0 && !utf8.Valid(trimmed); i++ {
				trimmed = trimmed[:len(trimmed)-1]
			}
			if bytes.IndexByte(head, 0) >= 0 || !utf8.Valid(trimmed) {
				return "", errors.New("The file is not text")
			}
			return k.typ, nil
		}
		for _, mg := range k.magic {
			if bytes.HasPrefix(head, mg) {
				return k.typ, nil
			}
		}
		return "", fmt.Errorf("The file is not a %s file", strings.TrimPrefix(ext, "."))
	}
	return "", errors.New("Upload a PDF, PNG, JPEG, GIF, packet capture, ZIP, gzip or text file (.txt, .log, .csv, .json, .yaml, .md, .conf, .eml)")
}

// cleanUploadName keeps a file's base name, without control or quote
// characters.
func cleanUploadName(s string) string {
	s = path.Base(strings.ReplaceAll(s, `\`, "/"))
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r == 0x7f || strings.ContainsRune(`"<>|*?:;`+"`", r) {
			b.WriteRune('_')
			continue
		}
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	if len(out) > 200 {
		out = out[len(out)-200:]
	}
	if out == "" || out == "." || out == "/" {
		out = "file"
	}
	return out
}

// countReader counts what it reads and stops one byte past max.
type countReader struct {
	r   io.Reader
	n   int64
	max int64
}

func (c *countReader) Read(p []byte) (int, error) {
	if c.n > c.max {
		return 0, io.EOF
	}
	if int64(len(p)) > c.max+1-c.n {
		p = p[:c.max+1-c.n]
	}
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func (m *Module) uploadEvidence(w http.ResponseWriter, r *http.Request) {
	c, v, ok := m.editable(w, r)
	if !ok {
		return
	}
	if c.Status == "closed" {
		platform.Error(w, 409, "The Case is closed; reopen it to add evidence")
		return
	}
	if m.Files == nil {
		platform.Error(w, 503, "Uploads are not available here")
		return
	}
	ctx := r.Context()
	used, err := m.caseUploadBytes(ctx, c.ID)
	if err != nil {
		platform.Error(w, 500, "Could not read the Case's files")
		return
	}
	if used >= maxCaseUploadBytes {
		platform.Error(w, 413, "The Case's files already hold 250 MB, the most a Case keeps")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes+64<<10)
	mr, err := r.MultipartReader()
	if err != nil {
		platform.Error(w, 400, "Send the file as multipart form data, in a part named file")
		return
	}
	var note string
	for {
		part, err := mr.NextPart()
		if err != nil {
			platform.Error(w, 400, "Send the file in a part named file, at most 10 MB")
			return
		}
		if part.FormName() == "note" {
			b, _ := io.ReadAll(io.LimitReader(part, 2001))
			note = strings.TrimSpace(search0(string(b)))
			if len(note) > 2000 {
				platform.Error(w, 400, "A file's note is at most 2,000 characters")
				return
			}
			continue
		}
		if part.FormName() != "file" {
			continue
		}
		name := cleanUploadName(part.FileName())
		br := bufio.NewReaderSize(part, 4096)
		head, _ := br.Peek(512)
		typ, err := uploadType(name, head)
		if err != nil {
			platform.Error(w, 415, err.Error())
			return
		}
		cr := &countReader{r: br, max: maxUploadBytes}
		id, size, err := m.Files.Put(ctx, cr, name, typ)
		if err != nil {
			platform.Error(w, 500, "Could not store the file")
			return
		}
		if cr.n > maxUploadBytes || size > maxUploadBytes {
			_ = m.Files.Forget(ctx, id)
			platform.Error(w, 413, "A file is at most 10 MB")
			return
		}
		if size == 0 {
			_ = m.Files.Forget(ctx, id)
			platform.Error(w, 400, "The file is empty")
			return
		}
		if used+size > maxCaseUploadBytes {
			_ = m.Files.Forget(ctx, id)
			platform.Error(w, 413, "The Case's files would hold more than 250 MB, the most a Case keeps")
			return
		}
		it := newItem{Kind: "upload", Title: name, Body: redactNote(note), FileID: id, FileSize: size, FileType: typ,
			Data: map[string]string{"fileName": name}}
		m.insertItems(w, r, v, c, []newItem{it}, "cases.upload", map[string]any{"name": name, "size": size, "type": typ})
		return
	}
}

// caseUploadBytes is what a Case's uploaded files hold.
func (m *Module) caseUploadBytes(ctx context.Context, caseID string) (int64, error) {
	var used int64
	err := m.DB.QueryRow(ctx, `SELECT COALESCE(sum(file_size),0)::bigint FROM sec_case_items WHERE case_id::text=$1 AND kind='upload' AND file_id<>''`, caseID).Scan(&used)
	return used, err
}

func (m *Module) downloadEvidence(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.loadCase(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.PathValue("item"), 10, 64)
	var fileID, name string
	var size int64
	if m.DB.QueryRow(ctx, `SELECT file_id,title,file_size FROM sec_case_items WHERE id=$1 AND case_id::text=$2 AND kind='upload' AND file_id<>''`, id, c.ID).Scan(&fileID, &name, &size) != nil || m.Files == nil {
		platform.Error(w, 404, "No such file")
		return
	}
	rc, err := m.Files.Open(ctx, fileID)
	if err != nil {
		platform.Error(w, 404, "The file is no longer stored")
		return
	}
	defer rc.Close()
	platform.Audit(m.DB, r, "cases.upload.download", c.ID+" "+name, "success")
	// Never shown inline: a download, of no type a browser would run or
	// render.
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Disposition", `attachment; filename="`+asciiName(name)+`"; filename*=UTF-8''`+url.PathEscape(name))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Content-Security-Policy", "default-src 'none'; sandbox")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Length", strconv.FormatInt(size, 10))
	_, _ = io.Copy(w, rc)
}

// asciiName is a file name safe in a quoted header value.
func asciiName(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r < 0x20 || r > 0x7e || r == '"' || r == '\\' {
			b.WriteRune('_')
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// Export.

func (m *Module) exportCase(w http.ResponseWriter, r *http.Request) {
	c, _, ok := m.loadCase(w, r)
	if !ok {
		return
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "pdf"
	}
	if format != "pdf" && format != "json" {
		platform.Error(w, 400, "format is pdf or json")
		return
	}
	var body []byte
	var err error
	if format == "json" {
		body, err = json.MarshalIndent(c, "", "  ")
	} else {
		body, err = casePDF(c, m.now())
	}
	if err != nil {
		platform.Error(w, 500, "Could not export the Case")
		return
	}
	platform.Audit(m.DB, r, "cases.export", c.ID+" "+format, "success")
	name := fmt.Sprintf("case-%d.%s", c.Number, format)
	h := w.Header()
	if format == "pdf" {
		h.Set("Content-Type", "application/pdf")
	} else {
		h.Set("Content-Type", "application/json")
	}
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	_, _ = w.Write(body)
}

// casePDF renders a Case: its facts, then the timeline.
func casePDF(c Case, at time.Time) ([]byte, error) {
	pdf := fpdf.New("P", "mm", "A4", "")
	pdf.SetCreationDate(at)
	pdf.SetModificationDate(at)
	title := fmt.Sprintf("CASE-%d %s", c.Number, c.Title)
	pdf.SetTitle(title, true)
	pdf.SetCreator("WeManageIt", true)
	tr := pdf.UnicodeTranslatorFromDescriptor("")
	pdf.SetFooterFunc(func() {
		pdf.SetY(-12)
		pdf.SetFont("Helvetica", "", 7)
		pdf.SetTextColor(110, 110, 110)
		pdf.CellFormat(0, 6, tr(fmt.Sprintf("CASE-%d · exported %s UTC · page %d", c.Number, at.UTC().Format("2006-01-02 15:04"), pdf.PageNo())), "", 0, "L", false, 0, "")
	})
	pdf.AddPage()
	pdflogo.Draw(pdf)
	pdf.SetFont("Helvetica", "B", 16)
	pdf.SetTextColor(20, 20, 20)
	pdf.MultiCell(0, 8, tr(title), "", "L", false)
	pdf.Ln(2)
	pdf.SetFont("Helvetica", "", 10)
	servers := []string{}
	for _, s := range c.Servers {
		servers = append(servers, s.Name)
	}
	facts := [][2]string{
		{"Severity", severityName(c.Severity)},
		{"Status", statusLabel(c.Status)},
		{"Assignee", c.AssigneeName},
		{"Servers", strings.Join(servers, ", ")},
		{"MITRE ATT&CK", strings.Join(c.Mitre, ", ")},
		{"Opened", c.CreatedAt.UTC().Format("2006-01-02 15:04") + " UTC by " + c.CreatedBy},
	}
	if c.Incident != nil {
		facts = append(facts, [2]string{"Incident", fmt.Sprintf("INC-%d %s", c.Incident.Number, c.Incident.Title)})
	}
	if c.ClosedAt != nil {
		facts = append(facts, [2]string{"Closed", c.ClosedAt.UTC().Format("2006-01-02 15:04") + " UTC, " + strings.ReplaceAll(c.Closure, "_", " ")})
	}
	for _, f := range facts {
		if f[1] == "" {
			continue
		}
		pdf.SetFont("Helvetica", "B", 10)
		pdf.CellFormat(35, 6, tr(f[0]), "", 0, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 10)
		pdf.MultiCell(0, 6, tr(f[1]), "", "L", false)
	}
	section := func(name, text string) {
		if strings.TrimSpace(text) == "" {
			return
		}
		pdf.Ln(3)
		pdf.SetFont("Helvetica", "B", 12)
		pdf.CellFormat(0, 8, tr(name), "", 1, "L", false, 0, "")
		pdf.SetFont("Helvetica", "", 10)
		pdf.MultiCell(0, 5, tr(text), "", "L", false)
	}
	section("Summary", c.Summary)
	section("Lessons", c.Lessons)
	pdf.Ln(3)
	pdf.SetFont("Helvetica", "B", 12)
	pdf.CellFormat(0, 8, "Timeline", "", 1, "L", false, 0, "")
	for _, it := range c.Items {
		pdf.SetFont("Helvetica", "B", 9)
		head := it.CreatedAt.UTC().Format("2006-01-02 15:04") + "  " + itemLabel(it) + "  " + it.CreatedBy
		pdf.MultiCell(0, 5, tr(head), "", "L", false)
		pdf.SetFont("Helvetica", "", 9)
		lines := []string{}
		if it.Title != "" {
			lines = append(lines, it.Title)
		}
		if it.Body != "" {
			lines = append(lines, it.Body)
		}
		if it.Kind == "upload" {
			lines = append(lines, fmt.Sprintf("%s, %d bytes (not included)", it.FileType, it.FileSize))
		}
		keys := make([]string, 0, len(it.Data))
		for k := range it.Data {
			if k != "fileName" {
				keys = append(keys, k)
			}
		}
		sort.Strings(keys)
		for _, k := range keys {
			lines = append(lines, k+": "+clip(it.Data[k], 300))
		}
		if len(lines) > 0 {
			pdf.MultiCell(0, 4.5, tr(clip(strings.Join(lines, "\n"), 4000)), "", "L", false)
		}
		pdf.Ln(1.5)
	}
	var buf bytes.Buffer
	if err := pdf.Output(&buf); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func itemLabel(it CaseItem) string {
	switch it.Kind {
	case "record":
		return map[string]string{"events": "Security event", "flows": "Traffic", "fim": "File change", "logs": "Log line", "audit": "Audit entry"}[it.Source]
	case "detection":
		return "Detection hit"
	case "indicator":
		return "Indicator (" + it.Source + ")"
	}
	return severityName(it.Kind)
}
