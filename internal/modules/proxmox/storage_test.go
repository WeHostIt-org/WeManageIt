package proxmox

import (
	"context"
	"strings"
	"testing"
)

// TestStorageChecks checks what downloads, uploads and storage definitions
// accept before anything reaches Proxmox.
func TestStorageChecks(t *testing.T) {
	for _, c := range []struct {
		content, file, sum, alg string
		ok                      bool
	}{
		{"iso", "debian-13.iso", "", "", true},
		{"iso", "debian-13.iso", strings.Repeat("a", 64), "sha256", true},
		{"vztmpl", "debian-13-standard_13.0-1_amd64.tar.zst", "", "", true},
		{"import", "noble.qcow2", "", "", true},
		{"images", "disk.raw", "", "", false},
		{"iso", "../../etc/passwd.iso", "", "", false},
		{"iso", "x.tar.gz", "", "", false},
		{"iso", "a.iso", "zz", "sha256", false},
		{"iso", "a.iso", strings.Repeat("a", 64), "crc32", false},
	} {
		if err := checkTransfer(c.content, c.file, c.sum, c.alg); (err == nil) != c.ok {
			t.Errorf("%+v: %v", c, err)
		}
	}
	good := []StorageInput{
		{Storage: "iso-nfs", Type: "nfs", Server: "10.0.0.5", Export: "/srv/iso", Content: []string{"iso", "vztmpl"}},
		{Storage: "backups", Type: "pbs", Server: "pbs.example.org", Datastore: "main", Username: "backup@pbs!pve", Password: "s3cret"},
		{Storage: "local2", Type: "dir", Path: "/mnt/data", Nodes: []string{"pve1"}},
	}
	for _, in := range good {
		f, err := storageForm(in)
		if err != nil {
			t.Fatalf("%+v: %v", in, err)
		}
		if in.Type == "pbs" && f.Get("password") != "s3cret" {
			t.Fatal("the password goes to Proxmox")
		}
	}
	for _, in := range []StorageInput{
		{Storage: "x", Type: "rbd"},
		{Storage: "x", Type: "dir", Path: "/mnt/../etc"},
		{Storage: "x", Type: "dir", Path: "relative"},
		{Storage: "x", Type: "nfs", Server: "host;rm -rf /", Export: "/e"},
		{Storage: "x", Type: "pbs", Server: "pbs", Datastore: "d", Username: "u@pbs", Password: ""},
		{Storage: "x", Type: "cifs", Server: "s", Share: "sh", Username: "u", Password: "a\nb"},
		{Storage: "x", Type: "dir", Path: "/mnt", Content: []string{"everything"}},
	} {
		if _, err := storageForm(in); err == nil {
			t.Errorf("%+v accepted", in)
		}
	}
	// Downloads never go to metadata or loopback addresses.
	for _, h := range []string{"169.254.169.254", "127.0.0.1", "::1"} {
		if checkDownloadHost(context.Background(), h) == nil {
			t.Errorf("%s accepted", h)
		}
	}
	if err := checkDownloadHost(context.Background(), "10.0.0.5"); err != nil {
		t.Errorf("a private mirror is allowed: %v", err)
	}
}
