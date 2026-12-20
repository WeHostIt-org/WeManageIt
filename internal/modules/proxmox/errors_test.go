package proxmox

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// TestRefusalReason: a refusal carries Proxmox's own reason, from the
// status line and the body, as one bounded line, and never the request.
func TestRefusalReason(t *testing.T) {
	pve := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/download-url"):
			// Proxmox puts the reason in the status line.
			conn, buf, err := w.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer conn.Close()
			body := `{"data":null}`
			fmt.Fprintf(buf, "HTTP/1.1 500 storage 'local' does not support content-type 'import'\r\nContent-Type: application/json\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body)
			_ = buf.Flush()
		case strings.HasSuffix(r.URL.Path, "/qemu"):
			w.WriteHeader(500)
			fmt.Fprint(w, `{"data":null,"message":"unable to create VM 9000:\nconfig file already exists\u0007\n","errors":{"scsi0":"storage 'local' does not support content-type 'images'"}}`)
		case strings.HasSuffix(r.URL.Path, "/long"):
			w.WriteHeader(500)
			fmt.Fprintf(w, `{"message":%q}`, strings.Repeat("x", 2000))
		default:
			w.WriteHeader(500)
			fmt.Fprint(w, "not json")
		}
	}))
	defer pve.Close()
	c := &Client{base: pve.URL, token: "PVEAPIToken=x=hidden-token", http: pve.Client()}
	ctx := context.Background()
	form := url.Values{"url": {"https://example.test/image?token=form-secret"}}

	err := c.Post(ctx, "/nodes/n1/storage/local/download-url", form, nil)
	if err == nil || !strings.Contains(err.Error(), "does not support content-type 'import'") {
		t.Fatalf("status line reason: %v", err)
	}

	err = c.Post(ctx, "/nodes/n1/qemu", form, nil)
	want := "Proxmox answered 500 Internal Server Error for /nodes/n1/qemu: unable to create VM 9000: config file already exists; scsi0: storage 'local' does not support content-type 'images'"
	if err == nil || err.Error() != want {
		t.Fatalf("body reason:\n got %v\nwant %s", err, want)
	}

	err = c.Post(ctx, "/long", form, nil)
	if err == nil || len(err.Error()) > 600 || !strings.HasSuffix(err.Error(), "\u2026") {
		t.Fatalf("long reason not capped: %d bytes", len(err.Error()))
	}

	err = c.Post(ctx, "/other", form, nil)
	if err == nil || err.Error() != "Proxmox answered 500 Internal Server Error for /other" {
		t.Fatalf("no reason: %v", err)
	}
	for _, p := range []string{"/nodes/n1/storage/local/download-url", "/nodes/n1/qemu", "/other"} {
		if e := c.Post(ctx, p, form, nil); strings.Contains(e.Error(), "form-secret") || strings.Contains(e.Error(), "hidden-token") {
			t.Fatalf("request data in error: %v", e)
		}
	}
}

// TestStorageContentCheck: a template build or download is refused, in
// plain words, when the storage cannot hold the content it needs.
func TestStorageContentCheck(t *testing.T) {
	fail := false
	pve := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if fail || r.URL.Path != "/api2/json/nodes/n1/storage" {
			w.WriteHeader(500)
			return
		}
		fmt.Fprint(w, `{"data":[{"storage":"local","content":"iso,vztmpl,backup"},{"storage":"local-lvm","content":"images,rootdir"},{"storage":"nfs","content":"import, images"}]}`)
	}))
	defer pve.Close()
	c := &Client{base: pve.URL, token: "PVEAPIToken=x=y", http: pve.Client()}
	ctx := context.Background()

	err := storageLacks(ctx, c, "n1", templateNeeds(TemplateInput{ImageStorage: "local", Storage: "local-lvm"}))
	if err == nil || err.Error() != "Storage local on node n1 is not set to hold Import content. In Proxmox: Datacenter, Storage, local, Edit, Content, tick Import. Needs Proxmox VE 8.4 or newer." {
		t.Fatalf("import: %v", err)
	}
	err = storageLacks(ctx, c, "n1", templateNeeds(TemplateInput{ImageStorage: "nfs", Storage: "local"}))
	if err == nil || !strings.Contains(err.Error(), "not set to hold Disk image content") || !strings.Contains(err.Error(), "tick Disk image.") || strings.Contains(err.Error(), "8.4") {
		t.Fatalf("images: %v", err)
	}
	if err = storageLacks(ctx, c, "n1", templateNeeds(TemplateInput{ImageStorage: "nfs", Storage: "local-lvm"})); err != nil {
		t.Fatalf("both fit: %v", err)
	}
	if err = storageLacks(ctx, c, "n1", []contentNeed{{"gone", "iso"}}); err == nil || err.Error() != "Storage gone is not available on node n1" {
		t.Fatalf("missing: %v", err)
	}
	fail = true
	if err = storageLacks(ctx, c, "n1", []contentNeed{{"local", "import"}}); err != nil {
		t.Fatalf("unreadable list should leave it to Proxmox: %v", err)
	}

	inv := Inventory{Storage: []Storage{{Name: "local", Node: "n1", Content: "iso,vztmpl"}, {Name: "local", Node: "n2", Content: "import"}, {Name: "new", Node: "n1"}}}
	if err = inventoryLacks(inv, "n1", []contentNeed{{"local", "import"}}); err == nil || !strings.Contains(err.Error(), "Storage local on node n1") {
		t.Fatalf("inventory: %v", err)
	}
	if err = inventoryLacks(inv, "n2", []contentNeed{{"local", "import"}}); err != nil {
		t.Fatalf("other node: %v", err)
	}
	if err = inventoryLacks(inv, "n1", []contentNeed{{"new", "import"}}); err != nil {
		t.Fatalf("unknown content is left to the live check: %v", err)
	}
}

// TestRemoveImport: a template build removes only the exact image file an
// earlier build of the same name left, and nothing when there is none.
func TestRemoveImport(t *testing.T) {
	var deleted []string
	pve := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET" && r.URL.Path == "/api2/json/nodes/n1/storage/local/content":
			fmt.Fprint(w, `{"data":[{"volid":"local:import/debian-13-cloud.qcow2"},{"volid":"local:import/other.qcow2"},{"volid":"local:iso/debian-13-cloud.qcow2"}]}`)
		case r.Method == "DELETE":
			deleted = append(deleted, r.URL.EscapedPath())
			fmt.Fprint(w, `{"data":null}`)
		default:
			w.WriteHeader(404)
		}
	}))
	defer pve.Close()
	c := &Client{base: pve.URL, token: "PVEAPIToken=x=y", http: pve.Client()}
	note := func(string, ...any) {}
	ctx := context.Background()
	if err := removeImport(ctx, c, "n1", "local", "debian-13-cloud.qcow2", 0, note, &Module{}, io.Discard); err != nil {
		t.Fatal(err)
	}
	if len(deleted) != 1 || deleted[0] != "/api2/json/nodes/n1/storage/local/content/local:import%2Fdebian-13-cloud.qcow2" {
		t.Fatalf("deleted %v", deleted)
	}
	deleted = nil
	if err := removeImport(ctx, c, "n1", "local", "new-image.qcow2", 0, note, &Module{}, io.Discard); err != nil || len(deleted) != 0 {
		t.Fatalf("nothing to remove: %v %v", err, deleted)
	}
}
