package server

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/agent"
)

// TestBackupS3Repositories backs up to an S3-compatible repository (rclone
// serving S3 with access keys) described by its fields: provider, endpoint,
// bucket, prefix and region, with the keys as write-only credentials.
func TestBackupS3Repositories(t *testing.T) {
	rclone := tool(t, "WMI_TEST_RCLONE", "rclone")
	f := newBackupFixture(t)
	data := filepath.Join(f.dir, "s3")
	os.MkdirAll(filepath.Join(data, "backups"), 0700)
	addr := freePort(t)
	background(t, rclone, "serve", "s3", "--addr", addr, "--auth-key", "AKIDTEST,s3-secret-key", "--force-path-style", data)
	waitTCP(t, addr)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})

	for _, bad := range []map[string]any{
		{"name": "x", "kind": "s3", "password": "p", "config": map[string]any{"provider": "aws", "bucket": "Bad_Bucket"}, "env": map[string]string{"AWS_ACCESS_KEY_ID": "a", "AWS_SECRET_ACCESS_KEY": "b"}},
		{"name": "x", "kind": "s3", "password": "p", "config": map[string]any{"provider": "minio", "bucket": "backups"}, "env": map[string]string{"AWS_ACCESS_KEY_ID": "a", "AWS_SECRET_ACCESS_KEY": "b"}},
		{"name": "x", "kind": "s3", "password": "p", "config": map[string]any{"provider": "aws", "bucket": "backups"}},
		{"name": "x", "kind": "s3", "password": "p", "config": map[string]any{"provider": "minio", "endpoint": "https://host/path", "bucket": "backups"}, "env": map[string]string{"AWS_ACCESS_KEY_ID": "a", "AWS_SECRET_ACCESS_KEY": "b"}},
		{"name": "x", "kind": "ftp", "password": "p"},
	} {
		f.call("POST", "/api/backup-repositories", bad, 400)
	}
	// AWS needs no endpoint; R2 gets the region auto.
	aws := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "aws", "kind": "s3", "password": "p",
		"config": map[string]any{"provider": "aws", "bucket": "company-backups", "prefix": "/servers/01/", "region": "eu-west-1"},
		"env":    map[string]string{"AWS_ACCESS_KEY_ID": "a", "AWS_SECRET_ACCESS_KEY": "b"}}, 200))
	var repos []struct{ ID, Kind, URL string }
	json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
	if repos[0].ID != aws || repos[0].URL != "s3:s3.amazonaws.com/company-backups/servers/01" || repos[0].Kind != "s3" {
		t.Fatalf("aws %+v", repos)
	}

	minio := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "minio", "kind": "s3", "password": "repository-password",
		"config": map[string]any{"provider": "minio", "endpoint": "http://" + addr, "bucket": "backups", "prefix": "storage-01", "region": "us-east-1"},
		"env":    map[string]string{"AWS_ACCESS_KEY_ID": "AKIDTEST", "AWS_SECRET_ACCESS_KEY": "s3-secret-key"}}, 200))
	// Editing keeps the saved keys when left empty.
	f.call("PUT", "/api/backup-repositories/"+minio, map[string]any{"name": "minio", "kind": "s3", "version": 1,
		"config": map[string]any{"provider": "minio", "endpoint": "http://" + addr, "bucket": "backups", "prefix": "storage-01", "region": "us-east-1"},
		"env":    map[string]string{"AWS_ACCESS_KEY_ID": "", "AWS_SECRET_ACCESS_KEY": ""}}, 200)
	if body := string(f.call("GET", "/api/backup-repositories", nil, 200)); strings.Contains(body, "s3-secret-key") {
		t.Fatal("credentials returned")
	}
	policy := f.policy("to-s3", []string{filepath.Join(src, "app")}, minio)
	state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
	if state != "succeeded" {
		t.Fatalf("%s:\n%s", state, output)
	}
	out, err := f.resticCmd([]string{"RESTIC_REPOSITORY=s3:http://" + addr + "/backups/storage-01", "RESTIC_PASSWORD=repository-password",
		"AWS_ACCESS_KEY_ID=AKIDTEST", "AWS_SECRET_ACCESS_KEY=s3-secret-key", "AWS_DEFAULT_REGION=us-east-1"}, "ls", "latest")
	if err != nil || !strings.Contains(out, "config.yml") {
		t.Fatalf("snapshot in S3: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(data, "backups", "storage-01", "config")); err != nil {
		t.Fatalf("the repository is not under the bucket's prefix: %v", err)
	}
}

// sshKeys makes an ed25519 key pair: the private key in OpenSSH PEM and the
// public key as authorized_keys and ssh-keyscan print it.
func sshKeys(t *testing.T) (private string, public string) {
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKey(key, "")
	if err != nil {
		t.Fatal(err)
	}
	signer, _ := ssh.NewSignerFromKey(key)
	return string(pem.EncodeToMemory(block)), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
}

// TestBackupSFTPRepositories backs up over SFTP (rclone serving SFTP) with a
// password and with a private key, through the agent's rclone, and refuses
// a server whose host key does not match.
func TestBackupSFTPRepositories(t *testing.T) {
	rclone := tool(t, "WMI_TEST_RCLONE", "rclone")
	f := newBackupFixture(t, func(c *agent.Config) { c.Rclone = rclone })
	hostKey, hostPublic := sshKeys(t)
	clientKey, clientPublic := sshKeys(t)
	os.WriteFile(filepath.Join(f.dir, "host_key"), []byte(hostKey), 0600)
	os.WriteFile(filepath.Join(f.dir, "authorized_keys"), []byte(clientPublic+"\n"), 0600)
	data := filepath.Join(f.dir, "sftp")
	os.MkdirAll(data, 0700)
	withPassword, withKey := freePort(t), freePort(t)
	background(t, rclone, "serve", "sftp", "--addr", withPassword, "--user", "backup", "--pass", "sftp-login-secret", "--key", filepath.Join(f.dir, "host_key"), data)
	background(t, rclone, "serve", "sftp", "--addr", withKey, "--user", "backup", "--authorized-keys", filepath.Join(f.dir, "authorized_keys"), "--key", filepath.Join(f.dir, "host_key"), data)
	waitTCP(t, withPassword)
	waitTCP(t, withKey)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	hostPort := func(addr string) (string, string) {
		h, p, _ := strings.Cut(addr, ":")
		return h, p
	}

	h, p := hostPort(withPassword)
	config := map[string]any{"host": h, "port": p, "user": "backup", "path": "/password-repo", "auth": "password", "hostKey": "keyscanned " + hostPublic}
	for _, bad := range []map[string]any{
		{"name": "x", "kind": "sftp", "password": "p", "config": map[string]any{"host": h, "port": p, "user": "backup", "path": "/r", "auth": "password"}, "env": map[string]string{"SFTP_PASSWORD": "x"}},
		{"name": "x", "kind": "sftp", "password": "p", "config": config},
		{"name": "x", "kind": "sftp", "password": "p", "config": map[string]any{"host": h, "port": p, "user": "backup", "path": "/r", "auth": "key", "hostKey": hostPublic}, "env": map[string]string{"SFTP_PRIVATE_KEY": "not a key"}},
	} {
		f.call("POST", "/api/backup-repositories", bad, 400)
	}
	byPassword := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "sftp-password", "kind": "sftp", "password": "repository-password",
		"config": config, "env": map[string]string{"SFTP_PASSWORD": "sftp-login-secret"}}, 200))
	h, p = hostPort(withKey)
	byKey := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "sftp-key", "kind": "sftp", "password": "repository-password",
		"config": map[string]any{"host": h, "port": p, "user": "backup", "path": "/key-repo", "auth": "key", "hostKey": hostPublic},
		"env":    map[string]string{"SFTP_PRIVATE_KEY": clientKey}}, 200))
	if body := string(f.call("GET", "/api/backup-repositories", nil, 200)); strings.Contains(body, "sftp-login-secret") || strings.Contains(body, "PRIVATE KEY") {
		t.Fatalf("credentials returned: %s", body)
	}
	policy := f.policy("to-sftp", []string{filepath.Join(src, "app")}, byPassword, byKey)
	state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
	if state != "succeeded" || strings.Contains(output, "sftp-login-secret") || strings.Contains(output, "PRIVATE KEY") {
		t.Fatalf("%s:\n%s", state, output)
	}
	for _, repo := range []string{"password-repo", "key-repo"} {
		out, err := f.resticCmd([]string{"RESTIC_REPOSITORY=" + filepath.Join(data, repo), "RESTIC_PASSWORD=repository-password"}, "ls", "latest")
		if err != nil || !strings.Contains(out, "config.yml") {
			t.Fatalf("%s: %v\n%s", repo, err, out)
		}
	}
	// The credential files are gone after the run.
	if matches, _ := filepath.Glob(filepath.Join(f.dir, "agent", "repository-*")); len(matches) != 0 {
		t.Fatalf("credential files left behind: %v", matches)
	}

	// Another server's host key fails the repository, not the backup.
	_, otherPublic := sshKeys(t)
	var repos []struct {
		ID      string
		Version int
	}
	json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
	version := 0
	for _, r := range repos {
		if r.ID == byKey {
			version = r.Version
		}
	}
	f.call("PUT", "/api/backup-repositories/"+byKey, map[string]any{"name": "sftp-key", "kind": "sftp", "version": version,
		"config": map[string]any{"host": h, "port": p, "user": "backup", "path": "/key-repo", "auth": "key", "hostKey": otherPublic},
		"env":    map[string]string{"SFTP_PRIVATE_KEY": ""}}, 200)
	state, output = f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
	if state != "failed" || !strings.Contains(output, "sftp-key: failed") || !strings.Contains(output, "sftp-password: succeeded") {
		t.Fatalf("%s:\n%s", state, output)
	}
}

// selfSigned writes a certificate and key for 127.0.0.1 and returns their
// paths and the certificate's PEM.
func selfSigned(t *testing.T, dir string) (cert, key, certPEM string) {
	priv, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "127.0.0.1"}, IPAddresses: []net.IP{net.ParseIP("127.0.0.1")},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, IsCA: true, BasicConstraintsValid: true}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(priv)
	certPEM = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
	cert, key = filepath.Join(dir, "rest.crt"), filepath.Join(dir, "rest.key")
	os.WriteFile(cert, []byte(certPEM), 0600)
	os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0600)
	return cert, key, certPEM
}

// TestBackupRESTRepositories backs up to authenticated REST servers (rclone
// serving restic's REST protocol) over HTTPS with a private CA, one of them
// append-only, which keeps its snapshots from being deleted.
func TestBackupRESTRepositories(t *testing.T) {
	rclone := tool(t, "WMI_TEST_RCLONE", "rclone")
	f := newBackupFixture(t)
	cert, key, ca := selfSigned(t, f.dir)
	plain, locked := freePort(t), freePort(t)
	os.MkdirAll(filepath.Join(f.dir, "rest-plain"), 0700)
	os.MkdirAll(filepath.Join(f.dir, "rest-locked"), 0700)
	background(t, rclone, "serve", "restic", "--addr", plain, "--user", "restic", "--pass", "rest-login-secret", "--cert", cert, "--key", key, filepath.Join(f.dir, "rest-plain"))
	background(t, rclone, "serve", "restic", "--addr", locked, "--user", "restic", "--pass", "rest-login-secret", "--cert", cert, "--key", key, "--append-only", filepath.Join(f.dir, "rest-locked"))
	waitTCP(t, plain)
	waitTCP(t, locked)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})

	for _, bad := range []map[string]any{
		{"name": "x", "kind": "rest", "password": "p", "config": map[string]any{"url": "https://user:pass@" + plain}, "env": map[string]string{"RESTIC_REST_USERNAME": "a", "RESTIC_REST_PASSWORD": "b"}},
		{"name": "x", "kind": "rest", "password": "p", "config": map[string]any{"url": "ftp://" + plain}, "env": map[string]string{"RESTIC_REST_USERNAME": "a", "RESTIC_REST_PASSWORD": "b"}},
		{"name": "x", "kind": "rest", "password": "p", "config": map[string]any{"url": "https://" + plain}},
		{"name": "x", "kind": "rest", "password": "p", "config": map[string]any{"url": "https://" + plain, "ca": "not a certificate"}, "env": map[string]string{"RESTIC_REST_USERNAME": "a", "RESTIC_REST_PASSWORD": "b"}},
	} {
		f.call("POST", "/api/backup-repositories", bad, 400)
	}
	login := map[string]string{"RESTIC_REST_USERNAME": "restic", "RESTIC_REST_PASSWORD": "rest-login-secret"}
	open := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "rest", "kind": "rest", "password": "repository-password",
		"config": map[string]any{"url": "https://" + plain + "/storage-01", "ca": ca}, "env": login}, 200))
	appendOnly := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "rest-append-only", "kind": "rest", "password": "repository-password",
		"config": map[string]any{"url": "https://" + locked + "/storage-01", "ca": ca, "appendOnly": true}, "env": login}, 200))
	var repos []struct {
		Name, URL string
		Config    map[string]any
	}
	json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
	if repos[0].URL != "rest:https://"+plain+"/storage-01/" || repos[1].Config["appendOnly"] != true {
		t.Fatalf("repositories %+v", repos)
	}
	policy := f.policy("to-rest", []string{filepath.Join(src, "app")}, open, appendOnly)
	for range 2 {
		state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
		if state != "succeeded" || strings.Contains(output, "rest-login-secret") {
			t.Fatalf("%s:\n%s", state, output)
		}
	}
	os.WriteFile(filepath.Join(f.dir, "ca.crt"), []byte(ca), 0600)
	check := func(addr string) []string {
		return []string{"RESTIC_REPOSITORY=rest:https://" + addr + "/storage-01/", "RESTIC_PASSWORD=repository-password", "RESTIC_CACERT=" + filepath.Join(f.dir, "ca.crt"),
			"RESTIC_REST_USERNAME=restic", "RESTIC_REST_PASSWORD=rest-login-secret"}
	}
	for _, addr := range []string{plain, locked} {
		if out, err := f.resticCmd(check(addr), "snapshots", "--json"); err != nil || strings.Count(out, `"short_id"`) != 2 {
			t.Fatalf("%s: %v\n%s", addr, err, out)
		}
	}
	// The append-only server refuses to delete a snapshot; the other does not.
	if out, err := f.resticCmd(check(locked), "forget", "--keep-last", "1", "--prune"); err == nil {
		t.Fatalf("the append-only server deleted snapshots:\n%s", out)
	}
	if out, err := f.resticCmd(check(plain), "forget", "--keep-last", "1"); err != nil {
		t.Fatalf("forget: %v\n%s", err, out)
	}
}

// TestBackupRcloneRepositories backs up through an rclone backend chosen by
// name with plain and secret options: rclone's S3 backend against rclone
// serving S3, with the keys as write-only secret options.
func TestBackupRcloneRepositories(t *testing.T) {
	rclone := tool(t, "WMI_TEST_RCLONE", "rclone")
	f := newBackupFixture(t, func(c *agent.Config) { c.Rclone = rclone })
	data := filepath.Join(f.dir, "s3")
	os.MkdirAll(filepath.Join(data, "rclone-bucket"), 0700)
	addr := freePort(t)
	background(t, rclone, "serve", "s3", "--addr", addr, "--auth-key", "RCLONEKEY,rclone-secret-key", "--force-path-style", data)
	waitTCP(t, addr)
	src := f.files(map[string]string{"app/config.yml": "setting: 1"})
	for _, bad := range []map[string]any{
		{"name": "x", "kind": "rclone", "password": "p", "config": map[string]any{"backend": "Google Drive", "path": "backups"}},
		{"name": "x", "kind": "rclone", "password": "p", "config": map[string]any{"backend": "drive", "path": "backups", "options": "Not An Option"}},
		{"name": "x", "kind": "rclone", "password": "p", "config": map[string]any{"backend": "drive", "path": "backups", "options": "type = s3"}},
		{"name": "x", "kind": "rclone", "password": "p", "config": map[string]any{"backend": "drive", "path": "../up"}},
	} {
		f.call("POST", "/api/backup-repositories", bad, 400)
	}
	repo := idFrom(f.call("POST", "/api/backup-repositories", map[string]any{"name": "rclone", "kind": "rclone", "password": "repository-password",
		"config": map[string]any{"backend": "s3", "path": "rclone-bucket/storage-01", "options": "provider = Other\nendpoint = http://" + addr + "\nforce_path_style = true\n# a comment\n"},
		"env":    map[string]string{"access_key_id": "RCLONEKEY", "secret_access_key": "rclone-secret-key"}}, 200))
	var repos []struct{ URL string }
	json.Unmarshal(f.call("GET", "/api/backup-repositories", nil, 200), &repos)
	if repos[0].URL != "rclone:wmiremote:rclone-bucket/storage-01" {
		t.Fatalf("url %+v", repos)
	}
	policy := f.policy("to-rclone", []string{filepath.Join(src, "app")}, repo)
	state, output := f.wait(f.call("POST", "/api/backup-policies/"+policy+"/run", nil, 202))
	if state != "succeeded" || strings.Contains(output, "rclone-secret-key") {
		t.Fatalf("%s:\n%s", state, output)
	}
	out, err := f.resticCmd([]string{"RESTIC_REPOSITORY=" + filepath.Join(data, "rclone-bucket", "storage-01"), "RESTIC_PASSWORD=repository-password"}, "ls", "latest")
	if err != nil || !strings.Contains(out, "config.yml") {
		t.Fatalf("snapshot: %v\n%s", err, out)
	}
}
