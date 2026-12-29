package probe

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"io"
	"net"
	"strings"
	"testing"

	"golang.org/x/crypto/ssh"
)

// sftpTestServe answers INIT and STAT on an sftp subsystem channel; paths
// maps existing paths to their mode.
func sftpTestServe(ch io.ReadWriter, paths map[string]uint32) {
	for {
		typ, body, err := sftpRead(ch)
		if err != nil {
			return
		}
		switch typ {
		case sftpInit:
			sftpWrite(ch, sftpVersion, binary.BigEndian.AppendUint32(nil, 3))
		case sftpStat:
			id := binary.BigEndian.Uint32(body)
			path, _ := sftpString(body[4:])
			out := binary.BigEndian.AppendUint32(nil, id)
			if mode, ok := paths[path]; ok {
				out = binary.BigEndian.AppendUint32(out, sftpAttrSize|sftpAttrPermissions)
				out = binary.BigEndian.AppendUint64(out, 4096)
				out = binary.BigEndian.AppendUint32(out, mode)
				sftpWrite(ch, sftpAttrs, out)
				continue
			}
			out = binary.BigEndian.AppendUint32(out, sftpNoSuchFile)
			out = sftpAppendString(out, "No such file")
			out = sftpAppendString(out, "")
			sftpWrite(ch, sftpStatus, out)
		}
	}
}

func sftpTestServer(t *testing.T, hostKey ssh.Signer, password string, clientKey ssh.PublicKey) int {
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(_ ssh.ConnMetadata, pw []byte) (*ssh.Permissions, error) {
			if string(pw) == password {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
		PublicKeyCallback: func(_ ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if bytes.Equal(key.Marshal(), clientKey.Marshal()) {
				return nil, nil
			}
			return nil, errors.New("denied")
		},
	}
	cfg.AddHostKey(hostKey)
	paths := map[string]uint32{".": 0o040755, "/data": 0o040700, "/data/file.txt": 0o100644}
	return netTestListen(t, func(c net.Conn) {
		_, chans, reqs, err := ssh.NewServerConn(c, cfg)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(reqs)
		for nc := range chans {
			if nc.ChannelType() != "session" {
				nc.Reject(ssh.UnknownChannelType, "no")
				continue
			}
			ch, chReqs, err := nc.Accept()
			if err != nil {
				return
			}
			go func() {
				for req := range chReqs {
					ok := req.Type == "subsystem" && len(req.Payload) > 4 && string(req.Payload[4:]) == "sftp"
					req.Reply(ok, nil)
					if ok {
						go func() {
							sftpTestServe(ch, paths)
							ch.Close()
						}()
					}
				}
			}()
		}
	})
}

func TestSFTP(t *testing.T) {
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostKey, _ := ssh.NewSignerFromKey(hostPriv)
	clientPub, clientPriv, _ := ed25519.GenerateKey(rand.Reader)
	sshClientPub, _ := ssh.NewPublicKey(clientPub)
	block, err := ssh.MarshalPrivateKeyWithPassphrase(clientPriv, "", []byte("open sesame"))
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := string(pem.EncodeToMemory(block))
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	otherKey, _ := ssh.NewSignerFromKey(otherPriv)
	pinned := string(ssh.MarshalAuthorizedKey(hostKey.PublicKey()))
	fp := ssh.FingerprintSHA256(hostKey.PublicKey())

	port := sftpTestServer(t, hostKey, "hunter22", sshClientPub)
	tests := []struct {
		name    string
		ssh     SSH
		path    string
		up      bool
		message string
	}{
		{"password dir", SSH{Username: "u", AuthMethod: "password", Password: "hunter22"}, "/data", true, "/data exists (directory) (host key " + fp + ")"},
		{"default path", SSH{Username: "u", Password: "hunter22"}, "", true, ". exists (directory)"},
		{"file", SSH{Username: "u", Password: "hunter22", HostKey: pinned}, "/data/file.txt", true, "/data/file.txt exists (file)"},
		{"missing", SSH{Username: "u", Password: "hunter22", HostKey: pinned}, "/nope", false, "/nope does not exist"},
		{"wrong password", SSH{Username: "u", Password: "nope"}, "", false, "SSH: authentication failed"},
		{"key with passphrase", SSH{Username: "u", AuthMethod: "key", PrivateKey: keyPEM, Passphrase: "open sesame"}, "/data", true, "/data exists"},
		{"key wrong passphrase", SSH{Username: "u", AuthMethod: "key", PrivateKey: keyPEM, Passphrase: "nope"}, "", false, "cannot be read"},
		{"key without passphrase", SSH{Username: "u", AuthMethod: "key", PrivateKey: keyPEM}, "", false, "set its passphrase"},
		{"pin mismatch", SSH{Username: "u", Password: "hunter22", HostKey: string(ssh.MarshalAuthorizedKey(otherKey.PublicKey()))}, "", false, "does not match the pinned key"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := tt.ssh
			s := &Spec{Type: "sftp", Hostname: "127.0.0.1", Port: port, SSH: &c, SFTPPath: tt.path}
			// Unlocking a key with a passphrase is slow on a busy machine.
			s.TimeoutMs = 30000
			r := netRun(t, s, nil)
			if r.Up != tt.up || !strings.Contains(r.Message, tt.message) {
				t.Fatalf("got up=%v %q, want up=%v %q", r.Up, r.Message, tt.up, tt.message)
			}
			if tt.up && tt.ssh.HostKey != "" && strings.Contains(r.Message, "host key SHA256") {
				t.Fatalf("pinned check still reports the fingerprint: %q", r.Message)
			}
		})
	}
}

func TestSFTPValidate(t *testing.T) {
	for _, tt := range []struct {
		ssh *SSH
		err string
	}{
		{nil, "SSH settings are required"},
		{&SSH{}, "SSH username is required"},
		{&SSH{Username: "u", AuthMethod: "cert"}, "SSH auth method"},
		{&SSH{Username: "u", AuthMethod: "key"}, "SSH private key is required"},
		{&SSH{Username: "u", HostKey: "garbage"}, "authorized_keys"},
		{&SSH{Username: "u", Password: "p"}, ""},
	} {
		s := &Spec{Type: "sftp", Hostname: "h", SSH: tt.ssh}
		err := Validate(s)
		if (err == nil) != (tt.err == "") || (err != nil && !strings.Contains(err.Error(), tt.err)) {
			t.Fatalf("Validate(%+v) = %v, want %q", tt.ssh, err, tt.err)
		}
	}
}
