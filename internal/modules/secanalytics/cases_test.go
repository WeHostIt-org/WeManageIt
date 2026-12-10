package secanalytics

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/firewall"
	"wemanageit/internal/platform"
)

// memFiles is an in-memory EvidenceStore.
type memFiles struct {
	mu    sync.Mutex
	files map[string][]byte
}

func (s *memFiles) Put(_ context.Context, body io.Reader, _, _ string) (string, int64, error) {
	b, err := io.ReadAll(body)
	if err != nil {
		return "", 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	id := platform.ID()
	s.files[id] = b
	return id, int64(len(b)), nil
}

func (s *memFiles) Open(_ context.Context, id string) (io.ReadCloser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, ok := s.files[id]
	if !ok {
		return nil, errors.New("gone")
	}
	return io.NopCloser(bytes.NewReader(b)), nil
}

func (s *memFiles) Forget(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.files, id)
	return nil
}

// caseFixture adds people: an administrator, a worker (Security cases,
// reads web-1), a reader of web-1, a reader of db-1 and an outsider.
type caseFixture struct {
	*fixture
	admin, worker, reader, readerB, outsider string
	files                                    *memFiles
}

func newCaseFixture(t *testing.T) *caseFixture {
	f := newFixture(t)
	c := &caseFixture{fixture: f, admin: platform.ID(), worker: platform.ID(), reader: platform.ID(), readerB: platform.ID(), outsider: platform.ID(),
		files: &memFiles{files: map[string][]byte{}}}
	for i, id := range []string{c.admin, c.worker, c.reader, c.readerB, c.outsider} {
		role := map[bool]string{true: "admin", false: "viewer"}[i == 0]
		if _, err := f.m.DB.Exec(f.ctx, `INSERT INTO users(id,username,password_hash,role) VALUES($1,$2,'x',$3)`, id, []string{"ada", "wes", "rae", "bob", "oli"}[i], role); err != nil {
			t.Fatal(err)
		}
	}
	reads := map[string]string{c.worker: f.envA, c.reader: f.envA, c.readerB: f.envB}
	f.m.CanRead = func(_ context.Context, user, kind, id string) bool {
		return kind == "server" && reads[user] == id
	}
	f.rights[c.worker+"|"+CasesRight] = true
	f.m.Files = c.files
	return c
}

func (c *caseFixture) as(user string) string {
	if user == c.admin {
		return "admin"
	}
	return "viewer"
}

func (c *caseFixture) do(user, method, path string, body any) (int, []byte) {
	c.t.Helper()
	return c.call(user, c.as(user), method, path, body)
}

func (c *caseFixture) open(user string, in CaseInput) Case {
	c.t.Helper()
	code, b := c.do(user, "POST", "/api/cases", in)
	if code != 201 {
		c.t.Fatalf("open: %d %s", code, b)
	}
	var out Case
	_ = json.Unmarshal(b, &out)
	return out
}

func (c *caseFixture) list(user, query string) []Case {
	c.t.Helper()
	code, b := c.do(user, "GET", "/api/cases"+query, nil)
	if code != 200 {
		c.t.Fatalf("list: %d %s", code, b)
	}
	if strings.TrimSpace(string(b)) == "null" {
		c.t.Fatal("list answered null")
	}
	var out []Case
	_ = json.Unmarshal(b, &out)
	return out
}

func (c *caseFixture) sees(user string, cs Case) bool {
	c.t.Helper()
	code, _ := c.do(user, "GET", fmt.Sprintf("/api/cases/%d", cs.Number), nil)
	inList := false
	for _, x := range c.list(user, "?status=all") {
		inList = inList || x.ID == cs.ID
	}
	if (code == 200) != inList {
		c.t.Fatalf("read %d but listed %v", code, inList)
	}
	return code == 200
}

func (c *caseFixture) item(user string, cs Case, in ItemInput) (int, Case) {
	c.t.Helper()
	code, b := c.do(user, "POST", "/api/cases/"+cs.ID+"/items", in)
	var out Case
	if code == 200 {
		_ = json.Unmarshal(b, &out)
	}
	return code, out
}

// TestCaseVisibility is the permission matrix: who sees and changes which
// Case, decided in the query.
func TestCaseVisibility(t *testing.T) {
	c := newCaseFixture(t)
	if got := c.list(c.outsider, ""); len(got) != 0 {
		t.Fatalf("outsider lists %d", len(got))
	}
	// Opening needs the right.
	if code, _ := c.do(c.reader, "POST", "/api/cases", CaseInput{Title: "x"}); code != 403 {
		t.Fatalf("reader opened a Case: %d", code)
	}
	onA := c.open(c.admin, CaseInput{Title: "On web-1", Severity: "high", Indicators: []Indicator{{Type: "server", Value: c.envA}}})
	if len(onA.Servers) != 1 || onA.Servers[0].Name != "web-1" || onA.Status != "new" || onA.RespondBy == nil {
		t.Fatalf("case %+v", onA)
	}
	both := c.open(c.admin, CaseInput{Title: "On both", Indicators: []Indicator{{Type: "server", Value: c.envA}, {Type: "server", Value: c.envB}}})
	none := c.open(c.admin, CaseInput{Title: "On nothing"})
	for _, tc := range []struct {
		user string
		cs   Case
		want bool
	}{
		{c.reader, onA, true}, {c.worker, onA, true}, {c.readerB, onA, false}, {c.outsider, onA, false},
		{c.reader, both, false}, {c.readerB, both, false}, {c.admin, both, true},
		{c.reader, none, false}, {c.worker, none, false}, {c.admin, none, true},
	} {
		if got := c.sees(tc.user, tc.cs); got != tc.want {
			t.Errorf("%s sees %q: %v, want %v", tc.user, tc.cs.Title, got, tc.want)
		}
	}
	// A reader without the right reads but does not change.
	if code, _ := c.do(c.reader, "PATCH", "/api/cases/"+onA.ID, CaseUpdate{Version: onA.Version, Status: ptr("investigating")}); code != 403 {
		t.Fatalf("reader changed: %d", code)
	}
	// A worker may not add evidence from a Server they cannot read.
	if code, _ := c.item(c.worker, onA, ItemInput{Kind: "indicator", Type: "server", Value: c.envB}); code != 404 {
		t.Fatalf("worker tied an unreadable Server: %d", code)
	}
	// Sharing and assignment open a Case to people who could not see it.
	code, b := c.do(c.admin, "PUT", "/api/cases/"+none.ID+"/sharing", SharingInput{Users: []string{c.outsider}})
	if code != 200 {
		t.Fatalf("share %d %s", code, b)
	}
	if !c.sees(c.outsider, none) || c.sees(c.reader, none) {
		t.Fatal("sharing did not apply")
	}
	var cur Case
	_ = json.Unmarshal(b, &cur)
	if code, b = c.do(c.admin, "PATCH", "/api/cases/"+both.ID, CaseUpdate{Version: both.Version, AssigneeID: ptr(c.reader)}); code != 200 {
		t.Fatalf("assign %d %s", code, b)
	}
	if !c.sees(c.reader, both) {
		t.Fatal("the assignee does not see the Case")
	}
	// The assignee may work on it without the right.
	_ = json.Unmarshal(b, &cur)
	if code, b = c.do(c.reader, "PATCH", "/api/cases/"+both.ID, CaseUpdate{Version: cur.Version, Status: ptr("investigating")}); code != 200 {
		t.Fatalf("assignee change %d %s", code, b)
	}
	_ = json.Unmarshal(b, &cur)
	if cur.RespondedAt == nil {
		t.Fatal("leaving New did not record the response")
	}
	// A stale version is refused.
	if code, _ = c.do(c.reader, "PATCH", "/api/cases/"+both.ID, CaseUpdate{Version: cur.Version - 1, Title: ptr("x")}); code != 409 {
		t.Fatalf("stale write %d", code)
	}
	// Closing needs a reason.
	if code, _ = c.do(c.reader, "PATCH", "/api/cases/"+both.ID, CaseUpdate{Version: cur.Version, Status: ptr("closed")}); code != 400 {
		t.Fatalf("closed without reason %d", code)
	}
	// A worker who opens a Case without a Server keeps seeing it.
	mine := c.open(c.worker, CaseInput{Title: "Mine"})
	if !c.sees(c.worker, mine) || c.sees(c.reader, mine) {
		t.Fatal("the opener's sharing is wrong")
	}
	// Filters.
	if got := c.list(c.admin, "?q=CASE-"+fmt.Sprint(onA.Number)); len(got) != 1 || got[0].ID != onA.ID {
		t.Fatalf("number search %+v", got)
	}
	if got := c.list(c.reader, "?assignee=me"); len(got) != 1 || got[0].ID != both.ID {
		t.Fatalf("assigned to me %+v", got)
	}
}

func ptr[T any](v T) *T { return &v }

// TestCaseFromHit: a rule's hit opens a Case, or adds to its open one.
func TestCaseFromHit(t *testing.T) {
	c := newCaseFixture(t)
	r := c.rule(RuleInput{Name: "Many failures", Severity: "high", Status: "enabled", Alert: true, Case: "append", Tags: []string{"attack.t1110"},
		Definition: Definition{Source: "events", Where: `action = "auth_failed"`, Kind: "threshold", GroupBy: []string{"srcIp"}, WindowMinutes: 10,
			Thresholds: []Threshold{{Min: 3}}}})
	if r.Case != "append" {
		t.Fatalf("case mode %q", r.Case)
	}
	c.run()
	for i := 0; i < 3; i++ {
		c.ingest("pangolin", c.failure(c.envA, "203.0.113.7", time.Minute), c.failure(c.envA, "198.51.100.9", time.Minute))
	}
	c.run()
	list := c.list(c.admin, "")
	if len(list) != 1 {
		t.Fatalf("%d cases", len(list))
	}
	cs := list[0]
	if cs.RuleID != r.ID || cs.Severity != "high" || len(cs.Servers) != 1 || cs.Evidence != 2 || len(cs.Mitre) != 1 {
		t.Fatalf("case %+v", cs)
	}
	// The reader of web-1 sees it; the reader of db-1 does not.
	if !c.sees(c.reader, cs) || c.sees(c.readerB, cs) {
		t.Fatal("visibility of a rule's Case")
	}
	// "open" gives each hit its own Case.
	r.RuleInput.Case = "open"
	c.fixture.admin("PUT", "/api/detections/rules/"+r.ID, r.RuleInput, &r)
	for i := 0; i < 3; i++ {
		c.ingest("pangolin", c.failure(c.envB, "192.0.2.5", 0))
	}
	c.run()
	if got := c.list(c.admin, ""); len(got) != 2 {
		t.Fatalf("%d cases after open", len(got))
	}
	// A rule opens at most maxRuleCasesPerDay Cases a day; past it hits are
	// still detections, and the rule says why no Case opened.
	if _, err := c.m.DB.Exec(c.ctx, `INSERT INTO sec_cases(id,title,summary,severity,status,assignee_id,environments,shared_with,tags,rule_id,auto_key,created_at,created_by,updated_at,updated_by)
 SELECT gen_random_uuid(),'Filler','','low','closed','','{}'::uuid[],'{}','{}',$1::uuid,'',$2,'detections',$2,'detections' FROM generate_series(1,$3)`,
		r.ID, c.now, maxRuleCasesPerDay); err != nil {
		t.Fatal(err)
	}
	var before, detections int
	_ = c.m.DB.QueryRow(c.ctx, `SELECT count(*) FROM sec_detections`).Scan(&before)
	c.advance(time.Minute)
	for i := 0; i < 3; i++ {
		c.ingest("pangolin", c.failure(c.envA, "192.0.2.77", 0))
	}
	c.run()
	var opened int
	_ = c.m.DB.QueryRow(c.ctx, `SELECT count(*) FROM sec_cases WHERE title<>'Filler'`).Scan(&opened)
	if opened != 2 {
		t.Fatalf("%d Cases past the daily cap", opened)
	}
	var problem string
	_ = c.m.DB.QueryRow(c.ctx, `SELECT (SELECT count(*) FROM sec_detections),last_error FROM sec_rules WHERE id::text=$1`, r.ID).Scan(&detections, &problem)
	if detections <= before || !strings.Contains(problem, "Cases in the last day") {
		t.Fatalf("past the cap: %d detections (was %d), problem %q", detections, before, problem)
	}
}

// TestCaseEvidence copies records, masks credentials and truncates
// addresses after the full-address period.
func TestCaseEvidence(t *testing.T) {
	c := newCaseFixture(t)
	c.ingest("pangolin", firewall.Event{At: c.now.Add(-time.Minute), Action: "block", SrcIP: "203.0.113.50", EnvironmentID: c.envA, Proto: "tcp", Port: 22, Ref: platform.ID(),
		Path: "/login?token=abcdefghijklmnopqrstuvwxyz0123456789ABCD"})
	c.ingest("pangolin", firewall.Event{At: c.now.Add(-time.Minute), Action: "block", SrcIP: "192.0.2.80", EnvironmentID: c.envB, Proto: "tcp", Port: 22, Ref: platform.ID()})
	cs := c.open(c.worker, CaseInput{Title: "Scan", Indicators: []Indicator{{Type: "ip", Value: "203.0.113.50"}}})
	// The worker's search covers web-1 only.
	code, b := c.do(c.worker, "POST", "/api/cases/evidence/search", EvidenceSearch{Source: "events", Hours: 1})
	if code != 200 {
		t.Fatalf("search %d %s", code, b)
	}
	var res EvidenceResult
	_ = json.Unmarshal(b, &res)
	if len(res.Records) != 1 || res.Records[0].Fields["srcIp"] != "203.0.113.50" {
		t.Fatalf("records %+v", res.Records)
	}
	if strings.Contains(res.Records[0].Fields["path"], "abcdefghij") {
		t.Fatalf("token not masked: %s", res.Records[0].Fields["path"])
	}
	// Only the audit trail's administrators search it.
	if code, _ := c.do(c.worker, "POST", "/api/cases/evidence/search", EvidenceSearch{Source: "audit"}); code != 403 {
		t.Fatalf("audit search %d", code)
	}
	rec := res.Records[0]
	code, cs = c.item(c.worker, cs, ItemInput{Kind: "record", Source: "events", Key: rec.Key, At: rec.At})
	if code != 200 || len(cs.Servers) != 1 {
		t.Fatalf("add record %d %+v", code, cs)
	}
	// A record of a Server the worker cannot read is not found.
	code, b = c.do(c.admin, "POST", "/api/cases/evidence/search", EvidenceSearch{Source: "events", Hours: 1, Server: c.envB})
	_ = json.Unmarshal(b, &res)
	if code != 200 || len(res.Records) != 1 {
		t.Fatalf("admin search %d %s", code, b)
	}
	if code, _ := c.item(c.worker, cs, ItemInput{Kind: "record", Source: "events", Key: res.Records[0].Key, At: res.Records[0].At}); code != 404 {
		t.Fatalf("worker copied an unreadable record: %d", code)
	}
	// Notes mask credentials.
	code, cs = c.item(c.worker, cs, ItemInput{Kind: "note", Body: "Seen from 203.0.113.50 with password=hunter2 in the request"})
	if code != 200 {
		t.Fatalf("note %d", code)
	}
	var note CaseItem
	for _, it := range cs.Items {
		if it.Kind == "note" {
			note = it
		}
	}
	if strings.Contains(note.Body, "hunter2") || !strings.Contains(note.Body, "203.0.113.50") {
		t.Fatalf("note %q", note.Body)
	}
	// Links are https or in-app only.
	if code, _ := c.item(c.worker, cs, ItemInput{Kind: "link", Title: "x", URL: "javascript:alert(1)"}); code != 400 {
		t.Fatalf("javascript link %d", code)
	}
	// After the full-address period, copies keep only the network.
	c.advance(31 * 24 * time.Hour)
	if err := c.m.Upkeep(c.ctx); err != nil {
		t.Fatal(err)
	}
	code, b = c.do(c.worker, "GET", "/api/cases/"+cs.ID, nil)
	if code != 200 {
		t.Fatalf("read %d", code)
	}
	_ = json.Unmarshal(b, &cs)
	for _, it := range cs.Items {
		text := it.Title + " " + it.Body
		for _, v := range it.Data {
			text += " " + v
		}
		if strings.Contains(text, "203.0.113.50") {
			t.Errorf("%s keeps the full address: %s", it.Kind, text)
		}
		if it.Kind == "record" && (it.Data["srcIp"] != "203.0.113.0/24" || !it.Truncated) {
			t.Errorf("record %+v", it.Data)
		}
	}
}

// TestCaseUploads: size and type checks, download headers and rights.
func TestCaseUploads(t *testing.T) {
	c := newCaseFixture(t)
	cs := c.open(c.worker, CaseInput{Title: "Files", Indicators: []Indicator{{Type: "server", Value: c.envA}}})
	upload := func(user, name string, body []byte) (int, Case) {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("note", "From the host")
		fw, _ := mw.CreateFormFile("file", name)
		_, _ = fw.Write(body)
		_ = mw.Close()
		req := httptest.NewRequest("POST", "/api/cases/"+cs.ID+"/uploads", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		req = req.WithContext(platform.WithUser(c.ctx, platform.User{ID: user, Username: user, Role: c.as(user)}))
		w := httptest.NewRecorder()
		c.mux.ServeHTTP(w, req)
		var out Case
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	for _, tc := range []struct {
		name string
		body []byte
		want int
	}{
		{"auth.log", []byte("Dec 10 sshd[1]: Failed password\n"), 200},
		{"shot.png", append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...), 200},
		{"evil.txt", append([]byte("MZ"), make([]byte, 64)...), 415},
		{"page.html", []byte("<script>alert(1)</script>"), 415},
		{"fake.png", []byte("<svg onload=alert(1)>"), 415},
		{"run.sh", []byte("#!/bin/sh\nrm -rf /\n"), 415},
		{"big.log", bytes.Repeat([]byte("a"), maxUploadBytes+10), 413},
	} {
		if code, _ := upload(c.worker, tc.name, tc.body); code != tc.want {
			t.Errorf("%s: %d, want %d", tc.name, code, tc.want)
		}
	}
	if code, _ := upload(c.reader, "x.txt", []byte("hi")); code != 403 {
		t.Fatalf("reader uploaded %d", code)
	}
	c.files.mu.Lock()
	stored := len(c.files.files)
	c.files.mu.Unlock()
	if stored != 2 {
		t.Fatalf("%d files kept, want 2 (refused ones are forgotten)", stored)
	}
	_, b := c.do(c.worker, "GET", "/api/cases/"+cs.ID, nil)
	_ = json.Unmarshal(b, &cs)
	var up CaseItem
	for _, it := range cs.Items {
		if it.Kind == "upload" && it.FileName == "auth.log" {
			up = it
		}
	}
	if up.ID == 0 || up.FileType != "text/plain" {
		t.Fatalf("upload item %+v", up)
	}
	req := httptest.NewRequest("GET", fmt.Sprintf("/api/cases/%s/uploads/%d", cs.ID, up.ID), nil)
	req = req.WithContext(platform.WithUser(c.ctx, platform.User{ID: c.reader, Username: "rae", Role: "viewer"}))
	w := httptest.NewRecorder()
	c.mux.ServeHTTP(w, req)
	h := w.Header()
	if w.Code != 200 || h.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(h.Get("Content-Disposition"), "attachment") ||
		h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), "sandbox") || !strings.Contains(w.Body.String(), "Failed password") {
		t.Fatalf("download %d %v", w.Code, h)
	}
	if code, _ := c.do(c.readerB, "GET", fmt.Sprintf("/api/cases/%s/uploads/%d", cs.ID, up.ID), nil); code != 404 {
		t.Fatalf("outsider downloaded %d", code)
	}
	var n int
	_ = c.m.DB.QueryRow(c.ctx, `SELECT count(*) FROM audit WHERE action='cases.upload.download'`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d download audits", n)
	}
	// A Case's files hold at most 250 MB: a file past it is refused and
	// forgotten, and a full Case takes none.
	if _, err := c.m.DB.Exec(c.ctx, `UPDATE sec_case_items SET file_size=$2 WHERE case_id::text=$1 AND kind='upload' AND title='shot.png'`, cs.ID, maxCaseUploadBytes-100); err != nil {
		t.Fatal(err)
	}
	if code, _ := upload(c.worker, "more.log", bytes.Repeat([]byte("b"), 200)); code != 413 {
		t.Fatalf("past the Case's quota: %d", code)
	}
	if code, _ := upload(c.worker, "less.log", []byte("ok\n")); code != 200 {
		t.Fatalf("within the Case's quota: %d", code)
	}
	if code, _ := upload(c.worker, "full.log", bytes.Repeat([]byte("c"), 200)); code != 413 {
		t.Fatalf("a full Case: %d", code)
	}
	c.files.mu.Lock()
	stored = len(c.files.files)
	c.files.mu.Unlock()
	if stored != 3 {
		t.Fatalf("%d files kept, want 3", stored)
	}
}

// TestCaseExportMergeAndIncident: export is access-checked and audited;
// merging moves evidence; incidents link only when readable.
func TestCaseExportMergeAndIncident(t *testing.T) {
	c := newCaseFixture(t)
	a := c.open(c.worker, CaseInput{Title: "First", Tags: []string{"attack.t1110"}, Indicators: []Indicator{{Type: "server", Value: c.envA}}})
	b := c.open(c.worker, CaseInput{Title: "Second", Indicators: []Indicator{{Type: "ip", Value: "203.0.113.9"}}})
	code, body := c.do(c.reader, "GET", "/api/cases/"+a.ID+"/export?format=pdf", nil)
	if code != 200 || !bytes.HasPrefix(body, []byte("%PDF-")) {
		t.Fatalf("export %d", code)
	}
	if code, _ := c.do(c.readerB, "GET", "/api/cases/"+a.ID+"/export", nil); code != 404 {
		t.Fatalf("outsider exported %d", code)
	}
	var n int
	_ = c.m.DB.QueryRow(c.ctx, `SELECT count(*) FROM audit WHERE action='cases.export'`).Scan(&n)
	if n != 1 {
		t.Fatalf("%d export audits", n)
	}
	code, body = c.do(c.worker, "POST", "/api/cases/"+b.ID+"/merge", MergeInput{Into: fmt.Sprint(a.Number)})
	if code != 200 {
		t.Fatalf("merge %d %s", code, body)
	}
	var merged Case
	_ = json.Unmarshal(body, &merged)
	if merged.ID != a.ID || merged.Evidence != 2 {
		t.Fatalf("merged %+v", merged)
	}
	_, body = c.do(c.worker, "GET", "/api/cases/"+b.ID, nil)
	var old Case
	_ = json.Unmarshal(body, &old)
	if old.Status != "closed" || old.Closure != "duplicate" || old.MergedInto == nil || *old.MergedInto != a.Number {
		t.Fatalf("merged-from %+v", old)
	}
	// Incidents link only as the person may read them.
	if code, _ := c.do(c.worker, "PUT", "/api/cases/"+a.ID+"/incident", IncidentLinkInput{Incident: "INC-4"}); code != 404 {
		t.Fatalf("link without incidents %d", code)
	}
	incID := platform.ID()
	c.m.ReadIncident = func(r *http.Request, ref string) (IncidentRef, bool) {
		u := platform.CurrentUser(r)
		if (ref == "4" || ref == incID) && u.ID == c.worker {
			return IncidentRef{ID: incID, Number: 4, Title: "Outage", State: "triggered"}, true
		}
		return IncidentRef{}, false
	}
	code, body = c.do(c.worker, "PUT", "/api/cases/"+a.ID+"/incident", IncidentLinkInput{Incident: "INC-4"})
	var linked Case
	_ = json.Unmarshal(body, &linked)
	if code != 200 || linked.Incident == nil || linked.Incident.Number != 4 {
		t.Fatalf("link %d %s", code, body)
	}
	// The reader of web-1 sees the Case but not the Incident.
	_, body = c.do(c.reader, "GET", "/api/cases/"+a.ID, nil)
	var seen Case
	_ = json.Unmarshal(body, &seen)
	if seen.Incident != nil || !seen.IncidentHidden {
		t.Fatalf("reader sees the incident: %+v", seen.Incident)
	}
}

// TestCaseResponses: responses are off by default, and only a request the
// person made through CrowdSec is recorded.
func TestCaseResponses(t *testing.T) {
	c := newCaseFixture(t)
	if _, err := c.m.DB.Exec(c.ctx, `CREATE TABLE IF NOT EXISTS crowdsec_requests(id uuid PRIMARY KEY, op text, value text, state text, targets jsonb NOT NULL DEFAULT '[]',
 requested_by text, created_at timestamptz)`); err != nil {
		t.Fatal(err)
	}
	mine, theirs := platform.ID(), platform.ID()
	for id, by := range map[string]string{mine: c.worker, theirs: c.admin} {
		if _, err := c.m.DB.Exec(c.ctx, `INSERT INTO crowdsec_requests(id,op,value,state,requested_by,created_at) VALUES($1,'ban','203.0.113.5','approval',$2,$3)`, id, by, c.now); err != nil {
			t.Fatal(err)
		}
	}
	cs := c.open(c.worker, CaseInput{Title: "Ban", Indicators: []Indicator{{Type: "server", Value: c.envA}}})
	if contains(cs.Can, "respond") {
		t.Fatal("responses offered while off")
	}
	if code, _ := c.do(c.worker, "POST", "/api/cases/"+cs.ID+"/responses", ResponseInput{Tool: "crowdsec", Request: mine}); code != 403 {
		t.Fatalf("response while off %d", code)
	}
	var s CaseSettings
	c.fixture.admin("GET", "/api/cases/settings", nil, &s)
	s.Responses = true
	c.fixture.admin("PUT", "/api/cases/settings", s, &s)
	c.m.forgetCaseSettings()
	if code, _ := c.do(c.worker, "POST", "/api/cases/"+cs.ID+"/responses", ResponseInput{Tool: "crowdsec", Request: theirs}); code != 404 {
		t.Fatalf("someone else's request recorded %d", code)
	}
	code, b := c.do(c.worker, "POST", "/api/cases/"+cs.ID+"/responses", ResponseInput{Tool: "crowdsec", Request: mine})
	if code != 200 {
		t.Fatalf("record %d %s", code, b)
	}
	_ = json.Unmarshal(b, &cs)
	last := cs.Items[len(cs.Items)-1]
	if last.Kind != "response" || last.State != "approval" || !strings.Contains(last.Title, "203.0.113.5") {
		t.Fatalf("response item %+v", last)
	}
}

// TestCaseTargets raises an overdue alert and resolves it.
func TestCaseTargets(t *testing.T) {
	c := newCaseFixture(t)
	cs := c.open(c.admin, CaseInput{Title: "Hot", Severity: "critical", Indicators: []Indicator{{Type: "server", Value: c.envA}}})
	c.advance(2 * time.Hour)
	if err := c.m.caseDeadlines(c.ctx); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	var raised alerts.Event
	for _, e := range c.raised {
		if e.Type == alerts.SecurityCaseOverdue {
			raised = e
		}
	}
	c.mu.Unlock()
	if raised.Key != "security_case_overdue:"+cs.ID || raised.EnvironmentID != c.envA || raised.Level != "critical" {
		t.Fatalf("overdue alert %+v", raised)
	}
	got := c.list(c.admin, "")
	if got[0].Overdue != "respond" {
		t.Fatalf("overdue %q", got[0].Overdue)
	}
	c.fixture.admin("PATCH", "/api/cases/"+cs.ID, CaseUpdate{Version: got[0].Version, Status: ptr("investigating")}, &cs)
	if err := c.m.caseDeadlines(c.ctx); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.resolved) == 0 || c.resolved[len(c.resolved)-1] != raised.Key {
		t.Fatalf("not resolved: %v", c.resolved)
	}
}

// TestCaseListBudget: listing as a reader who may see a share of 5,000
// Cases with 50,000 timeline entries answers within 300 ms.
func TestCaseListBudget(t *testing.T) {
	c := newCaseFixture(t)
	if _, err := c.m.DB.Exec(c.ctx, `INSERT INTO sec_cases(id,title,summary,severity,status,environments,shared_with,tags,created_by,updated_by,created_at,updated_at)
 SELECT gen_random_uuid(), 'Case ' || i, '', 'medium', CASE WHEN i%5=0 THEN 'closed' ELSE 'new' END,
  CASE WHEN i%3=0 THEN ARRAY[$1::uuid] WHEN i%3=1 THEN ARRAY[$2::uuid] ELSE ARRAY[$1::uuid,$2::uuid] END, '{}', '[]', 'test', 'test', $3::timestamptz - i * interval '1 minute', $3
 FROM generate_series(1, 5000) i`, c.envA, c.envB, c.now); err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.DB.Exec(c.ctx, `INSERT INTO sec_case_items(case_id,kind,title,body,data,created_by,created_at)
 SELECT id, 'note', 'Note', 'Seen', '{}', 'test', $1 FROM sec_cases, generate_series(1, 10)`, c.now); err != nil {
		t.Fatal(err)
	}
	if _, err := c.m.DB.Exec(c.ctx, `ANALYZE sec_cases; ANALYZE sec_case_items`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	got := c.list(c.reader, "?status=all&limit=500")
	budget(t, fmt.Sprintf("Listing %d of 5,000 Cases as a reader", len(got)), time.Since(start), 300*time.Millisecond)
	if len(got) != 500 {
		t.Fatalf("%d listed", len(got))
	}
	start = time.Now()
	code, _ := c.do(c.reader, "GET", fmt.Sprintf("/api/cases/%d", got[0].Number), nil)
	budget(t, "Reading one Case with its timeline", time.Since(start), 100*time.Millisecond)
	if code != 200 {
		t.Fatalf("read %d", code)
	}
}
