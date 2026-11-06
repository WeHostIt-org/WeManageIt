package flows

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
	"wemanageit/internal/modules/routes"
)

// memIndex and memBackend stand in for Postgres and the disk or bucket.
type memIndex struct {
	mu    sync.Mutex
	blobs map[string]string
	files map[string]BinaryFile
	jobs  map[string]int64
}

func newMemIndex() *memIndex {
	return &memIndex{blobs: map[string]string{}, files: map[string]BinaryFile{}, jobs: map[string]int64{}}
}

func (x *memIndex) hasBlob(_ context.Context, h string) bool {
	x.mu.Lock()
	defer x.mu.Unlock()
	_, ok := x.blobs[h]
	return ok
}
func (x *memIndex) addBlob(_ context.Context, h, store string, _ int64) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.blobs[h] = store
	return nil
}
func (x *memIndex) touchBlob(context.Context, string) {}
func (x *memIndex) addFile(_ context.Context, f BinaryFile, job string) error {
	x.mu.Lock()
	defer x.mu.Unlock()
	x.files[f.ID] = f
	x.jobs[job] += f.Size
	return nil
}
func (x *memIndex) file(_ context.Context, id string) (BinaryFile, error) {
	x.mu.Lock()
	defer x.mu.Unlock()
	f, ok := x.files[id]
	if !ok {
		return f, errors.New("no such file")
	}
	return f, nil
}
func (x *memIndex) runUsed(_ context.Context, job string) int64 {
	x.mu.Lock()
	defer x.mu.Unlock()
	return x.jobs[job]
}

type memBackend struct {
	mu   sync.Mutex
	data map[string][]byte
	puts int
}

func (b *memBackend) put(_ context.Context, key string, f *os.File, _ int64) error {
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	data, err := io.ReadAll(f)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.data[key], b.puts = data, b.puts+1
	return err
}
func (b *memBackend) get(_ context.Context, key string) (io.ReadCloser, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	d, ok := b.data[key]
	if !ok {
		return nil, os.ErrNotExist
	}
	return io.NopCloser(bytes.NewReader(d)), nil
}
func (b *memBackend) del(_ context.Context, key string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	delete(b.data, key)
	return nil
}

// fileRig runs file nodes against one in-memory store, so what one node
// writes the next reads.
type fileRig struct {
	t   *testing.T
	m   *Module
	be  *memBackend
	idx *memIndex
	job string
}

func newFileRig(t *testing.T) *fileRig {
	be := &memBackend{data: map[string][]byte{}}
	idx := newMemIndex()
	m := &Module{BinaryDir: t.TempDir(), testIndex: idx, testBackend: be, testSettings: &Settings{}}
	return &fileRig{t: t, m: m, be: be, idx: idx, job: "00000000-0000-0000-0000-000000000001"}
}

func (f *fileRig) graphRun(g *Graph) *graphRun {
	r := newGraphRun(f.m, plan{Name: "Test", FlowID: "flow", WorkspaceID: "ws", Graph: g}, g, "", map[string]any{}, &graphStore{recs: map[string]*nodeRec{}})
	r.id, r.parent, r.out, r.logMu = f.job, f.job, io.Discard, &sync.Mutex{}
	return r
}

func (f *fileRig) run(typ string, params map[string]any, in []Item) ([][]Item, error) {
	f.t.Helper()
	g := &Graph{Nodes: []Node{{ID: "node", Name: "Node", Type: typ, Parameters: params}}}
	r := f.graphRun(g)
	inputs := [][]Item{in}
	r.record(&g.Nodes[0], inputs)
	c := &NodeCall{r: r, Node: &g.Nodes[0], Path: "node", Inputs: inputs, All: in, creds: &nodeCreds{}}
	return nodeTypes[typ].Run(context.Background(), c)
}

func (f *fileRig) must(typ string, params map[string]any, in []Item) []Item {
	f.t.Helper()
	out, err := f.run(typ, params, in)
	if err != nil {
		f.t.Fatalf("%s %v: %v", typ, params, err)
	}
	return out[0]
}

func (f *fileRig) put(name, mimeType string, data []byte) BinaryRef {
	f.t.Helper()
	ref, err := f.m.writeBinary(context.Background(), "ws", "", nil, bytes.NewReader(data), name, mimeType)
	if err != nil {
		f.t.Fatal(err)
	}
	return ref
}

func (f *fileRig) bytes(ref BinaryRef) []byte {
	f.t.Helper()
	b, _, err := f.m.readBinary(context.Background(), ref, "ws", 1<<30)
	if err != nil {
		f.t.Fatal(err)
	}
	return b
}

func fileItem(ref BinaryRef) Item {
	return Item{JSON: map[string]any{}, Binary: map[string]BinaryRef{"data": ref}}
}

func TestBinaryEncryption(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	for _, n := range []int{0, 1, binChunk - 1, binChunk, binChunk + 1, 3 * binChunk, 3*binChunk + 17} {
		plain := make([]byte, n)
		for i := range plain {
			plain[i] = byte(i * 31)
		}
		var sealed bytes.Buffer
		w, err := newEncWriter(&sealed, key)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write(plain)
		if err = w.Close(); err != nil {
			t.Fatal(err)
		}
		if n > 64 && bytes.Contains(sealed.Bytes(), plain[:64]) {
			t.Fatalf("%d bytes: the plain text shows through", n)
		}
		open := func(b []byte) ([]byte, error) {
			r, err := newDecReader(io.NopCloser(bytes.NewReader(b)), key)
			if err != nil {
				return nil, err
			}
			return io.ReadAll(r)
		}
		got, err := open(sealed.Bytes())
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("%d bytes: round trip %v", n, err)
		}
		// A flipped byte, a dropped last chunk, or the wrong key fail.
		bad := bytes.Clone(sealed.Bytes())
		bad[len(bad)-1] ^= 1
		if _, err := open(bad); err == nil {
			t.Fatalf("%d bytes: a tampered blob opened", n)
		}
		if n > binChunk {
			cut := sealed.Bytes()[:len(binMagic)+8+binChunk+16]
			if _, err := open(cut); err == nil {
				t.Fatalf("%d bytes: a truncated blob opened", n)
			}
		}
		r, _ := newDecReader(io.NopCloser(bytes.NewReader(sealed.Bytes())), bytes.Repeat([]byte{8}, 32))
		if _, err := io.ReadAll(r); err == nil {
			t.Fatalf("%d bytes: opened with the wrong key", n)
		}
	}
}

func TestBinaryStoreDedupeAndLimits(t *testing.T) {
	f := newFileRig(t)
	a := f.put("a.txt", "text/plain", []byte("same bytes"))
	b := f.put("b.txt", "text/plain", []byte("same bytes"))
	if a.ID == b.ID || f.be.puts != 1 || len(f.be.data) != 1 {
		t.Fatalf("dedupe: ids %s %s, %d puts, %d blobs", a.ID, b.ID, f.be.puts, len(f.be.data))
	}
	if string(f.bytes(b)) != "same bytes" || b.FileName != "b.txt" || b.Size != 10 {
		t.Fatalf("read back: %+v", b)
	}
	// Another workspace cannot read it.
	if _, _, err := f.m.readBinary(context.Background(), a, "other", 1<<20); err == nil {
		t.Fatal("another workspace read the file")
	}
	// Names and types are cleaned.
	c := f.put("../x/\x00evil.txt", "text/html; charset=utf-8", []byte("x"))
	if c.FileName != ".._x__evil.txt" || c.MimeType != "text/html" {
		t.Fatalf("cleaned: %+v", c)
	}

	// The largest file: exactly at the limit passes, a byte over fails.
	f.m.testSettings = &Settings{Binary: BinarySettings{MaxFileMiB: 1}}
	if _, err := f.m.writeBinary(context.Background(), "ws", "", nil, bytes.NewReader(make([]byte, 1<<20)), "max", ""); err != nil {
		t.Fatalf("at the file limit: %v", err)
	}
	_, err := f.m.writeBinary(context.Background(), "ws", "", nil, bytes.NewReader(make([]byte, 1<<20+1)), "over", "")
	if !errors.Is(err, ErrBinaryLimit) || !strings.Contains(err.Error(), "1 MiB limit for one file") {
		t.Fatalf("over the file limit: %v", err)
	}

	// A run's files: up to the run limit in all.
	f.m.testSettings = &Settings{Binary: BinarySettings{MaxFileMiB: 16, MaxRunMiB: 16}}
	track := &runBinary{}
	job := "00000000-0000-0000-0000-0000000000aa"
	for i := 0; i < 2; i++ {
		data := bytes.Repeat([]byte{byte(i + 1)}, 8<<20)
		if _, err := f.m.writeBinary(context.Background(), "ws", job, track, bytes.NewReader(data), "half", ""); err != nil {
			t.Fatalf("half %d: %v", i, err)
		}
	}
	_, err = f.m.writeBinary(context.Background(), "ws", job, track, bytes.NewReader([]byte{9}), "byte", "")
	if !errors.Is(err, ErrBinaryLimit) || !strings.Contains(err.Error(), "16 MiB limit for one run") {
		t.Fatalf("over the run limit: %v", err)
	}
	// A new tracker (a resumed run) counts what the run wrote before.
	if _, err := f.m.writeBinary(context.Background(), "ws", job, &runBinary{}, bytes.NewReader([]byte{9}), "byte", ""); !errors.Is(err, ErrBinaryLimit) {
		t.Fatalf("resumed run over its limit: %v", err)
	}

	// Parsing reads at most its limit.
	big := f.put("big.csv", "text/csv", make([]byte, 3<<10))
	if _, _, err := f.m.readBinary(context.Background(), big, "ws", 2<<10); !errors.Is(err, ErrBinaryLimit) {
		t.Fatalf("parse limit: %v", err)
	}
}

func TestBinarySettingsCheck(t *testing.T) {
	for _, tc := range []struct {
		in   BinarySettings
		want string
	}{
		{BinarySettings{}, ""},
		{BinarySettings{Store: "s3"}, "Choose an S3 Backup Repository"},
		{BinarySettings{Store: "ftp"}, "Core's disk"},
		{BinarySettings{Store: "s3", Repository: "00000000-0000-0000-0000-000000000001", Prefix: "../x"}, "prefix"},
		{BinarySettings{MaxFileMiB: 513}, "1–512 MiB"},
		{BinarySettings{MaxFileMiB: 512, MaxRunMiB: 8192}, ""},
		{BinarySettings{MaxRunMiB: 8}, "16–8192"},
	} {
		err := tc.in.check()
		if (tc.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%+v: %v, want %q", tc.in, err, tc.want)
		}
	}
	if storeName(BinarySettings{Store: "s3", Repository: "r"}) != "s3:r/wmi-flow-binary" || storeName(BinarySettings{}) != "local" {
		t.Fatal("store names")
	}
}

func TestLocalBackend(t *testing.T) {
	dir := t.TempDir()
	m := &Module{BinaryDir: dir, testIndex: newMemIndex(), testSettings: &Settings{}}
	ref, err := m.writeBinary(context.Background(), "ws", "", nil, strings.NewReader("on disk"), "d.txt", "")
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := m.readBinary(context.Background(), ref, "ws", 100)
	if err != nil || string(b) != "on disk" {
		t.Fatalf("local: %q %v", b, err)
	}
	f, _ := m.index().file(context.Background(), ref.ID)
	raw, err := os.ReadFile(localBackend{dir}.path(f.blob))
	if err != nil || bytes.Contains(raw, []byte("on disk")) {
		t.Fatalf("on disk the file is not encrypted: %v", err)
	}
	if err := m.checkStore(context.Background(), BinarySettings{Store: "local"}); err != nil {
		t.Fatalf("check: %v", err)
	}
	if left, _ := os.ReadDir(dir + "/tmp"); len(left) != 0 {
		t.Fatalf("temporary files left: %d", len(left))
	}
}

func TestConvertAndExtract(t *testing.T) {
	f := newFileRig(t)
	rows := []Item{
		{JSON: map[string]any{"name": "staff01", "cpu": 41.5, "tags": []any{"a"}}},
		{JSON: map[string]any{"name": "edge, ams", "cpu": 7.0, "ok": true}},
	}
	for _, format := range []string{"csv", "tsv", "xlsx"} {
		out := f.must("core.convertToFile", map[string]any{"format": format, "fields": []any{"name", "cpu"}}, rows)
		if len(out) != 1 || len(out[0].PairedItem) != 2 {
			t.Fatalf("%s: %v", format, out)
		}
		file := out[0].Binary["data"]
		if file.FileName != "file."+format || file.MimeType != formatTypes[format] {
			t.Fatalf("%s: %+v", format, file)
		}
		back := f.must("core.extractFromFile", map[string]any{"format": format}, out)
		got := jsonString(jsonOf(back))
		want := `[{"cpu":"41.5","name":"staff01"},{"cpu":"7","name":"edge, ams"}]`
		if format == "xlsx" {
			want = `[{"cpu":41.5,"name":"staff01"},{"cpu":7,"name":"edge, ams"}]`
		}
		if got != want {
			t.Fatalf("%s round trip: %s", format, got)
		}
	}
	// Every field, in order of first appearance; JSON for lists.
	out := f.must("core.convertToFile", map[string]any{"format": "csv"}, rows)
	if s := string(f.bytes(out[0].Binary["data"])); s != "cpu,name,tags,ok\n41.5,staff01,\"[\"\"a\"\"]\",\n7,\"edge, ams\",,true\n" {
		t.Fatalf("csv: %q", s)
	}
	// JSON of all items, of each, and NDJSON.
	out = f.must("core.convertToFile", map[string]any{"format": "json"}, rows)
	if back := f.must("core.extractFromFile", map[string]any{"format": "json"}, out); len(back) != 2 || back[1].JSON["ok"] != true {
		t.Fatalf("json: %v", back)
	}
	out = f.must("core.convertToFile", map[string]any{"format": "json", "jsonMode": "eachItem", "fileName": "{{ $json.name }}.json"}, rows)
	if len(out) != 2 || out[1].Binary["data"].FileName != "edge, ams.json" || out[1].JSON["name"] != "edge, ams" {
		t.Fatalf("json each: %v", out)
	}
	out = f.must("core.convertToFile", map[string]any{"format": "ndjson"}, rows)
	if back := f.must("core.extractFromFile", map[string]any{"format": "ndjson"}, out); len(back) != 2 || back[0].JSON["name"] != "staff01" {
		t.Fatalf("ndjson: %v", back)
	}
	// Text and base64, both ways.
	text := f.must("core.convertToFile", map[string]any{"format": "text", "sourceField": "note", "fileName": "n.txt"}, []Item{{JSON: map[string]any{"note": "héllo"}}})
	if string(f.bytes(text[0].Binary["data"])) != "héllo" {
		t.Fatal("text")
	}
	back := f.must("core.extractFromFile", map[string]any{"format": "text", "destinationField": "t"}, text)
	if back[0].JSON["t"] != "héllo" || back[0].JSON["note"] != "héllo" {
		t.Fatalf("text back: %v", back[0].JSON)
	}
	b64 := f.must("core.extractFromFile", map[string]any{"format": "base64"}, text)
	if b64[0].JSON["data"] != "aMOpbGxv" {
		t.Fatalf("base64: %v", b64[0].JSON)
	}
	file := f.must("core.convertToFile", map[string]any{"format": "base64", "fileName": "x.bin"}, b64)
	if string(f.bytes(file[0].Binary["data"])) != "héllo" {
		t.Fatal("from base64")
	}
	// Problems: a missing file, bad JSON, a bad range.
	if _, err := f.run("core.extractFromFile", map[string]any{"format": "csv", "binaryProperty": "report"}, text); err == nil || !strings.Contains(err.Error(), `no file "report"; its files are data`) {
		t.Fatalf("missing file: %v", err)
	}
	if _, err := f.run("core.extractFromFile", map[string]any{"format": "json"}, text); err == nil || !strings.Contains(err.Error(), "not valid JSON") {
		t.Fatalf("bad json: %v", err)
	}
	if p := checkProblems("core.extractFromFile", map[string]any{"format": "xlsx", "range": "D1:A1"}); !strings.Contains(p, "range") {
		t.Fatalf("range check: %q", p)
	}
}

func TestXLSX(t *testing.T) {
	data, err := xlsxWrite("Usage", [][]any{{"a", "b", "c"}, {1.0, true, "x & <y>"}, {nil, 2.5, ""}})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := xlsxRead(data, "Usage", nil)
	if err != nil || fmt.Sprint(rows) != "[[a b c] [1 true x & <y>] [<nil> 2.5 ]]" {
		t.Fatalf("read: %v %v", rows, err)
	}
	rng, _ := parseXlsxRange("B2:C3")
	rows, err = xlsxRead(data, "", rng)
	if err != nil || fmt.Sprint(rows) != "[[true x & <y>] [2.5 ]]" {
		t.Fatalf("range: %v %v", rows, err)
	}
	if _, err := xlsxRead(data, "Nope", nil); err == nil || !strings.Contains(err.Error(), "its sheets are Usage") {
		t.Fatalf("missing sheet: %v", err)
	}
	if _, err := xlsxRead([]byte("not a zip"), "", nil); err == nil {
		t.Fatal("not a workbook")
	}
	if xlsxCol(0) != "A" || xlsxCol(25) != "Z" || xlsxCol(26) != "AA" || xlsxCol(701) != "ZZ" {
		t.Fatal("columns")
	}
	// A workbook whose sheet expands past the parse limit is refused.
	var buf bytes.Buffer
	z := zip.NewWriter(&buf)
	w, _ := z.Create("xl/workbook.xml")
	io.WriteString(w, `<workbook><sheets><sheet name="S" sheetId="1"/></sheets></workbook>`)
	w, _ = z.Create("xl/worksheets/sheet1.xml")
	io.Copy(w, io.LimitReader(zeroReader{}, maxParseBytes+10))
	z.Close()
	if _, err := xlsxRead(buf.Bytes(), "", nil); !errors.Is(err, ErrBinaryLimit) {
		t.Fatalf("expanding workbook: %v", err)
	}
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = ' '
	}
	return len(p), nil
}

func TestCompressAndDecompress(t *testing.T) {
	f := newFileRig(t)
	a, b := f.put("a.txt", "text/plain", []byte("alpha")), f.put("a.txt", "text/plain", []byte("second a"))
	in := []Item{
		{JSON: map[string]any{"n": 1}, Binary: map[string]BinaryRef{"data": a}},
		{JSON: map[string]any{"n": 2}, Binary: map[string]BinaryRef{"data": b, "logo": f.put("logo.png", "image/png", []byte("\x89PNG..."))}},
	}
	zipped := f.must("core.compress", map[string]any{"format": "zip", "archiveName": "all.zip"}, in)
	if len(zipped) != 1 || zipped[0].Binary["data"].FileName != "all.zip" || zipped[0].Binary["data"].MimeType != "application/zip" {
		t.Fatalf("zip: %v", zipped)
	}
	files := f.must("core.decompress", map[string]any{}, zipped)
	var names []string
	for _, it := range files {
		names = append(names, fmt.Sprintf("%s=%s", it.JSON["path"], f.bytes(it.Binary["data"])))
	}
	sort.Strings(names)
	if strings.Join(names, ";") != "a (2).txt=second a;a.txt=alpha;logo.png=\x89PNG..." {
		t.Fatalf("unzipped: %v", names)
	}
	one := f.must("core.decompress", map[string]any{"output": "oneItem"}, zipped)
	if len(one) != 1 || len(one[0].Binary) != 3 || one[0].Binary["file_0"].FileName == "" {
		t.Fatalf("one item: %v", one)
	}
	each := f.must("core.compress", map[string]any{"zipMode": "eachItem", "archiveName": "item-{{ $json.n }}.zip", "level": "none"}, in)
	if len(each) != 2 || each[1].Binary["data"].FileName != "item-2.zip" {
		t.Fatalf("zip each: %v", each)
	}
	gz := f.must("core.compress", map[string]any{"format": "gzip", "binaryProperties": "data"}, in)
	if gz[1].Binary["data"].FileName != "a.txt.gz" || gz[1].Binary["logo"].FileName != "logo.png" {
		t.Fatalf("gzip: %v", gz[1].Binary)
	}
	back := f.must("core.decompress", map[string]any{}, gz[1:])
	if len(back) != 1 || string(f.bytes(back[0].Binary["data"])) != "second a" || back[0].JSON["path"] != "a.txt" {
		t.Fatalf("gunzip: %v", back)
	}

	// tar.gz with a link and paths that leave the archive: only the
	// regular, safe file comes out.
	var tb bytes.Buffer
	gw := gzip.NewWriter(&tb)
	tw := tar.NewWriter(gw)
	for _, e := range []struct {
		name string
		typ  byte
		body string
	}{{"dir/", tar.TypeDir, ""}, {"dir/ok.txt", tar.TypeReg, "fine"}, {"../escape.txt", tar.TypeReg, "no"}, {"/etc/passwd", tar.TypeReg, "no"}, {"link", tar.TypeSymlink, ""}} {
		_ = tw.WriteHeader(&tar.Header{Name: e.name, Typeflag: e.typ, Size: int64(len(e.body)), Mode: 0644, Linkname: "/etc/shadow"})
		_, _ = tw.Write([]byte(e.body))
	}
	tw.Close()
	gw.Close()
	tgz := f.put("logs.tar.gz", "application/gzip", tb.Bytes())
	got := f.must("core.decompress", map[string]any{}, []Item{fileItem(tgz)})
	if len(got) != 1 || got[0].JSON["path"] != "dir/ok.txt" || string(f.bytes(got[0].Binary["data"])) != "fine" {
		t.Fatalf("tar.gz: %v", got)
	}

	// Zip slip.
	var zb bytes.Buffer
	z := zip.NewWriter(&zb)
	for _, n := range []string{"../../evil.sh", "C:/win.ini", "good/file.txt"} {
		w, _ := z.Create(n)
		io.WriteString(w, n)
	}
	z.Close()
	got = f.must("core.decompress", map[string]any{}, []Item{fileItem(f.put("slip.zip", "application/zip", zb.Bytes()))})
	if len(got) != 1 || got[0].JSON["path"] != "good/file.txt" {
		t.Fatalf("zip slip: %v", got)
	}

	// An archive bomb: 32 MiB of zeros compress to a few KiB, over the
	// expansion ratio.
	var bb bytes.Buffer
	z = zip.NewWriter(&bb)
	w, _ := z.Create("zeros.bin")
	io.Copy(w, io.LimitReader(zeroReader{}, 32<<20))
	z.Close()
	_, err := f.run("core.decompress", map[string]any{}, []Item{fileItem(f.put("bomb.zip", "application/zip", bb.Bytes()))})
	if !errors.Is(err, ErrBinaryLimit) || !strings.Contains(err.Error(), "archive bomb") {
		t.Fatalf("bomb: %v", err)
	}
	// Too many entries.
	bb.Reset()
	z = zip.NewWriter(&bb)
	for i := 0; i <= maxArchiveEntries; i++ {
		z.Create(fmt.Sprintf("f%d", i))
	}
	z.Close()
	if _, err := f.run("core.decompress", map[string]any{}, []Item{fileItem(f.put("many.zip", "application/zip", bb.Bytes()))}); err == nil || !strings.Contains(err.Error(), "over 10000 entries") {
		t.Fatalf("entries: %v", err)
	}
	if _, err := f.run("core.decompress", map[string]any{}, []Item{fileItem(a)}); err == nil || !strings.Contains(err.Error(), "not a ZIP") {
		t.Fatalf("not an archive: %v", err)
	}
	if entryPath("a/./b/../c") != "" || entryPath("a/b") != "a/b" || entryPath("..") != "" {
		t.Fatal("entry paths")
	}
}

// fakeFiles is a workspace's Storage in memory.
type fakeFiles struct {
	objects map[string][]byte
	write   bool
}

func (s *fakeFiles) Files(_ context.Context, ws, user, job string, write bool) (FileStore, error) {
	if write && !s.write {
		return nil, errors.New("Write File needs a run by an operator")
	}
	return s, nil
}
func (s *fakeFiles) Get(_ context.Context, key string) (io.ReadCloser, StoredObject, error) {
	b, ok := s.objects[key]
	if !ok {
		return nil, StoredObject{}, errors.New("no such file in the workspace's storage")
	}
	return io.NopCloser(bytes.NewReader(b)), StoredObject{Key: key, Size: int64(len(b)), Modified: time.Unix(0, 0)}, nil
}
func (s *fakeFiles) Put(_ context.Context, key string, body io.Reader, size int64, _ string) error {
	b, _ := io.ReadAll(body)
	if int64(len(b)) != size {
		return fmt.Errorf("size %d, got %d", size, len(b))
	}
	s.objects[key] = b
	return nil
}
func (s *fakeFiles) Exists(_ context.Context, key string) (bool, error) {
	_, ok := s.objects[key]
	return ok, nil
}
func (s *fakeFiles) List(_ context.Context, prefix string, limit int) ([]StoredObject, error) {
	var out []StoredObject
	for k, v := range s.objects {
		if strings.HasPrefix(k, prefix) {
			out = append(out, StoredObject{Key: k, Size: int64(len(v))})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out, nil
}

func TestReadAndWriteFile(t *testing.T) {
	f := newFileRig(t)
	store := &fakeFiles{objects: map[string][]byte{"reports/a.csv": []byte("x,y\n1,2\n"), "reports/b.csv": []byte("x\n3\n"), "reports/c.txt": []byte("no"), "reports/old/d.csv": []byte("no")}}
	f.m.Storage = store
	out := f.must("core.readFile", map[string]any{"key": "reports/*.csv"}, nil)
	if len(out) != 2 || out[0].JSON["key"] != "reports/a.csv" || out[0].Binary["data"].MimeType != "text/csv" || string(f.bytes(out[1].Binary["data"])) != "x\n3\n" {
		t.Fatalf("read pattern: %v", out)
	}
	ref := f.must("core.readFile", map[string]any{"key": map[string]any{"s3": "reports/c.txt"}, "binaryProperty": "doc"}, nil)
	if len(ref) != 1 || ref[0].Binary["doc"].FileName != "c.txt" {
		t.Fatalf("read reference: %v", ref)
	}
	if _, err := f.run("core.readFile", map[string]any{"key": "missing.txt"}, nil); err == nil || !strings.Contains(err.Error(), "no such file") {
		t.Fatalf("missing: %v", err)
	}
	// Writing needs an operator, then writes and refers to the file.
	if _, err := f.run("core.writeFile", map[string]any{"key": "out/{{ $json.key }}"}, out[:1]); err == nil || !strings.Contains(err.Error(), "operator") {
		t.Fatalf("write as viewer: %v", err)
	}
	store.write = true
	w := f.must("core.writeFile", map[string]any{"key": "copy/{{ $json.key }}"}, out[:1])
	if string(store.objects["copy/reports/a.csv"]) != "x,y\n1,2\n" || fmt.Sprint(w[0].JSON["file"]) != "map[contentType:text/csv s3:copy/reports/a.csv size:8]" {
		t.Fatalf("write: %v %v", store.objects, w[0].JSON)
	}
	if _, err := f.run("core.writeFile", map[string]any{"key": "copy/reports/a.csv", "ifExists": "fail"}, out[:1]); err == nil || !strings.Contains(err.Error(), "exists already") {
		t.Fatalf("exists: %v", err)
	}
	f.m.Storage = nil
	if _, err := f.run("core.readFile", map[string]any{"key": "a"}, nil); err == nil {
		t.Fatal("read without Storage")
	}
}

func TestCodeFiles(t *testing.T) {
	f := newFileRig(t)
	in := []Item{fileItem(f.put("d.json", "application/json", []byte(`{"n": 41}`)))}
	out := f.must("core.code", map[string]any{"code": `
var n = $binary.json().n;
var file = $files.write("out.txt", "n is " + (n + 1), "text/plain");
return {json: {n: n, text: $binary.text("data"), b64: $binary.base64(), names: Object.keys($binary)}, binary: {report: file, original: $binary.data}};`}, in)
	if len(out) != 1 || out[0].JSON["n"] != 41.0 || out[0].JSON["b64"] != "eyJuIjogNDF9" || fmt.Sprint(out[0].JSON["names"]) != "[data]" {
		t.Fatalf("code: %v", out)
	}
	if string(f.bytes(out[0].Binary["report"])) != "n is 42" || out[0].Binary["original"].ID != in[0].Binary["data"].ID {
		t.Fatalf("code files: %v", out[0].Binary)
	}
	// Each item's own files; base64 writes.
	out = f.must("core.code", map[string]any{"run": "each", "code": `return {json: {}, binary: {data: $files.write("x.bin", "aGk=", "", "base64")}};`}, in)
	if string(f.bytes(out[0].Binary["data"])) != "hi" {
		t.Fatalf("base64 write: %v", out)
	}
	// A script cannot hand on a file it was not given, nor read another.
	other := f.put("secret.txt", "text/plain", []byte("secret"))
	if _, err := f.run("core.code", map[string]any{"code": fmt.Sprintf(`return {json: {}, binary: {data: {id: %q}}};`, other.ID)}, in); err == nil || !strings.Contains(err.Error(), "is not one of the items' files") {
		t.Fatalf("forged file: %v", err)
	}
	if _, err := f.run("core.code", map[string]any{"code": fmt.Sprintf(`items[0].binary.data.id = %q; return {json: {t: $binary.text()}};`, other.ID)}, in); err != nil {
		t.Fatalf("edited copy: %v", err)
	} else if out, _ := f.run("core.code", map[string]any{"code": fmt.Sprintf(`items[0].binary.data.id = %q; return {json: {t: $binary.text()}};`, other.ID)}, in); out[0][0].JSON["t"] != `{"n": 41}` {
		t.Fatalf("read went by the script's copy: %v", out[0][0].JSON)
	}
	if _, err := f.run("core.code", map[string]any{"code": `return {json: {t: $binary.text("nope")}};`}, in); err == nil || !strings.Contains(err.Error(), `no file "nope"`) {
		t.Fatalf("missing: %v", err)
	}
}

func TestHTTPRequestFiles(t *testing.T) {
	f := newFileRig(t)
	var got struct {
		ct, body, field string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/report.pdf":
			w.Header().Set("Content-Type", "application/pdf")
			w.Write([]byte("%PDF-1.7 fake"))
		case "/download":
			w.Header().Set("Content-Type", "text/csv")
			w.Header().Set("Content-Disposition", `attachment; filename="usage.csv"`)
			w.Write([]byte("a,b\n"))
		case "/fail":
			w.Header().Set("Content-Type", "application/pdf")
			w.WriteHeader(500)
			w.Write([]byte("broken"))
		case "/upload":
			got.ct = r.Header.Get("Content-Type")
			if strings.HasPrefix(got.ct, "multipart/") {
				r.ParseMultipartForm(1 << 20)
				file, h, _ := r.FormFile("attachment")
				b, _ := io.ReadAll(file)
				got.body, got.field = string(b), h.Filename+"|"+r.FormValue("note")
			} else {
				b, _ := io.ReadAll(r.Body)
				got.body = string(b)
			}
			w.Write([]byte(`{"ok": true}`))
		}
	}))
	defer srv.Close()
	f.m.testClient = srv.Client()
	run := func(params map[string]any, in ...Item) ([]Item, error) {
		out, err := f.run("core.http", params, in)
		if err != nil {
			return nil, err
		}
		return out[0], nil
	}
	out, err := run(map[string]any{"url": srv.URL + "/report.pdf"})
	if err != nil || out[0].Binary["data"].FileName != "report.pdf" || out[0].Binary["data"].MimeType != "application/pdf" || string(f.bytes(out[0].Binary["data"])) != "%PDF-1.7 fake" {
		t.Fatalf("pdf: %v %v", out, err)
	}
	out, err = run(map[string]any{"url": srv.URL + "/download", "responseFormat": "binary", "responseProperty": "csv", "fullResponse": true})
	if err != nil || out[0].Binary["csv"].FileName != "usage.csv" || out[0].JSON["statusCode"] != 200 {
		t.Fatalf("binary csv: %v %v", out, err)
	}
	if _, err := run(map[string]any{"url": srv.URL + "/fail", "retryOnStatus": false}); err == nil || !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), "broken") {
		t.Fatalf("error status read as text: %v", err)
	}
	file := fileItem(f.put("up.txt", "text/plain", []byte("upload me")))
	if _, err := run(map[string]any{"url": srv.URL + "/upload", "method": "POST", "bodyType": "binary"}, file); err != nil || got.body != "upload me" || got.ct != "text/plain" {
		t.Fatalf("binary body: %+v %v", got, err)
	}
	_, err = run(map[string]any{"url": srv.URL + "/upload", "method": "POST", "bodyType": "multipart", "fileField": "attachment",
		"bodyFields": []any{map[string]any{"name": "note", "value": "hi"}}}, file)
	if err != nil || got.body != "upload me" || got.field != "up.txt|hi" {
		t.Fatalf("multipart file: %+v %v", got, err)
	}
	if _, err := run(map[string]any{"url": srv.URL + "/upload", "method": "POST", "bodyType": "binary"}, Item{JSON: map[string]any{}}); err == nil || !strings.Contains(err.Error(), "has no files") {
		t.Fatalf("no file: %v", err)
	}
	for _, paging := range []string{"nextUrl", "pageParameter"} {
		if _, err := run(map[string]any{"url": srv.URL + "/report.pdf", "pagination": paging, "nextUrl": "{{ 'x' }}"}); err == nil || !strings.Contains(err.Error(), "not paged") {
			t.Fatalf("%s with a file: %v", paging, err)
		}
	}
}

func TestRespondWithFile(t *testing.T) {
	f := newFileRig(t)
	g := &Graph{Nodes: []Node{{ID: "hook", Name: "Hook", Type: "trigger.webhook", Parameters: map[string]any{"path": "/x"}},
		{ID: "node", Name: "Respond", Type: "core.respond", Parameters: map[string]any{"respondWith": "binary"}}}}
	r := f.graphRun(g)
	r.p.Trigger = "hook"
	in := []Item{fileItem(f.put("logo.svg", "image/svg+xml", []byte("<svg/>")))}
	c := &NodeCall{r: r, Node: &g.Nodes[1], Path: "node", Inputs: [][]Item{in}, All: in, creds: &nodeCreds{}}
	if _, err := nodeTypes["core.respond"].Run(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	resp := r.store.response
	if resp == nil || string(resp.Body) != "<svg/>" || resp.Headers["Content-Type"] != "image/svg+xml" || resp.Headers["Content-Disposition"] != `attachment; filename=logo.svg` || resp.Headers["X-Content-Type-Options"] != "nosniff" {
		t.Fatalf("respond: %+v", resp)
	}
	// At most 10 MiB, said as a response limit.
	big := []Item{fileItem(f.put("big.bin", "application/octet-stream", make([]byte, maxResponseBody+1)))}
	c = &NodeCall{r: r, Node: &g.Nodes[1], Path: "node", Inputs: [][]Item{big}, All: big, creds: &nodeCreds{}}
	if _, err := nodeTypes["core.respond"].Run(context.Background(), c); err == nil || !strings.Contains(err.Error(), "a response sends at most 10 MiB") {
		t.Fatalf("large file: %v", err)
	}
	if p := checkProblems("core.respond", map[string]any{"respondWith": "binary"}); p != "" {
		t.Fatalf("check: %q", p)
	}
}

func TestStartItemFiles(t *testing.T) {
	it := startItem(map[string]any{"name": "x", binaryInput: map[string]any{"file": map[string]any{"id": "i", "fileName": "a.png", "size": 3.0}}})
	if _, ok := it.JSON[binaryInput]; ok || it.Binary["file"].FileName != "a.png" || it.Binary["file"].Size != 3 || it.JSON["name"] != "x" {
		t.Fatalf("start item: %+v", it)
	}
	if it := startItem(map[string]any{"a": 1}); it.Binary != nil {
		t.Fatal("no files")
	}
}

func TestServeFile(t *testing.T) {
	f := newFileRig(t)
	for _, tc := range []struct {
		name, typ, inline, ct, csp, disp string
	}{
		{"a.png", "image/png", "1", "image/png", "sandbox; default-src 'none'", "inline"},
		{"page.html", "text/html", "1", "text/plain; charset=utf-8", "sandbox; default-src 'none'", "inline"},
		{"x.svg", "image/svg+xml", "1", "text/plain; charset=utf-8", "sandbox; default-src 'none'", "inline"},
		{"r.pdf", "application/pdf", "1", "application/pdf", "default-src 'none'; object-src 'self'; plugin-types application/pdf", "inline"},
		{"a.png", "image/png", "", "application/octet-stream", "sandbox", "attachment"},
		{"db.bin", "application/octet-stream", "1", "application/octet-stream", "sandbox", "attachment"},
	} {
		ref := f.put(tc.name, tc.typ, []byte("content"))
		w := httptest.NewRecorder()
		r := httptest.NewRequest("GET", "/x?inline="+tc.inline, nil)
		f.m.serveFile(w, r, ref.ID)
		h := w.Header()
		if w.Body.String() != "content" || h.Get("Content-Type") != tc.ct || h.Get("Content-Security-Policy") != tc.csp ||
			!strings.HasPrefix(h.Get("Content-Disposition"), tc.disp) || h.Get("X-Content-Type-Options") != "nosniff" || h.Get("Content-Length") != "7" {
			t.Errorf("%s inline=%s: %d %v", tc.name, tc.inline, w.Code, h)
		}
	}
	w := httptest.NewRecorder()
	f.m.serveFile(w, httptest.NewRequest("GET", "/x", nil), "00000000-0000-0000-0000-00000000dead")
	if w.Code != 404 {
		t.Fatalf("missing: %d", w.Code)
	}
	if previewKind("text/csv") != "text" || previewKind("video/mp4") != "video" || previewKind("application/zip") != "" || path.Ext("a.csv") != ".csv" {
		t.Fatal("preview kinds")
	}
}

func TestFormUploads(t *testing.T) {
	n := &Node{Type: "trigger.form", Parameters: map[string]any{"form": map[string]any{"type": "object", "required": []any{"report", "count"},
		"properties": map[string]any{"count": map[string]any{"type": "integer"}, "ok": map[string]any{"type": "boolean"},
			"note": map[string]any{"type": "string"}, "report": map[string]any{"type": "object", "format": "file"}}}}}
	files := []routes.UploadedFile{{Field: "report", FileName: "r.csv", Data: []byte("a")}, {Field: "report", FileName: "again.csv"}, {Field: "other", FileName: "x"}}
	req := map[string]any{"body": map[string]any{"count": "3", "ok": "on", "note": "7", "report": "ignored"}, "files": files}
	item, err := triggerItem(n, req)
	if err != nil || item["count"] != 3.0 || item["ok"] != true || item["note"] != "7" || item["report"] != nil {
		t.Fatalf("form item %v %v", item, err)
	}
	if kept := req["files"].([]routes.UploadedFile); len(kept) != 1 || kept[0].FileName != "r.csv" {
		t.Fatalf("files kept %+v", kept)
	}
	if _, err = triggerItem(n, map[string]any{"body": map[string]any{"count": "1"}, "files": []routes.UploadedFile{}}); err == nil || !strings.Contains(err.Error(), "Choose a file for report") {
		t.Fatalf("missing file: %v", err)
	}
	// A JSON submission keeps its values as they are.
	if item, err = triggerItem(n, map[string]any{"body": map[string]any{"count": 2.0, "note": "x"}}); err == nil {
		t.Fatalf("a JSON submission without the file: %v", item)
	}
}
