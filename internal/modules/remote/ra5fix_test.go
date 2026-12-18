package remote

import (
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/pkg/sftp"

	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/platform"
	"wemanageit/internal/terminal"
)

// Names a Windows host or a browser saves as a blocked type are blocked,
// and names read differently by hosts are refused.
func TestBlockedNormalisedNames(t *testing.T) {
	exts := []string{"exe", "tar.gz"}
	for _, name := range []string{"evil.exe.", "evil.exe ", "evil.exe::$DATA", "evil.exe. . ", "EVIL.EXE", "/d/x.Tar.Gz", "x.tar.gz"} {
		if !blocked(name, exts) {
			t.Errorf("%q is not blocked", name)
		}
	}
	for _, name := range []string{"notes.txt", "a.exe.txt", "Makefile", "gz"} {
		if blocked(name, exts) {
			t.Errorf("%q is blocked", name)
		}
	}
	for name, want := range map[string]bool{"a.txt": false, "a.txt.": true, "a.txt ": true, "a:b": true, "/dir.v2/a": false} {
		if oddName(name) != want {
			t.Errorf("oddName(%q) = %v", name, !want)
		}
	}
}

// A change freeze closes a Server on every way in, not only its
// connections: terminals from the Terminals page, the CLI, API keys and
// container or pod terminals (judgeServer), and the consoles WayIn decides,
// which cannot be ended when a freeze starts. Break-glass goes through.
func TestChangeFreezeOnEveryWayIn(t *testing.T) {
	c := Connection{ID: inventoryPrefix + "e1", FolderID: ServersFolder, Protocol: "ssh", EnvironmentID: "e1"}
	policy := Policy{Name: "Freeze", Enabled: true, Principals: []string{"user:u1"}, Folders: []string{ServersFolder}, ChangeFreezes: true, BreakGlass: true}
	gateWith := func(cal Calendar) (*Module, *gate) {
		m := &Module{Now: time.Now, Calendar: cal}
		g := &gate{u: platform.User{ID: "u1", Role: "user"}, principals: []string{"user:u1"}, folders: map[string]Folder{},
			grants: map[string]AccessRequest{}, reach: map[string]bool{}, now: time.Now(), policies: []Policy{policy}}
		return m, g
	}
	ctx := context.Background()
	m, g := gateWith(fakeCalendar{})
	if v := g.judgeServer(ctx, m, c); !v.Open {
		t.Fatalf("no freeze %+v", v)
	}
	m, g = gateWith(fakeCalendar{frozen: "Release freeze"})
	if v := g.judgeServer(ctx, m, c); v.Open || !strings.Contains(v.Why, "Release freeze") {
		t.Fatalf("a freeze closes the Server's terminals %+v", v)
	}
	g.grants[c.ID] = AccessRequest{ID: "r1", ConnectionID: c.ID, BreakGlass: true, Minutes: 30, Fingerprint: fingerprint(c, 30)}
	if v := g.judgeServer(ctx, m, c); !v.Open {
		t.Fatalf("break-glass goes through %+v", v)
	}
	for _, cal := range []Calendar{fakeCalendar{err: io.ErrUnexpectedEOF}, nil} {
		m, g = gateWith(cal)
		if v := g.judgeServer(ctx, m, c); v.Open {
			t.Fatalf("a calendar that cannot answer closes it %+v", v)
		}
	}
	// Consoles cannot be ended at a freeze or when a window closes.
	for _, p := range []Policy{policy, {Name: "Windows", Enabled: true, Principals: []string{"user:u1"}, ChangeWindows: []string{"w1"}}} {
		if !keepsOnlyTerminals([]Policy{p}, []string{"user:u1"}, c, nil) {
			t.Fatalf("%s: only terminals keep it", p.Name)
		}
	}
}

// A forward's connection whose client went away gives its slot back even
// while the upstream stays quiet.
func TestForwardSlotFreed(t *testing.T) {
	var closed atomic.Int32
	f := newForwardSession(terminals.RemoteTarget{Host: "db", Port: 5432}, func(ctx context.Context) (net.Conn, error) {
		a, b := net.Pipe()
		go func() {
			// The upstream never writes; it sees the close.
			_, _ = io.Copy(io.Discard, b)
			closed.Add(1)
		}()
		return a, nil
	})
	defer f.Close()
	go func() {
		for {
			if _, err := f.Read(make([]byte, 512)); err != nil {
				return
			}
		}
	}()
	m := &Module{Backend: func(id, owner string) (terminal.Session, func(), bool) { return f, func() {}, owner == "u1" }}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: "u1", Role: "user"}))
		r.SetPathValue("terminal", "t1")
		m.connectForward(w, r)
	}))
	defer srv.Close()
	dial := func() (*websocket.Conn, error) {
		c, _, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http"), &websocket.DialOptions{
			HTTPHeader: http.Header{"Authorization": {"Bearer x"}}, Subprotocols: []string{ForwardProtocol}})
		return c, err
	}
	for i := 0; i < 3*maxForwardConns; i++ {
		c, err := dial()
		if err != nil {
			t.Fatalf("connection %d: %v", i, err)
		}
		c.Close(websocket.StatusNormalClosure, "client done")
		deadline := time.Now().Add(5 * time.Second)
		for f.open.Load() != 0 && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		if n := f.open.Load(); n != 0 {
			t.Fatalf("connection %d: %d slots still held after the client went", i, n)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for closed.Load() != 3*maxForwardConns && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := closed.Load(); n != 3*maxForwardConns {
		t.Fatalf("%d of %d upstream connections closed", n, 3*maxForwardConns)
	}
}

// A forward ends when a policy starts requiring recording: the live check
// (resolve) refuses it as the launch does.
func TestForwardRecordingRule(t *testing.T) {
	if !forwardRefused(Connection{Protocol: "tcp"}, terminals.RemoteTarget{RecordingRequired: true}) ||
		!forwardRefused(Connection{Protocol: "tcp", Recording: "required"}, terminals.RemoteTarget{}) {
		t.Fatal("required recording refuses a forward")
	}
	if forwardRefused(Connection{Protocol: "ssh"}, terminals.RemoteTarget{RecordingRequired: true}) || forwardRefused(Connection{Protocol: "tcp"}, terminals.RemoteTarget{}) {
		t.Fatal("only forwards, only when recording is required")
	}
}

// Approvers read the port a forward reaches.
func TestApprovalShowsPort(t *testing.T) {
	c := Connection{Protocol: "tcp", Host: "db.example.com", Port: 5432, Environment: "edge-01"}
	if got := approvalTarget(c); got != "db.example.com:5432 through edge-01" {
		t.Fatalf("target %q", got)
	}
	if got := protocolName("tcp"); got != "Port Forward" {
		t.Fatalf("protocol %q", got)
	}
	if got := approvalTarget(Connection{Host: "fe80::1", Port: 22, Environment: "e"}); got != "[fe80::1]:22 through e" {
		t.Fatalf("IPv6 target %q", got)
	}
}

// The pattern cache stays bounded however many patterns pass through it.
func TestPatternCacheBounded(t *testing.T) {
	for i := 0; i < 3*maxPatterns; i++ {
		if compiled("^cmd"+strings.Repeat("x", i%50)+string(rune('a'+i%26))+"\\d{"+strconv.Itoa(i%100)+"}") == nil {
			t.Fatal("a valid pattern compiles")
		}
	}
	patternsMu.Lock()
	n := len(patterns)
	patternsMu.Unlock()
	if n > maxPatterns {
		t.Fatalf("%d patterns cached", n)
	}
	if compiled("(") != nil {
		t.Fatal("an invalid pattern is nil")
	}
}

// fakeScanner is a malware scanner that counts what it was given.
type fakeScanner struct {
	maxMB int
	got   atomic.Int64
}

func (s *fakeScanner) Scanner(context.Context) (bool, int) { return true, s.maxMB }
func (s *fakeScanner) ScanBytes(_ context.Context, data []byte) (string, error) {
	s.got.Add(int64(len(data)))
	return "", nil
}

// filesTest is a files session on an in-memory SFTP host, with a database
// for the audit trail.
func filesTest(t *testing.T, ctl terminals.RemoteTarget) (*Module, *filesSession, func(method, target string, body io.Reader) *httptest.ResponseRecorder) {
	t.Helper()
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	t.Cleanup(cancel)
	root, err := platform.OpenDatabase(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(root.Close)
	schema := "remote_files_" + strings.ReplaceAll(platform.ID(), "-", "")
	if _, err = root.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Exec(context.Background(), "DROP SCHEMA "+schema+" CASCADE") })
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := platform.OpenDatabase(ctx, u.String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	m, err := New(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	a, b := net.Pipe()
	server := sftp.NewRequestServer(b, sftp.InMemHandler())
	go server.Serve()
	t.Cleanup(func() { server.Close() })
	client, err := sftp.NewClientPipe(a, a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	f := &filesSession{sftp: client, t: ctl, log: make(chan []byte, 1024), done: make(chan struct{})}
	m.Backend = func(id, owner string) (terminal.Session, func(), bool) { return f, func() {}, owner == "u1" }
	do := func(method, target string, body io.Reader) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, target, body)
		r = r.WithContext(platform.WithUser(r.Context(), platform.User{ID: "u1", Username: "pat", Role: "user"}))
		r.SetPathValue("terminal", "t1")
		w := httptest.NewRecorder()
		switch {
		case strings.Contains(target, "/upload"):
			m.uploadFile(w, r)
		default:
			m.downloadFile(w, r)
		}
		return w
	}
	return m, f, do
}

func put(t *testing.T, f *filesSession, p string, data []byte) {
	t.Helper()
	w, err := f.sftp.Create(p)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(data); err != nil {
		t.Fatal(err)
	}
	w.Close()
}

// An overwrite that fails leaves the file as it was; one that arrives whole
// replaces it.
func TestOverwriteNeverDestroys(t *testing.T) {
	_, f, do := filesTest(t, terminals.RemoteTarget{FileTransfer: true, TransferMB: 1})
	put(t, f, "/keep.txt", []byte("original"))
	// Too large: refused, the original stays.
	if w := do("PUT", "/x/upload?path=%2Fkeep.txt&overwrite=true", bytes.NewReader(bytes.Repeat([]byte("x"), 2<<20))); w.Code != 413 {
		t.Fatalf("too large: %d %s", w.Code, w.Body)
	}
	// Cut short: refused, the original stays.
	if w := do("PUT", "/x/upload?path=%2Fkeep.txt&overwrite=true", io.MultiReader(strings.NewReader("half"), errReader{})); w.Code != 502 {
		t.Fatalf("cut short: %d %s", w.Code, w.Body)
	}
	if got := read(t, f, "/keep.txt"); got != "original" {
		t.Fatalf("a failed overwrite changed the file: %q", got)
	}
	// Without overwrite an existing file is refused.
	if w := do("PUT", "/x/upload?path=%2Fkeep.txt", strings.NewReader("new")); w.Code != 409 {
		t.Fatalf("existing: %d", w.Code)
	}
	if w := do("PUT", "/x/upload?path=%2Fkeep.txt&overwrite=true", strings.NewReader("replaced")); w.Code != 200 {
		t.Fatalf("overwrite: %d %s", w.Code, w.Body)
	}
	if got := read(t, f, "/keep.txt"); got != "replaced" {
		t.Fatalf("after overwrite %q", got)
	}
	list, _ := f.sftp.ReadDir("/")
	for _, e := range list {
		if strings.HasPrefix(e.Name(), ".wmi-upload-") {
			t.Fatalf("temporary file left behind: %s", e.Name())
		}
	}
	// Odd and blocked names are refused before anything is written.
	f.t.BlockedExtensions = []string{"exe"}
	for _, p := range []string{"%2Fa.exe.", "%2Fa.exe%3A%3A%24DATA", "%2Fb.txt%20"} {
		if w := do("PUT", "/x/upload?path="+p, strings.NewReader("MZ")); w.Code != 400 && w.Code != 403 {
			t.Fatalf("%s: %d", p, w.Code)
		}
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func read(t *testing.T, f *filesSession, p string) string {
	t.Helper()
	r, err := f.sftp.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	b, _ := io.ReadAll(r)
	return string(b)
}

// A scanned download never holds more than the scanner's limit in MB: a
// larger file is refused before it is read.
func TestScannedDownloadLimit(t *testing.T) {
	m, f, do := filesTest(t, terminals.RemoteTarget{FileTransfer: true, TransferMB: 10, ScanDownloads: true})
	scanner := &fakeScanner{maxMB: 1}
	m.Scanner = scanner
	put(t, f, "/big.bin", bytes.Repeat([]byte("x"), 1<<20+1))
	put(t, f, "/ok.bin", bytes.Repeat([]byte("y"), 1<<20))
	if w := do("GET", "/x/download?path=%2Fbig.bin", nil); w.Code != 413 {
		t.Fatalf("over the scanner's limit: %d %s", w.Code, w.Body)
	}
	if n := scanner.got.Load(); n != 0 {
		t.Fatalf("the scanner was given %d bytes of a refused file", n)
	}
	if w := do("GET", "/x/download?path=%2Fok.bin", nil); w.Code != 200 || w.Body.Len() != 1<<20 {
		t.Fatalf("within the limit: %d, %d bytes", w.Code, w.Body.Len())
	}
	if got := scanCap(0); got != 25<<20 {
		t.Fatalf("default cap %d", got)
	}
	// A download abandoned while waiting for a scan slot is audited.
	for range scanParallel {
		scanSlots <- struct{}{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := httptest.NewRequest("GET", "/x/download?path=%2Fok.bin", nil).WithContext(platform.WithUser(ctx, platform.User{ID: "u1", Username: "pat", Role: "user"}))
	r.SetPathValue("terminal", "t1")
	time.AfterFunc(100*time.Millisecond, cancel)
	m.downloadFile(httptest.NewRecorder(), r)
	for range scanParallel {
		<-scanSlots
	}
	var n int
	if err := m.DB.QueryRow(context.Background(), `SELECT count(*) FROM audit WHERE action='remote.session.file' AND details->>'reason' LIKE 'Abandoned%'`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("abandoned download audited %d times, %v", n, err)
	}
}
