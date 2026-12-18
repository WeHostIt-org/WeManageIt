package docs

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/flate"
	"compress/gzip"
	"fmt"
	"hash/crc32"
	"io"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
)

// noise is incompressible bytes, so an archive is as large as what it
// holds.
func noise(seed uint64, n int) []byte {
	b := make([]byte, n)
	r := rand.NewChaCha8([32]byte{byte(seed), byte(seed >> 8)})
	_, _ = r.Read(b)
	return b
}

// heapNow is the live heap after a collection.
func heapNow() uint64 {
	runtime.GC()
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}

// TestStreamArchiveBoundedMemory: a 64 MB archive, stored on disk and
// read through chunkReader as imports read it, is handed on one file at a
// time; the live heap never grows by more than a few files, far below the
// archive's size. Both zip and tar.gz.
func TestStreamArchiveBoundedMemory(t *testing.T) {
	const files, each = 32, 2 << 20
	dir := t.TempDir()
	write := func(name string, fill func(w io.Writer)) string {
		p := filepath.Join(dir, name)
		f, err := os.Create(p)
		if err != nil {
			t.Fatal(err)
		}
		fill(f)
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		return p
	}
	zipPath := write("big.zip", func(w io.Writer) {
		zw := zip.NewWriter(w)
		hw, _ := zw.Create("wiki/home.md")
		hw.Write([]byte("# Home"))
		for i := range files {
			fw, err := zw.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("wiki/assets/blob-%02d.bin", i), Method: zip.Store})
			if err != nil {
				t.Fatal(err)
			}
			fw.Write(noise(uint64(i), each))
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
	})
	tarPath := write("big.tar.gz", func(w io.Writer) {
		gz, _ := gzip.NewWriterLevel(w, gzip.BestSpeed)
		tw := tar.NewWriter(gz)
		tw.WriteHeader(&tar.Header{Name: "wiki/home.md", Typeflag: tar.TypeReg, Mode: 0o644, Size: 6})
		tw.Write([]byte("# Home"))
		for i := range files {
			tw.WriteHeader(&tar.Header{Name: fmt.Sprintf("wiki/assets/blob-%02d.bin", i), Typeflag: tar.TypeReg, Mode: 0o644, Size: each})
			tw.Write(noise(uint64(i), each))
		}
		tw.Close()
		gz.Close()
	})
	for _, p := range []string{zipPath, tarPath} {
		f, err := os.Open(p)
		if err != nil {
			t.Fatal(err)
		}
		st, _ := f.Stat()
		if st.Size() < files*each {
			t.Fatalf("%s is only %d bytes", p, st.Size())
		}
		// Read as imports do: chunk by chunk, as stored.
		fetches := 0
		ra := &chunkReader{size: st.Size(), cur: -1, fetch: func(n int64) ([]byte, error) {
			fetches++
			b := make([]byte, min(int64(importChunk), st.Size()-n*importChunk))
			_, err := f.ReadAt(b, n*importChunk)
			return b, err
		}}
		base := heapNow()
		var peak uint64
		seen, total := 0, 0
		_, err = streamArchive(ra, st.Size(), defaultImportLimits, func(sf srcFile) error {
			seen++
			total += len(sf.Data)
			if h := heapNow(); h > peak {
				peak = h
			}
			// The file being handed on is live while it is measured.
			runtime.KeepAlive(sf.Data)
			return nil
		})
		f.Close()
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		if seen != files+1 || total != files*each+6 {
			t.Fatalf("%s: %d files, %d bytes", p, seen, total)
		}
		grew := int64(peak) - int64(base)
		t.Logf("%s: %d MB archive, heap grew by %d KB", filepath.Base(p), st.Size()>>20, grew>>10)
		if grew > 16<<20 {
			t.Fatalf("%s: the heap grew by %d MB reading a %d MB archive", p, grew>>20, st.Size()>>20)
		}
		// Each chunk is fetched about once: entries are read in order.
		if want := int(st.Size()/importChunk) + 1; fetches > want*2 {
			t.Fatalf("%s: %d fetches for %d chunks", p, fetches, want)
		}
	}
}

// TestArchiveBombs: files whose headers say they are too large or packed
// too far are skipped unread; a file that unpacks to more than its header
// says is cut off there; an archive whose files together unpack beyond
// importMaxRatio times its size, or that holds too many entries, is
// refused, in zip and tar.gz.
func TestArchiveBombs(t *testing.T) {
	var visited []string
	visit := func(f srcFile) error {
		visited = append(visited, f.Path)
		return nil
	}
	zeros := func(n int) []byte { return make([]byte, n) }
	deflated := func(b []byte) []byte {
		var out bytes.Buffer
		fw, _ := flate.NewWriter(&out, flate.BestCompression)
		fw.Write(b)
		fw.Close()
		return out.Bytes()
	}
	// Single bombs are skipped, and named.
	data := zipOf(t, map[string][]byte{"home.md": []byte("# Home"), "huge.bin": zeros(30 << 20), "packed.bin": zeros(10 << 20)}, func(zw *zip.Writer) {
		// A header that lies: it claims 100 bytes, the data unpacks to 5 MB.
		w, err := zw.CreateRaw(&zip.FileHeader{Name: "liar.md", Method: zip.Deflate, CompressedSize64: uint64(len(deflated(zeros(5 << 20)))), UncompressedSize64: 100, CRC32: crc32.ChecksumIEEE(zeros(100))})
		if err != nil {
			t.Fatal(err)
		}
		w.Write(deflated(zeros(5 << 20)))
	})
	notes, err := streamArchive(bytes.NewReader(data), int64(len(data)), defaultImportLimits, visit)
	if err != nil {
		t.Fatal(err)
	}
	all := strings.Join(notes, "\n")
	if strings.Join(visited, ",") != "home.md" {
		t.Fatalf("visited %v (%s)", visited, all)
	}
	for _, want := range []string{"files larger than 25 MB: huge.bin", "packed beyond 100 to 1: packed.bin", "could not be read: liar.md"} {
		if !strings.Contains(all, want) {
			t.Errorf("notes lack %q: %s", want, all)
		}
	}
	// Many files of 1 MB each, every one just inside the per-file checks:
	// the whole unpacks beyond 100 times the archive and is refused.
	many := map[string][]byte{}
	for i := range 200 {
		many[fmt.Sprintf("f%03d.bin", i)] = zeros(1 << 20)
	}
	data = zipOf(t, many, nil)
	visited = nil
	if _, err := streamArchive(bytes.NewReader(data), int64(len(data)), defaultImportLimits, visit); err == nil || !strings.Contains(err.Error(), "times its size") {
		t.Fatalf("zip ratio: %v", err)
	}
	if len(visited) > 110 {
		t.Fatalf("read %d files of a bomb before stopping", len(visited))
	}
	// tar.gz: one file of zeros, refused as the stream unpacks.
	var tb bytes.Buffer
	gz := gzip.NewWriter(&tb)
	tw := tar.NewWriter(gz)
	tw.WriteHeader(&tar.Header{Name: "zeros.md", Typeflag: tar.TypeReg, Mode: 0o644, Size: 20 << 20})
	tw.Write(zeros(20 << 20))
	tw.Close()
	gz.Close()
	visited = nil
	if _, err := streamArchive(bytes.NewReader(tb.Bytes()), int64(tb.Len()), defaultImportLimits, visit); err == nil || !strings.Contains(err.Error(), "times its size") {
		t.Fatalf("tar.gz ratio: %v (visited %v)", err, visited)
	}
	// Too many entries: refused from the directory, before any is read.
	few := importLimits{Files: 5, Total: 1 << 20, File: 1 << 20}
	lots := map[string][]byte{}
	for i := range 11 {
		lots[fmt.Sprintf("e%02d", i)] = nil
	}
	data = zipOf(t, lots, nil)
	visited = nil
	if _, err := streamArchive(bytes.NewReader(data), int64(len(data)), few, visit); err == nil || !strings.Contains(err.Error(), "more than 5 files") || len(visited) != 0 {
		t.Fatalf("entries: %v %v", err, visited)
	}
	// The total cap still holds when the ratio is fine.
	data = zipOf(t, map[string][]byte{"a": noise(1, 600<<10), "b": noise(2, 600<<10)}, nil)
	if _, err := streamArchive(bytes.NewReader(data), int64(len(data)), few, visit); err == nil || !strings.Contains(err.Error(), "unpacks to more than 1 MB") {
		t.Fatalf("total: %v", err)
	}
}

// TestArchivePathTricks: names that leave the folder, absolute and drive
// paths, backslashes, control characters, very deep or long names, names
// that differ only in case, links and special files never reach the
// import, in zip and tar.
func TestArchivePathTricks(t *testing.T) {
	deep := strings.Repeat("d/", importMaxDepth) + "deep.md"
	long := "wiki/" + strings.Repeat("x", 300) + ".md"
	names := []string{"../up.md", "/etc/abs.md", "C:/drive.md", "c:\\win.md", "wiki\\back.md", "wiki/./../../out.md", "wiki/ctl\x01.md", "wiki/nul\x00.md", deep, long, "wiki/Home.md", "wiki/home.md", "./wiki/ok.md"}
	want := "wiki/Home.md,wiki/ok.md"
	run := func(kind string, data []byte) {
		var got []string
		notes, err := streamArchive(bytes.NewReader(data), int64(len(data)), defaultImportLimits, func(f srcFile) error {
			got = append(got, f.Path)
			return nil
		})
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		all := strings.Join(notes, "\n")
		sort.Strings(got)
		if strings.Join(got, ",") != want {
			t.Fatalf("%s: read %q; notes %s", kind, got, all)
		}
		for _, w := range []string{"could leave the import's folder", "repeats one already read", "links and special files"} {
			if !strings.Contains(all, w) {
				t.Errorf("%s: notes lack %q: %s", kind, w, all)
			}
		}
		if strings.ContainsAny(all, "\x00\x01") {
			t.Errorf("%s: a note holds a control character", kind)
		}
	}
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	for _, n := range names {
		w, err := zw.CreateHeader(&zip.FileHeader{Name: n})
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte("x"))
	}
	h := &zip.FileHeader{Name: "wiki/link.md"}
	h.SetMode(fs.ModeSymlink | 0o777)
	w, _ := zw.CreateHeader(h)
	w.Write([]byte("../../etc/passwd"))
	zw.Close()
	run("zip", zb.Bytes())

	var tb bytes.Buffer
	tw := tar.NewWriter(&tb)
	for _, n := range names {
		if strings.Contains(n, "\x00") {
			continue // tar cannot hold it
		}
		if err := tw.WriteHeader(&tar.Header{Name: n, Typeflag: tar.TypeReg, Mode: 0o644, Size: 1, Format: tar.FormatPAX}); err != nil {
			t.Fatalf("%q: %v", n, err)
		}
		tw.Write([]byte("x"))
	}
	tw.WriteHeader(&tar.Header{Name: "wiki/link.md", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd", Mode: 0o777})
	tw.WriteHeader(&tar.Header{Name: "wiki/hard.md", Typeflag: tar.TypeLink, Linkname: "wiki/Home.md", Mode: 0o644})
	tw.WriteHeader(&tar.Header{Name: "wiki/dev", Typeflag: tar.TypeChar, Mode: 0o644})
	tw.Close()
	run("tar", tb.Bytes())
}

// TestImportUploadStored: an upload is stored in chunks as it arrives,
// read from them, and the chunks are gone once read; a file that is not
// an archive is refused and leaves nothing behind.
func TestImportUploadStored(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Stored", "visibility": "internal"}, 201))
	files := map[string][]byte{"home.md": []byte("---\ntitle: Home\n---\nHello\n")}
	for i := range 3 {
		files[fmt.Sprintf("assets/a%d.bin", i)] = noise(uint64(i), 1500<<10)
	}
	archive := zipOf(t, files, nil)
	chunks := func() (n int) {
		h.t.Helper()
		if err := h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_import_chunks`).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := chunks()
	h.upload(root, "/api/docs/imports/upload?space="+s.ID+"&name=x.zip", []byte(strings.Repeat("not an archive ", 100)), 415)
	if chunks() != before {
		t.Fatal("a refused upload left chunks")
	}
	job := decode[ImportJob](t, h.upload(root, "/api/docs/imports/upload?space="+s.ID+"&name=x.zip", archive, 202))
	var stored, size int64
	if err := h.m.DB.QueryRow(h.ctx, `SELECT count(*),COALESCE(sum(octet_length(data)),0) FROM docs_import_chunks WHERE job_id=$1`, job.ID).Scan(&stored, &size); err != nil {
		t.Fatal(err)
	}
	if want := (int64(len(archive)) + importChunk - 1) / importChunk; stored != want || size != int64(len(archive)) {
		t.Fatalf("stored %d chunks of %d bytes, want %d of %d", stored, size, want, len(archive))
	}
	var inline bool
	if err := h.m.DB.QueryRow(h.ctx, `SELECT archive IS NOT NULL FROM docs_import_jobs WHERE id=$1`, job.ID).Scan(&inline); err != nil || inline {
		t.Fatalf("the archive is held in the job row too: %v", err)
	}
	h.drain()
	job = decode[ImportJob](t, h.call(root, "GET", "/api/docs/imports/"+job.ID, nil, 200))
	if job.State != "ready" || job.Counts.Pages != 1 || job.Counts.Assets != 3 {
		t.Fatalf("job %s %+v %v", job.State, job.Counts, job.Error)
	}
	if chunks() != before {
		t.Fatal("chunks kept after the archive was read")
	}
	// A cancelled import's chunks go too.
	other := decode[ImportJob](t, h.upload(root, "/api/docs/imports/upload?space="+s.ID+"&name=y.zip", archive, 202))
	h.call(root, "POST", "/api/docs/imports/"+other.ID+"/cancel", nil, 200)
	if chunks() != before {
		t.Fatal("a cancelled import kept its chunks")
	}
}
