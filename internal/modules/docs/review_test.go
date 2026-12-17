package docs

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"context"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"io"
	"net"
	"runtime"
	"strings"
	"testing"
	"time"
)

// Tests for the findings of the DW2 security review, one or more each.

// zeroPNG is a PNG of w by h black pixels whose file is tiny: what an
// attacker sends to make a server open a large image.
func zeroPNG(t *testing.T, w, h int, depth, colorType byte) []byte {
	t.Helper()
	var out bytes.Buffer
	out.Write(pngSignature)
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr, uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:], uint32(h))
	ihdr[8], ihdr[9] = depth, colorType
	out.Write(pngChunk("IHDR", ihdr))
	channels := map[byte]int{0: 1, 2: 3, 6: 4}[colorType]
	row := make([]byte, 1+w*channels*int(depth)/8)
	var z bytes.Buffer
	zw, _ := zlib.NewWriterLevel(&z, zlib.BestSpeed)
	for y := 0; y < h; y++ {
		if _, err := zw.Write(row); err != nil {
			t.Fatal(err)
		}
	}
	zw.Close()
	out.Write(pngChunk("IDAT", z.Bytes()))
	out.Write(pngChunk("IEND", nil))
	return out.Bytes()
}

// allocated is how many bytes f allocates.
func allocated(f func()) uint64 {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestImageCopiesAreBounded (finding 1): a small file that opens to a large
// 16-bit image is scaled with memory in proportion to the image and its
// copy (it used to take close to 1 GB); one that would open past the limit
// is not decoded at all; a copy is never taller than maxOutputSide.
func TestImageCopiesAreBounded(t *testing.T) {
	ctx := context.Background()
	big := zeroPNG(t, 4000, 4000, 16, 6)
	if len(big) > 1<<20 {
		t.Fatalf("test image is %d bytes", len(big))
	}
	var out []byte
	n := allocated(func() { out = displayCopy(ctx, "image/png", big, true, 2400) })
	if out == nil {
		t.Fatal("no copy made")
	}
	if cfg, err := png.DecodeConfig(bytes.NewReader(out)); err != nil || cfg.Width != 2400 || cfg.Height != 2400 {
		t.Fatalf("copy %+v %v", cfg, err)
	}
	// Decoded 4000x4000 at 8 bytes a pixel is 128 MB; the copy 23 MB.
	if n > 260<<20 {
		t.Fatalf("scaling a %d-byte image allocated %d MB", len(big), n>>20)
	}
	huge := zeroPNG(t, 8000, 8000, 16, 6)
	n = allocated(func() { out = displayCopy(ctx, "image/png", huge, true, 2400) })
	if out != nil || n > 16<<20 {
		t.Fatalf("an image past the decode limit was opened: %d MB, copy %v", n>>20, out != nil)
	}
	tall := zeroPNG(t, 1000, 20000, 8, 0)
	n = allocated(func() { out = scaled(ctx, "image/png", tall, 640) })
	if out != nil || n > 16<<20 {
		t.Fatalf("a copy taller than %d was made: %d MB", maxOutputSide, n>>20)
	}
	if decoding.peak > decodeBudget || decoding.peakRunning > decodeSlots {
		t.Fatalf("budget passed: %d bytes, %d at once", decoding.peak, decoding.peakRunning)
	}
}

// TestBudget: at most slots users at once and limit bytes; a waiter gives
// up when its context ends; more than the limit never fits.
func TestBudget(t *testing.T) {
	b := newBudget(100, 2)
	ctx := context.Background()
	if !b.take(ctx, 10) || !b.take(ctx, 10) {
		t.Fatal("first two refused")
	}
	short, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	if b.take(short, 10) {
		t.Fatal("a third ran at once")
	}
	cancel()
	b.give(10)
	if !b.take(ctx, 80) {
		t.Fatal("room not given back")
	}
	short, cancel = context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if b.take(short, 101) {
		t.Fatal("more than the limit fitted")
	}
}

// TestTenancyTables (finding 2): every table the module makes is
// tenant-owned, row-level security on.
func TestTenancyTables(t *testing.T) {
	h := newHarness(t)
	for _, table := range Tables {
		var rls bool
		var col int
		if err := h.m.DB.QueryRow(h.ctx, `SELECT c.relrowsecurity,(SELECT count(*) FROM information_schema.columns WHERE table_schema=current_schema() AND table_name=$1 AND column_name='tenant_id') FROM pg_class c WHERE c.oid=to_regclass($1)`, table).Scan(&rls, &col); err != nil {
			t.Fatalf("%s: %v", table, err)
		}
		if !rls || col != 1 {
			t.Fatalf("%s: rls %v, tenant_id %d", table, rls, col)
		}
	}
}

// TestAliasesIgnoreHiddenPages (finding 3): whether an alias may be added
// does not depend on a page its author cannot see; readers who cannot see
// the page living at the address follow the alias, those who can reach
// that page; links do not flip; an editor who sees both is told.
func TestAliasesIgnoreHiddenPages(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	editor := h.person("editor", "viewer", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Wiki"}, 201))
	putRules(h, root, "/api/docs/spaces/"+s.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": editor.id, "access": "edit"}}, 200)
	page := newPage(h, root, s.ID, "", "Runbook", "")
	secret := newPage(h, root, s.ID, "", "Secret", "")
	putRules(h, root, "/api/docs/pages/"+secret.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": editor.id, "access": "deny"}}, 200)
	linker := newPage(h, root, s.ID, "", "Linker", "See [it](secret).")
	// The answer is the same as for a free address.
	h.call(editor, "POST", "/api/docs/pages/"+page.ID+"/aliases", map[string]any{"path": "free"}, 201)
	h.call(editor, "POST", "/api/docs/pages/"+page.ID+"/aliases", map[string]any{"path": "secret"}, 201)
	if r := decode[Resolved](t, h.call(editor, "GET", "/api/docs/spaces/"+s.ID+"/resolve?path=secret", nil, 200)); r.PageID != page.ID {
		t.Fatalf("editor reached %+v", r)
	}
	if r := decode[Resolved](t, h.call(root, "GET", "/api/docs/spaces/"+s.ID+"/resolve?path=secret", nil, 200)); r.PageID != secret.ID {
		t.Fatalf("root reached %+v", r)
	}
	// For the editor the link leads to the alias's page: not broken, and
	// listed as linking to it.
	if got := decode[[]BrokenLink](t, h.call(editor, "GET", "/api/docs/spaces/"+s.ID+"/links", nil, 200)); len(got) != 0 {
		t.Fatalf("broken for editor %+v", got)
	}
	if got := decode[[]LinkedPage](t, h.call(editor, "GET", "/api/docs/pages/"+page.ID+"/backlinks", nil, 200)); len(got) != 1 || got[0].PageID != linker.ID {
		t.Fatalf("editor backlinks %+v", got)
	}
	if got := decode[[]LinkedPage](t, h.call(root, "GET", "/api/docs/pages/"+secret.ID+"/backlinks", nil, 200)); len(got) != 1 || got[0].PageID != linker.ID {
		t.Fatalf("root backlinks %+v", got)
	}
	// The editor sees no clash; root, who sees both, is told on both pages.
	for _, a := range decode[[]Alias](t, h.call(editor, "GET", "/api/docs/pages/"+page.ID+"/aliases", nil, 200)) {
		if a.Clash != nil || a.Of != nil {
			t.Fatalf("editor told of a hidden page: %+v", a)
		}
	}
	clash := false
	for _, a := range decode[[]Alias](t, h.call(root, "GET", "/api/docs/pages/"+page.ID+"/aliases", nil, 200)) {
		clash = clash || (a.Path == "secret" && a.Clash != nil && a.Clash.PageID == secret.ID)
	}
	of := decode[[]Alias](t, h.call(root, "GET", "/api/docs/pages/"+secret.ID+"/aliases", nil, 200))
	if !clash || len(of) != 1 || of[0].Of == nil || of[0].Of.PageID != page.ID {
		t.Fatalf("clash not shown: %v %+v", clash, of)
	}
	// Once the address leads somewhere for the editor, it is taken for them.

	h.call(editor, "POST", "/api/docs/pages/"+linker.ID+"/aliases", map[string]any{"path": "secret"}, 409)
}

// TestSVGStylesAreParsed (finding 4): style text is read whole, child
// elements in it are refused, and only listed at-rules and functions pass.
func TestSVGStylesAreParsed(t *testing.T) {
	wrap := func(style string) []byte {
		return []byte(`<svg xmlns="http://www.w3.org/2000/svg"><style>` + style + `</style><rect width="1" height="1"/></svg>`)
	}
	for name, style := range map[string]string{
		"child element":      `.a{fill:ur<desc/>l(https://x.example/a)}`,
		"CDATA split url":    `<![CDATA[.a{fill:ur]]><![CDATA[l(https://x.example/a)}]]>`,
		"CDATA split import": `<![CDATA[@imp]]><![CDATA[ort "https://x.example/a.css";]]>`,
		"image-set":          `.a{background:image-set("https://x.example/a.png" 1x)}`,
		"plain import":       `@import "https://x.example/a.css";`,
		"escape":             `.a{fill:u\72l(https://x.example/a)}`,
		"font url":           `@font-face{src:url(https://x.example/f.woff)}`,
		"comment open":       `.a{fill:red} /* url(https://x.example/a)`,
		"namespace":          `@namespace url(https://x.example/);`,
	} {
		if out, err := cleanSVG(wrap(style)); err == nil {
			t.Errorf("%s: kept %s", name, out)
		}
	}
	ok := `@media (max-width:10px){.a{fill:url(#g);transform:rotate(3deg) translate(1px,2px)}} .b{fill:rgb(1,2,3);font-family:"Inter"}`
	out, err := cleanSVG(wrap(ok))
	if err != nil || !strings.Contains(string(out), "url(#g)") {
		t.Fatalf("allowed style refused: %v %s", err, out)
	}
	attr := []byte(`<svg xmlns="http://www.w3.org/2000/svg"><rect style="background:image-set('https://x.example/a.png' 1x)" fill="url(#g)" transform="rotate(4)"/></svg>`)
	out, err = cleanSVG(attr)
	if err != nil || strings.Contains(string(out), "x.example") || !strings.Contains(string(out), `fill="url(#g)"`) || !strings.Contains(string(out), "rotate(4)") {
		t.Fatalf("attribute style %v %s", err, out)
	}
}

// scannerReplying is a clamd that reads a stream and answers reply; with
// endless it then writes forever.
func scannerReplying(t *testing.T, reply string, endless bool) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				r := bufio.NewReader(c)
				if cmd, _ := r.ReadString(0); cmd != "zINSTREAM\x00" {
					return
				}
				size := make([]byte, 4)
				for {
					if _, err := io.ReadFull(r, size); err != nil {
						return
					}
					n := binary.BigEndian.Uint32(size)
					if n == 0 {
						break
					}
					if _, err := io.CopyN(io.Discard, r, int64(n)); err != nil {
						return
					}
				}
				if endless {
					junk := bytes.Repeat([]byte("A"), 64<<10)
					_ = c.SetWriteDeadline(time.Now().Add(20 * time.Second))
					for {
						if _, err := c.Write(junk); err != nil {
							return
						}
					}
				}
				c.Write([]byte(reply))
			}(c)
		}
	}()
	return l.Addr().String()
}

// TestScannerIsTheInstallations (finding 5): only an administrator of the
// whole installation sets the scanner; tenants cannot name one, do not see
// its address and use it; metadata addresses are refused; at most 1 KB of
// the answer is read.
func TestScannerIsTheInstallations(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	tenantAdmin := h.person("tenant-admin", "admin", "2")
	setDocs(h, tenantAdmin, func(m map[string]any) {})
	cur := decode[Settings](t, h.call(tenantAdmin, "GET", "/api/docs/settings", nil, 200))
	in := map[string]any{"createRole": cur.CreateRole, "defaultVisibility": cur.DefaultVisibility, "maxPageKb": cur.MaxPageKB, "maxImageMb": cur.MaxImageMB, "maxPageImagesMb": cur.MaxPageImagesMB, "maxSpaceImagesMb": cur.MaxSpaceImagesMB, "autosaveSeconds": cur.AutosaveSeconds, "searchLanguage": "simple", "tocMinHeadings": 3, "fileTypes": cur.FileTypes, "maxFileMb": 25, "maxImageWidth": 2400, "scannerAddress": "10.0.0.5:3310", "version": cur.Version}
	h.call(tenantAdmin, "PUT", "/api/docs/settings", in, 403)
	addr := fakeScanner(t)
	setDocs(h, root, func(m map[string]any) { m["scannerAddress"] = addr })
	got := decode[Settings](t, h.call(tenantAdmin, "GET", "/api/docs/settings", nil, 200))
	if got.ScannerAddress != "" || !got.ScannerInstalled || got.CanSetScanner {
		t.Fatalf("tenant sees %+v", got)
	}
	if mine := decode[Settings](t, h.call(root, "GET", "/api/docs/settings", nil, 200)); mine.ScannerAddress != addr || !mine.CanSetScanner {
		t.Fatalf("installation admin sees %+v", mine)
	}
	s := decode[Space](t, h.call(tenantAdmin, "POST", "/api/docs/spaces", map[string]any{"name": "Files"}, 201))
	p := newPage(h, tenantAdmin, s.ID, "", "Files", "")
	eicar := []byte(`X5O!P%@AP[4\PZX54(P^)7CC)7}$EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*`)
	h.call(tenantAdmin, "POST", "/api/docs/pages/"+p.ID+"/attachments?name=eicar.txt", eicar, 422)
	// A scanner that answers without end is read 1 KB, at once.
	start := time.Now()
	_, err := scanBytes(context.Background(), scannerReplying(t, "", true), []byte("hello"))
	if err == nil || time.Since(start) > 5*time.Second {
		t.Fatalf("endless answer: %v after %v", err, time.Since(start))
	}
	for _, bad := range []string{"169.254.169.254:3310", "[fe80::1]:3310", "100.100.100.200:3310", "224.0.0.1:3310"} {
		if checkScannerAddress(bad) == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

// TestUnscannedFiles (finding 9): files over the scanner's limit are not
// scanned (refused when scanning is required); unscanned files go only to
// the uploader and the page's administrators unless settings say readers;
// a rescan checks them.
func TestUnscannedFiles(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	editor := h.person("editor", "viewer", "1")
	reader := h.person("reader", "viewer", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Files"}, 201))
	putRules(h, root, "/api/docs/spaces/"+s.ID+"/permissions", []map[string]string{
		{"principalKind": "user", "principalId": editor.id, "access": "edit"},
		{"principalKind": "user", "principalId": reader.id, "access": "view"},
	}, 200)
	p := newPage(h, root, s.ID, "", "Files", "")
	up := "/api/docs/pages/" + p.ID + "/attachments?name="
	setDocs(h, root, func(m map[string]any) {
		m["scannerAddress"] = scannerReplying(t, "INSTREAM size limit exceeded. ERROR\x00", false)
	})
	h.call(editor, "POST", up+"a.txt", []byte("hello"), 413)
	setDocs(h, root, func(m map[string]any) {
		m["scannerAddress"] = fakeScanner(t)
		m["scannerMaxMb"] = 1
	})
	if s := decode[Settings](t, h.call(editor, "GET", "/api/docs/settings", nil, 200)); s.ScannerMaxMB != 1 {
		t.Fatalf("scanner limit %+v", s)
	}
	large := bytes.Repeat([]byte("line of text\n"), 120000)
	h.call(editor, "POST", up+"large.txt", large, 413)
	setDocs(h, root, func(m map[string]any) { m["scannerRequired"] = false })
	a := decode[Attachment](t, h.call(editor, "POST", up+"large.txt", large, 201))
	if a.Scan != "unscanned" {
		t.Fatalf("over the limit %+v", a)
	}
	h.call(reader, "GET", a.URL, nil, 403)
	h.call(editor, "GET", a.URL, nil, 200)
	h.call(root, "GET", a.URL, nil, 200)
	if list := decode[[]Attachment](t, h.call(reader, "GET", "/api/docs/pages/"+p.ID+"/attachments", nil, 200)); len(list) != 1 || list[0].Downloadable {
		t.Fatalf("reader list %+v", list)
	}
	setDocs(h, root, func(m map[string]any) { m["unscannedDownload"] = "readers" })
	h.call(reader, "GET", a.URL, nil, 200)
	setDocs(h, root, func(m map[string]any) { m["unscannedDownload"] = "restricted"; m["scannerMaxMb"] = 25 })
	h.call(reader, "POST", "/api/docs/attachments/rescan", nil, 403)
	if p := decode[JobProgress](t, h.call(root, "POST", "/api/docs/attachments/rescan", nil, 202)); p.Unscanned != 1 {
		t.Fatalf("progress %+v", p)
	}
	if err := h.m.Drain(h.ctx); err != nil {
		t.Fatal(err)
	}
	if list := decode[[]Attachment](t, h.call(reader, "GET", "/api/docs/pages/"+p.ID+"/attachments", nil, 200)); list[0].Scan != "clean" || !list[0].Downloadable {
		t.Fatalf("after rescan %+v", list)
	}
}

// photo is a small JPEG carrying a place in its EXIF and XMP blocks and a
// comment, turned a quarter.
func photo(t *testing.T) []byte {
	var b bytes.Buffer
	if err := jpeg.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil); err != nil {
		t.Fatal(err)
	}
	seg := func(marker byte, body string) []byte {
		out := []byte{0xff, marker, 0, 0}
		binary.BigEndian.PutUint16(out[2:], uint16(len(body)+2))
		return append(out, body...)
	}
	exif := "Exif\x00\x00" + string(orientationTIFF(6)) + "GPSLatitude=55.6761N"
	out := []byte{0xff, 0xd8}
	out = append(out, seg(0xe1, exif)...)
	out = append(out, seg(0xe1, "http://ns.adobe.com/xap/1.0/\x00<x:xmpmeta>GPSLongitude</x:xmpmeta>")...)
	out = append(out, seg(0xfe, "Camera serial 1234")...)
	return append(out, b.Bytes()[2:]...)
}

// TestOwnerAndImageMetadata (finding 10): people who do not administer a
// page make only themselves its owner; every JPEG and PNG is shown without
// its metadata (the orientation kept), and the original goes to editors
// only.
func TestOwnerAndImageMetadata(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	editor := h.person("editor", "viewer", "1")
	reader := h.person("reader", "viewer", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Photos"}, 201))
	putRules(h, root, "/api/docs/spaces/"+s.ID+"/permissions", []map[string]string{
		{"principalKind": "user", "principalId": editor.id, "access": "edit"},
		{"principalKind": "user", "principalId": reader.id, "access": "view"},
	}, 200)
	p := newPage(h, root, s.ID, "", "Trip", "")
	props := "/api/docs/pages/" + p.ID + "/properties"
	h.call(editor, "PUT", props, map[string]any{"ownerId": reader.id}, 403)
	h.call(editor, "PUT", props, map[string]any{"ownerId": editor.id}, 200)
	h.call(editor, "PUT", props, map[string]any{"ownerId": editor.id, "tags": []string{"x"}}, 200)
	h.call(root, "PUT", props, map[string]any{"ownerId": reader.id}, 200)
	h.call(editor, "PUT", props, map[string]any{"ownerId": reader.id, "tags": []string{"y"}}, 200)

	img := photo(t)
	a := decode[Attachment](t, h.call(editor, "POST", "/api/docs/pages/"+p.ID+"/attachments?name=trip.jpg", img, 201))
	if !a.Optimised {
		t.Fatalf("no clean copy %+v", a)
	}
	shown := rawCall(h, reader, "GET", a.URL, nil).Body.Bytes()
	for _, bad := range []string{"GPSL", "Camera serial", "xmpmeta"} {
		if bytes.Contains(shown, []byte(bad)) {
			t.Fatalf("shown copy kept %q", bad)
		}
	}
	if o := jpegOrientation(shown); o != 6 {
		t.Fatalf("orientation %d", o)
	}
	if _, err := jpeg.Decode(bytes.NewReader(shown)); err != nil {
		t.Fatalf("copy does not decode: %v", err)
	}
	h.call(reader, "GET", a.URL+"?original=1", nil, 403)
	if orig := rawCall(h, editor, "GET", a.URL+"?original=1", nil).Body.Bytes(); !bytes.Equal(orig, img) {
		t.Fatal("original changed")
	}
	withText := pngWithChunkBeforeIDAT(realPNG(t, 20, 20), pngChunk("tEXt", []byte("Location\x00Somewhere Street 1")))
	b := decode[Attachment](t, h.call(editor, "POST", "/api/docs/pages/"+p.ID+"/attachments?name=small.png", withText, 201))
	if shown := rawCall(h, reader, "GET", b.URL, nil).Body.Bytes(); !b.Optimised || bytes.Contains(shown, []byte("Somewhere")) {
		t.Fatalf("PNG text kept: %+v", b)
	}
}

// TestRestoreRefreshesLinks (finding 11): a restored page's links count
// again as written.
func TestRestoreRefreshesLinks(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Wiki"}, 201))
	target := newPage(h, root, s.ID, "", "Target", "")
	from := newPage(h, root, s.ID, "", "From", "See [t](target).")
	h.call(root, "DELETE", "/api/docs/pages/"+from.ID, map[string]any{}, 200)
	// Its links were not recorded (written before DW2, or lost).
	if _, err := h.m.DB.Exec(h.ctx, `DELETE FROM docs_links WHERE page_id=$1`, from.ID); err != nil {
		t.Fatal(err)
	}
	h.call(root, "POST", "/api/docs/pages/"+from.ID+"/restore", map[string]any{}, 200)
	if got := decode[[]LinkedPage](t, h.call(root, "GET", "/api/docs/pages/"+target.ID+"/backlinks", nil, 200)); len(got) != 1 || got[0].PageID != from.ID {
		t.Fatalf("backlinks after restore %+v", got)
	}
}

// TestRightsBeforeLimits (findings 6 and 7): search, Linked From and Check
// Links filter by rights in the query, so pages the caller cannot read,
// however many, never push out the ones they can.
func TestRightsBeforeLimits(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	editor := h.person("editor", "viewer", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Many"}, 201))
	putRules(h, root, "/api/docs/spaces/"+s.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": editor.id, "access": "edit"}}, 200)
	hidden := newPage(h, root, s.ID, "", "Aaa Hidden", "")
	putRules(h, root, "/api/docs/pages/"+hidden.ID+"/permissions", []map[string]string{{"principalKind": "user", "principalId": editor.id, "access": "deny"}}, 200)
	visible := newPage(h, root, s.ID, "", "Alpha Visible", "")
	target := newPage(h, root, s.ID, "", "Target", "")
	for _, sql := range []string{
		`INSERT INTO docs_pages(id,tenant_id,space_id,parent_id,position,slug,title,body) SELECT gen_random_uuid(),1,$1,$2,g,'p'||g,'alpha '||g,'' FROM generate_series(1,10001) g`,
		`INSERT INTO docs_links(tenant_id,page_id,space_id,href,last_seg) SELECT 1,$2,$1,'target','target' FROM generate_series(1,5001)`,
		`INSERT INTO docs_links(tenant_id,page_id,space_id,href,last_seg) SELECT 1,$2,$1,'nowhere','nowhere' FROM generate_series(1,20001)`,
	} {
		if _, err := h.m.DB.Exec(h.ctx, sql, s.ID, hidden.ID); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := indexPages(h.ctx, h.m.DB, `q.search IS NULL`); err != nil {
		t.Fatal(err)
	}
	if _, err := h.m.DB.Exec(h.ctx, `UPDATE docs_pages SET updated_at=now()-interval '1 day' WHERE id=$1`, visible.ID); err != nil {
		t.Fatal(err)
	}
	linker := newPage(h, root, s.ID, "", "Zzz Linker", "See [t](target) and [m](missing).")
	got := decode[[]SearchResult](t, h.call(editor, "GET", "/api/docs/search?q=alpha", nil, 200))
	if len(got) != 1 || got[0].PageID != visible.ID {
		t.Fatalf("search found %d, want the visible page", len(got))
	}
	// Words match as the start of longer ones, without ILIKE.
	if got := decode[[]SearchResult](t, h.call(editor, "GET", "/api/docs/search?q=visi", nil, 200)); len(got) != 1 {
		t.Fatalf("prefix search %+v", got)
	}
	if got := decode[[]LinkedPage](t, h.call(editor, "GET", "/api/docs/pages/"+target.ID+"/backlinks", nil, 200)); len(got) != 1 || got[0].PageID != linker.ID {
		t.Fatalf("backlinks %+v", got)
	}
	broken := decode[[]BrokenLink](t, h.call(editor, "GET", "/api/docs/spaces/"+s.ID+"/links", nil, 200))
	if len(broken) != 1 || broken[0].PageID != linker.ID || broken[0].Href != "missing" {
		t.Fatalf("broken links %+v", broken)
	}
}

// TestLanguageChangeInBackground (finding 8): a new search language is
// applied after the settings are saved, in batches, with progress; pages
// written meanwhile are in the new language at once.
func TestLanguageChangeInBackground(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Sprache"}, 201))
	for _, title := range []string{"Laufende Sicherungen", "Zweite Seite", "Dritte Seite"} {
		newPage(h, root, s.ID, "", title, "")
	}
	setDocs(h, root, func(m map[string]any) { m["searchLanguage"] = "german" })
	got := decode[Settings](t, h.call(root, "GET", "/api/docs/settings", nil, 200))
	if got.Jobs == nil || got.Jobs.Search != 3 {
		t.Fatalf("progress %+v", got.Jobs)
	}
	fresh := newPage(h, root, s.ID, "", "Neue Sicherungen", "")
	var lang string
	if err := h.m.DB.QueryRow(h.ctx, `SELECT search_lang FROM docs_pages WHERE id=$1`, fresh.ID).Scan(&lang); err != nil || lang != "german" {
		t.Fatalf("new page in %q %v", lang, err)
	}
	if err := h.m.Drain(h.ctx); err != nil {
		t.Fatal(err)
	}
	if got := decode[Settings](t, h.call(root, "GET", "/api/docs/settings", nil, 200)); got.Jobs.Search != 0 {
		t.Fatalf("left %+v", got.Jobs)
	}
	if res := decode[[]SearchResult](t, h.call(root, "GET", "/api/docs/search?q=Sicherung", nil, 200)); len(res) != 2 {
		t.Fatalf("stemmed search %+v", res)
	}
}

// TestBackgroundWorkOnOlderRows (finding 8): links, stored bytes and image
// metadata of rows written before DW2 are done in batches after start.
func TestBackgroundWorkOnOlderRows(t *testing.T) {
	h := newHarness(t)
	root := h.person("root", "admin", "1")
	s := decode[Space](t, h.call(root, "POST", "/api/docs/spaces", map[string]any{"name": "Old"}, 201))
	target := newPage(h, root, s.ID, "", "Target", "")
	from := newPage(h, root, s.ID, "", "From", "See [t](target).")
	a := decode[Attachment](t, h.call(root, "POST", "/api/docs/pages/"+from.ID+"/attachments?name=trip.jpg", photo(t), 201))
	// As DW1 left them.
	for _, sql := range []string{
		`UPDATE docs_pages SET links_indexed=false`,
		`DELETE FROM docs_links`,
		`UPDATE docs_attachments a SET data=b.data,meta_checked=false,display_sha256='' FROM docs_blobs b WHERE b.sha256=a.sha256`,
	} {
		if _, err := h.m.DB.Exec(h.ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	got := decode[Settings](t, h.call(root, "GET", "/api/docs/settings", nil, 200))
	if got.Jobs.Links != 2 || got.Jobs.Files != 1 {
		t.Fatalf("pending %+v", got.Jobs)
	}
	if err := h.m.Drain(h.ctx); err != nil {
		t.Fatal(err)
	}
	got = decode[Settings](t, h.call(root, "GET", "/api/docs/settings", nil, 200))
	if got.Jobs.Links != 0 || got.Jobs.Files != 0 {
		t.Fatalf("left %+v", got.Jobs)
	}
	var inRow int
	_ = h.m.DB.QueryRow(h.ctx, `SELECT count(*) FROM docs_attachments WHERE data IS NOT NULL`).Scan(&inRow)
	if inRow != 0 {
		t.Fatalf("%d attachments keep their bytes", inRow)
	}
	if shown := rawCall(h, root, "GET", a.URL, nil).Body.Bytes(); bytes.Contains(shown, []byte("GPSL")) {
		t.Fatal("old image still shows its place")
	}
	if got := decode[[]LinkedPage](t, h.call(root, "GET", "/api/docs/pages/"+target.ID+"/backlinks", nil, 200)); len(got) != 1 {
		t.Fatalf("backlinks %+v", got)
	}
}
