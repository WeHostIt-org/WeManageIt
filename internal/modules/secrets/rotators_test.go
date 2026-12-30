package secrets

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/ssh"

	"wemanageit/internal/platform/scram"
)

// TestScramVerifier checks the verifier against the exchange of RFC 7677.
func TestScramVerifier(t *testing.T) {
	salt, _ := base64.StdEncoding.DecodeString("W22ZaJ0SNY7soEsUEjb6gQ==")
	got, err := scram.With("pencil", salt, 4096)
	if err != nil {
		t.Fatal(err)
	}
	const want = "SCRAM-SHA-256$4096:W22ZaJ0SNY7soEsUEjb6gQ==$WG5d8oPm3OtcPnkdi4Uo7BkeZkBFzpcXkuLmtbsT4qY=:wfPLwcE6nTWhTAmQ7tl2KeoiWGPlZqQxSrmfPwDl2dU="
	if got != want {
		t.Fatalf("got %s", got)
	}
	for _, bad := range []string{"", "pässword", "a\nb"} {
		if _, err := scram.Verifier(bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
}

func TestReplacePassword(t *testing.T) {
	for _, c := range []struct{ value, want string }{
		{"plain", "NEW"},
		{"postgres://app:old%2Fpass@db.example.com:5432/shop?sslmode=require", "postgres://app:NEW@db.example.com:5432/shop?sslmode=require"},
		{"https://example.com/no-password", "NEW"},
		{"redis://:old@cache.example.com:6379", "redis://:NEW@cache.example.com:6379"},
	} {
		if got := replacePassword(c.value, "NEW"); got != c.want {
			t.Errorf("%s became %s", c.value, got)
		}
	}
	if passwordOf("postgres://app:old%2Fpass@db.example.com/shop") != "old/pass" || passwordOf("plain") != "plain" {
		t.Error("the password in a value was not found")
	}
}

func TestRotatorSettings(t *testing.T) {
	for _, r := range rotators() {
		if err := checkConfig(r, map[string]string{"unknown": "x"}); err == nil {
			t.Errorf("%s takes an unknown setting", r.Info().ID)
		}
		for _, f := range r.Info().Fields {
			if f.Required && checkConfig(r, map[string]string{}) == nil {
				t.Errorf("%s does not need %s", r.Info().ID, f.Key)
			}
		}
	}
	for n, ok := range map[string]bool{"": true, "16": true, "256": true, "15": false, "257": false, "x": false} {
		if err := checkConfig(generated{}, map[string]string{"length": n}); (err == nil) != ok {
			t.Errorf("length %q: %v", n, err)
		}
	}
	v, err := generated{}.Generate(map[string]string{"length": "40"}, "old")
	if err != nil || len(v) != 40 {
		t.Fatalf("%d characters, %v", len(v), err)
	}
}

// sshHost is an SSH server that takes the keys in home's authorized_keys
// and runs commands with sh, as a host does.
func sshHost(t *testing.T, home, sh string) (addr, fingerprint string) {
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	signer, _ := ssh.NewSignerFromKey(key)
	config := &ssh.ServerConfig{PublicKeyCallback: func(c ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
		b, _ := os.ReadFile(filepath.Join(home, ".ssh", "authorized_keys"))
		if c.User() == "deploy" && strings.Contains(string(b), base64.StdEncoding.EncodeToString(k.Marshal())) {
			return nil, nil
		}
		return nil, errors.New("denied")
	}}
	config.AddHostKey(signer)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	go func() {
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				_, chans, reqs, err := ssh.NewServerConn(conn, config)
				if err != nil {
					return
				}
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, requests, err := nc.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer ch.Close()
						for req := range requests {
							if req.Type != "exec" {
								req.Reply(false, nil)
								continue
							}
							req.Reply(true, nil)
							var in struct{ Command string }
							ssh.Unmarshal(req.Payload, &in)
							cmd := exec.Command(sh, "-c", in.Command)
							cmd.Env = append(os.Environ(), "HOME="+filepath.ToSlash(home))
							status := uint32(0)
							if cmd.Run() != nil {
								status = 1
							}
							ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{status}))
							return
						}
					}()
				}
			}()
		}
	}()
	return l.Addr().String(), ssh.FingerprintSHA256(signer.PublicKey())
}

func signerBlob(t *testing.T, value string) string {
	t.Helper()
	s, err := signerOf(value)
	if err != nil {
		t.Fatal(err)
	}
	return publicBlob(s)
}

func TestSSHKeyRotation(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh required")
	}
	ctx := context.Background()
	home := t.TempDir()
	host, fingerprint := sshHost(t, home, sh)
	how := sshKey{}
	old, err := how.Generate(nil, "host: web.example.com\nuser: deploy\n-----BEGIN")
	if err != nil || !strings.HasPrefix(old, "host: web.example.com\nuser: deploy\n-----BEGIN OPENSSH PRIVATE KEY-----") {
		t.Fatalf("the lines before the key are not kept: %v", err)
	}
	first, err := signerOf(old)
	if err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	file := filepath.Join(home, ".ssh", "authorized_keys")
	const other = "ssh-ed25519 AAAAsomebodyelse other@example.com"
	// The old key is limited, and an option names a key type itself.
	const options = `from="127.0.0.1,::1",no-port-forwarding,environment="KIND=ssh-ed25519 it's" `
	// The last line has no newline, which a careless append would join.
	if err := os.WriteFile(file, []byte(other+"\n# ssh-ed25519 "+publicBlob(first)+" noted\n"+options+"ssh-ed25519  "+publicBlob(first)+" deploy"), 0o600); err != nil {
		t.Fatal(err)
	}
	next, err := how.Generate(nil, old)
	if err != nil {
		t.Fatal(err)
	}
	x := Target{Config: map[string]string{"host": host, "user": "deploy", "fingerprint": fingerprint}, Old: old, New: next}
	if err := checkConfig(how, x.Config); err != nil {
		t.Fatal(err)
	}
	works := func(value string) bool { return how.run(ctx, x, value, "true") == nil }
	do := func(what string, f func(context.Context, Target) error) {
		t.Helper()
		if err := f(ctx, x); err != nil {
			t.Fatalf("%s: %v", what, err)
		}
	}
	do("current", how.Current)
	if how.Verify(ctx, x) == nil {
		t.Fatal("the new key works before it was added")
	}
	do("apply", how.Apply)
	do("verify", how.Verify)
	added := signerBlob(t, next)
	if b, _ := os.ReadFile(file); strings.Count(string(b), added) != 1 || !strings.Contains(string(b), "\n"+options+"ssh-ed25519 "+added+" wemanageit\n") {
		t.Fatalf("the new key does not have the old one's options: %s", b)
	}
	if !works(old) {
		t.Fatal("the old key stopped working during the overlap")
	}
	do("revert", how.Revert)
	if works(next) || !works(old) {
		t.Fatal("a revert leaves the new key or loses the old one")
	}
	do("apply again", how.Apply)
	do("revoke", how.Revoke)
	if works(old) || !works(next) {
		t.Fatal("a revoke leaves the old key or loses the new one")
	}
	if b, _ := os.ReadFile(file); !strings.Contains(string(b), other+"\n") {
		t.Fatalf("another person's key was changed: %s", b)
	}
	// Without a line for the old key, nothing is known about its limits.
	lost, _ := how.Generate(nil, next)
	x.Old, x.New = next, lost
	if err := os.WriteFile(file, []byte("# "+added+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := how.Apply(ctx, x); err == nil {
		t.Fatal("a key was added without the old key's options")
	}
	x.Config["fingerprint"] = "SHA256:" + strings.Repeat("A", 43)
	if err := how.Verify(ctx, x); err == nil || !strings.Contains(err.Error(), "host key") {
		t.Fatalf("another host key was taken: %v", err)
	}
}

// TestPostgresRotation changes the password of a role it creates. The test
// server has no TLS, so signIn compares with what it stored; how a password
// is checked over the network is TestPostgresSignIn.
func TestPostgresRotation(t *testing.T) {
	raw := os.Getenv("TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("TEST_DATABASE_URL required")
	}
	ctx := context.Background()
	admin, err := pgx.Connect(ctx, raw)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close(ctx)
	role := `Rotate "me" ` + generate(16)
	quoted := pgx.Identifier{role}.Sanitize()
	if _, err = admin.Exec(ctx, "CREATE ROLE "+quoted+" LOGIN PASSWORD 'first-password-1'"); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec(ctx, "DROP ROLE "+quoted)
	var how postgresPassword
	x := Target{Config: map[string]string{"connection": "main", "role": role}, Old: "postgres://app:first-password-1@db.example.com/shop",
		Connect: func(_ context.Context, credential, dialect string) (string, error) {
			if credential != "main" || dialect != "postgresql" {
				return "", errors.New("unknown")
			}
			return raw, nil
		}}
	if x.New, err = how.Generate(x.Config, x.Old); err != nil || !strings.HasPrefix(x.New, "postgres://app:") {
		t.Fatal("the connection string was not kept")
	}
	stored := func() (v string) {
		if err := admin.QueryRow(ctx, `SELECT rolpassword FROM pg_authid WHERE rolname=$1`, role).Scan(&v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	holds := func(value string) bool {
		parts := strings.Split(strings.ReplaceAll(stored(), "$", ":"), ":")
		rounds, _ := strconv.Atoi(parts[1])
		salt, _ := base64.StdEncoding.DecodeString(parts[2])
		want, err := scram.With(passwordOf(value), salt, rounds)
		return err == nil && want == stored()
	}
	if err = how.Current(ctx, x); !errors.Is(err, errNoVerifiedTLS) {
		t.Fatalf("a password was sent to a server without TLS: %v", err)
	}
	how.signIn = func(_ context.Context, _ Target, password string) error {
		if !holds(password) {
			return errors.New("refused")
		}
		return nil
	}
	if err = how.Current(ctx, x); err != nil {
		t.Fatal(err)
	}
	if err = how.Apply(ctx, x); err != nil {
		t.Fatal(err)
	}
	if err = how.Verify(ctx, x); err != nil || !holds(x.New) {
		t.Fatalf("the new password is not in place: %v", err)
	}
	if how.works(ctx, x, x.Old) == nil {
		t.Fatal("the old password still works")
	}
	if err = how.Revert(ctx, x); err != nil || !holds(x.Old) {
		t.Fatalf("the old password is not back: %v", err)
	}
	x.Config["role"] = admin.Config().User
	if err = how.Current(ctx, x); err == nil || !strings.Contains(err.Error(), "another account") {
		t.Fatalf("the admin account's own password was taken: %v", err)
	}
	for _, v := range []string{passwordOf(x.New), "first-password-1"} {
		if strings.Contains(err.Error(), v) {
			t.Fatal("an error holds a password")
		}
	}
}
