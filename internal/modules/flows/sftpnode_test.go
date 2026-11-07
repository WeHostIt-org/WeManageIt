package flows

import (
	"testing"
)

func TestSFTPNode(t *testing.T) {
	s := newTestSSH(t)
	f := newRemoteRig(t, s.resource(nil))
	at := func(extra map[string]any) map[string]any {
		p := map[string]any{"host": "127.0.0.1", "port": s.port()}
		for k, v := range extra {
			p[k] = v
		}
		return p
	}
	csv := f.put("report.csv", "text/csv", []byte("host,used\nweb1,95\n"))
	png := f.put("logo.png", "image/png", []byte("\x89PNG\r\n\x1a\nfake"))

	// Upload items' files, creating folders.
	up := f.must("core.sftp", at(map[string]any{"operation": "upload", "path": "/srv/exports/{{ $json.name }}"}),
		[]Item{{JSON: map[string]any{"name": "report.csv"}, Binary: map[string]BinaryRef{"data": csv}}, {JSON: map[string]any{"name": "img/logo.png"}, Binary: map[string]BinaryRef{"data": png}}})
	if len(up) != 2 || up[0].JSON["path"] != "/srv/exports/report.csv" || up[0].JSON["size"] != float64(18) || up[1].PairedItem[0].Item != 1 {
		t.Fatalf("upload: %s", jsonString(jsonOf(up)))
	}
	_, err := f.run("core.sftp", at(map[string]any{"operation": "upload", "path": "/srv/exports/report.csv", "ifExists": "fail"}), []Item{fileItem(csv)})
	wantErr(t, err, "exists already")
	_, err = f.run("core.sftp", at(map[string]any{"operation": "upload", "path": "/x"}), nil)
	wantErr(t, err, "has no files")

	// List one folder, or the whole tree.
	list := f.must("core.sftp", at(map[string]any{"operation": "list", "path": "/srv/exports"}), nil)
	if len(list) != 2 || list[0].JSON["name"] != "img" || list[0].JSON["type"] != "directory" || list[1].JSON["path"] != "/srv/exports/report.csv" || list[1].JSON["host"] != "127.0.0.1" {
		t.Fatalf("list: %s", jsonString(jsonOf(list)))
	}
	tree := f.must("core.sftp", at(map[string]any{"operation": "list", "path": "/srv", "recursive": true}), nil)
	if len(tree) != 4 || tree[len(tree)-1].JSON["path"] != "/srv/exports/report.csv" {
		t.Fatalf("tree: %s", jsonString(jsonOf(tree)))
	}

	// Download into the binary data store.
	down := f.must("core.sftp", at(map[string]any{"operation": "download", "path": "/srv/exports/img/logo.png", "binaryProperty": "logo"}), nil)
	ref := down[0].Binary["logo"]
	if ref.FileName != "logo.png" || ref.MimeType != "image/png" || string(f.bytes(ref)) != "\x89PNG\r\n\x1a\nfake" {
		t.Fatalf("download: %+v %v", ref, down[0].JSON)
	}
	_, err = f.run("core.sftp", at(map[string]any{"operation": "download", "path": "/srv/missing"}), nil)
	wantErr(t, err, "/srv/missing on 127.0.0.1")
	_, err = f.run("core.sftp", at(map[string]any{"operation": "download", "path": "/srv/exports"}), nil)
	wantErr(t, err, "not a regular file")

	// Rename, refusing to replace when told.
	f.must("core.sftp", at(map[string]any{"operation": "rename", "path": "/srv/exports/report.csv", "newPath": "/srv/archive/2026/report.csv"}), nil)
	if l := f.must("core.sftp", at(map[string]any{"operation": "list", "path": "/srv/archive/2026"}), nil); len(l) != 1 {
		t.Fatalf("renamed: %v", jsonOf(l))
	}
	f.must("core.sftp", at(map[string]any{"operation": "upload", "path": "/srv/archive/new.csv"}), []Item{fileItem(csv)})
	_, err = f.run("core.sftp", at(map[string]any{"operation": "rename", "path": "/srv/archive/new.csv", "newPath": "/srv/archive/2026/report.csv", "ifExists": "fail"}), nil)
	wantErr(t, err, "exists already")

	// Delete a file; a folder only with Include subfolders.
	f.must("core.sftp", at(map[string]any{"operation": "delete", "path": "/srv/archive/new.csv"}), nil)
	_, err = f.run("core.sftp", at(map[string]any{"operation": "delete", "path": "/srv/archive"}), nil)
	wantErr(t, err, "Include subfolders")
	f.must("core.sftp", at(map[string]any{"operation": "delete", "path": "/srv/archive", "recursive": true}), nil)
	_, err = f.run("core.sftp", at(map[string]any{"operation": "list", "path": "/srv/archive"}), nil)
	wantErr(t, err, "no such file")

	// Changes ask for an Approval unless the Credential runs unattended;
	// reads never do.
	g := newRemoteRig(t, s.resource(map[string]any{"unattended": false}))
	for _, op := range []map[string]any{{"operation": "delete", "path": "/srv/exports/img/logo.png"},
		{"operation": "rename", "path": "/srv/exports/img/logo.png", "newPath": "/x.png"}} {
		_, err = g.run("core.sftp", at(op), nil)
		wantErr(t, err, "approvals are unavailable")
	}
	g.must("core.sftp", at(map[string]any{"operation": "list", "path": "/srv/exports/img"}), nil)
}
