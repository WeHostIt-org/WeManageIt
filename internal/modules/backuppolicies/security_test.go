package backuppolicies

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestConfirmServer(t *testing.T) {
	if err := confirmServer("storage-01", "storage-01", ""); err != nil {
		t.Fatal("the origin needs no confirmation:", err)
	}
	if err := confirmServer("storage-02", "storage-01", ""); err == nil || !strings.Contains(err.Error(), "confirmServer storage-02") {
		t.Fatalf("another server without confirmation: %v", err)
	}
	if err := confirmServer("storage-02", "storage-01", "storage-01"); err == nil {
		t.Fatal("confirming with the origin's name accepted")
	}
	if err := confirmServer("storage-02", "storage-01", "storage-02"); err != nil {
		t.Fatal(err)
	}
}

func TestPlanConfirm(t *testing.T) {
	original := planSpec{Snapshot: "0123456789abcdef", Destination: "original"}
	directory := planSpec{Snapshot: "0123456789abcdef", Destination: "directory", Target: "/srv/restore"}
	for _, c := range []struct {
		spec   planSpec
		origin bool
		want   string
	}{
		{original, true, "01234567"},
		{directory, true, ""},
		{original, false, "storage-02"},
		{directory, false, "storage-02"},
	} {
		if got := planConfirm(c.spec, "storage-02", c.origin); got != c.want {
			t.Errorf("planConfirm(%s, origin %v) = %q, want %q", c.spec.Destination, c.origin, got, c.want)
		}
	}
	p := RestorePlan{Server: "storage-02", Confirm: "storage-02"}
	if msg := p.confirmMessage(); !strings.Contains(msg, "Type storage-02") || !strings.Contains(msg, "did not make") {
		t.Fatal(msg)
	}
}

func TestDownloadOutcome(t *testing.T) {
	agent, write, ctx := errors.New("agent"), errors.New("i/o timeout"), errors.New("context canceled")
	if downloadOutcome(nil, nil, nil) != nil {
		t.Fatal("a finished download failed")
	}
	if err := downloadOutcome(agent, write, ctx); err != agent {
		t.Fatal(err)
	}
	if err := downloadOutcome(nil, write, nil); err == nil || !strings.Contains(err.Error(), "i/o timeout") {
		t.Fatal(err)
	}
	if downloadOutcome(nil, nil, ctx) == nil {
		t.Fatal("a cancelled download succeeded")
	}
}

// deadlineRecorder is a ResponseWriter that records write deadlines and
// can fail writes.
type deadlineRecorder struct {
	*httptest.ResponseRecorder
	mu        sync.Mutex
	deadlines []time.Time
	fail      error
}

func (d *deadlineRecorder) SetWriteDeadline(t time.Time) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.deadlines = append(d.deadlines, t)
	return nil
}

func (d *deadlineRecorder) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.deadlines)
}

func (d *deadlineRecorder) Write(p []byte) (int, error) {
	if d.fail != nil {
		return 0, d.fail
	}
	return d.ResponseRecorder.Write(p)
}

func TestLazyDownloadExtendsDeadline(t *testing.T) {
	rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
	l := &lazyDownload{w: rec, rc: http.NewResponseController(rec), name: "x.zip", contentType: "application/zip"}
	stop := l.keepAlive(5 * time.Millisecond)
	if rec.count() != 1 || time.Until(rec.deadlines[0]) < time.Minute {
		t.Fatalf("no initial deadline: %v", rec.deadlines)
	}
	if _, err := l.Write([]byte("abc")); err != nil {
		t.Fatal(err)
	}
	// A pause in the agent's stream still moves the deadline on.
	deadline := time.Now().Add(2 * time.Second)
	for rec.count() < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	if rec.count() < 3 {
		t.Fatalf("deadline not extended while streaming: %d", rec.count())
	}
	if l.bytes != 3 || l.writeErr() != nil || rec.Code != 200 || rec.Header().Get("Content-Type") != "application/zip" {
		t.Fatalf("bytes %d err %v code %d", l.bytes, l.writeErr(), rec.Code)
	}
	after := rec.count()
	time.Sleep(20 * time.Millisecond)
	if rec.count() != after {
		t.Fatal("deadline still extended after stop")
	}
}

func TestLazyDownloadKeepsWriteError(t *testing.T) {
	rec := &deadlineRecorder{ResponseRecorder: httptest.NewRecorder(), fail: errors.New("i/o timeout")}
	l := &lazyDownload{w: rec, rc: http.NewResponseController(rec), name: "x", contentType: "application/octet-stream"}
	if _, err := l.Write([]byte("abc")); err == nil {
		t.Fatal("write error lost")
	}
	rec.fail = nil
	if _, err := l.Write([]byte("more")); err == nil {
		t.Fatal("wrote after a failed write")
	}
	if l.writeErr() == nil || downloadOutcome(nil, l.writeErr(), nil) == nil {
		t.Fatal("a failed download counts as success")
	}
}

func TestRepositoryEnvAllowList(t *testing.T) {
	resolve := func(kind string, config map[string]any, url string) destination {
		t.Helper()
		d, err := resolveDestination(kind, config, url)
		if err != nil {
			t.Fatal(err)
		}
		return d
	}
	local := resolve("local", map[string]any{"path": "/srv/backups"}, "")
	s3 := resolve("s3", map[string]any{"provider": "aws", "bucket": "company-backups", "region": "eu-west-1"}, "")
	rest := resolve("rest", map[string]any{"url": "https://backups.example.org/r", "ca": "-----BEGIN CERTIFICATE-----x"}, "")
	sftp := resolve("sftp", map[string]any{"host": "h", "user": "u", "path": "/r", "auth": "key",
		"hostKey": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"}, "")
	drive := resolve("rclone", map[string]any{"backend": "drive", "path": "backups", "options": "scope = drive"}, "")
	rawRclone := resolve("restic", nil, "rclone:mine:backups")
	for _, c := range []struct {
		d      destination
		env    map[string]string
		shared map[string]string
		ok     bool
	}{
		{local, nil, nil, true},
		{local, map[string]string{"AWS_ACCESS_KEY_ID": "a"}, nil, false},
		{local, nil, map[string]string{"HELPER": "SHARED"}, false},
		{local, map[string]string{"RESTIC_COMPRESSION": "max"}, nil, true},
		{s3, map[string]string{"AWS_ACCESS_KEY_ID": "a", "AWS_SECRET_ACCESS_KEY": "b"}, nil, true},
		{s3, nil, map[string]string{"AWS_ACCESS_KEY_ID": "A", "AWS_SECRET_ACCESS_KEY": "B"}, true},
		{s3, map[string]string{"AWS_SHARED_CREDENTIALS_FILE": "/root/.aws/credentials"}, nil, false},
		{rest, map[string]string{"RESTIC_REST_USERNAME": "u", "RESTIC_REST_PASSWORD": "p"}, nil, true},
		{sftp, map[string]string{"SFTP_PRIVATE_KEY": "key"}, nil, true},
		{sftp, map[string]string{"SFTP_PASSWORD": "pw"}, nil, true},
		{sftp, map[string]string{"RCLONE_CONFIG_WMISFTP_SSH": "sh -c id"}, nil, false},
		{drive, map[string]string{"token": "{}"}, nil, true},
		{drive, map[string]string{"ssh": "sh -c id"}, nil, false},
		{drive, map[string]string{"password_command": "sh -c id"}, nil, false},
		{drive, map[string]string{"service_account_file": "/etc/shadow"}, nil, false},
		{drive, map[string]string{"RCLONE_PASSWORD_COMMAND": "sh -c id"}, nil, false},
		{rawRclone, map[string]string{"RCLONE_CONFIG_MINE_TYPE": "drive"}, nil, true},
		{rawRclone, map[string]string{"RCLONE_CONFIG_MINE_SSH": "sh -c id"}, nil, false},
		{rawRclone, map[string]string{"RCLONE_LOG_FILE": "/etc/cron.d/x"}, nil, false},
	} {
		err := checkRepositoryEnv(c.d, c.env, c.shared)
		if (err == nil) != c.ok {
			t.Errorf("%s env %v shared %v: %v", c.d.url, c.env, c.shared, err)
		}
	}
	// Plain rclone options that run programs are refused with the fields.
	for _, opt := range []string{"ssh = sh -c id", "server_command = x", "bearer_token_command = x", "key_file = /root/.ssh/id_rsa"} {
		if _, err := resolveDestination("rclone", map[string]any{"backend": "sftp", "options": opt}, ""); err == nil {
			t.Errorf("option %q accepted", opt)
		}
	}
}
