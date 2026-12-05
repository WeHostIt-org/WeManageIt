package backuppolicies

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net"
	"regexp"
	"strconv"
	"strings"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/backupenv"
)

// rcloneKey is rclone's fixed key for "obscured" configuration values.
// Obscuring keeps values out of plain sight in rclone's configuration; it
// is not encryption (Core keeps the real secrets encrypted).
var rcloneKey = []byte{
	0x9c, 0x93, 0x5b, 0x48, 0x73, 0x0a, 0x55, 0x4d,
	0x6b, 0xfd, 0x7c, 0x63, 0xc8, 0x86, 0xa9, 0x2b,
	0xd3, 0x90, 0x19, 0x8e, 0xb8, 0x12, 0x8a, 0xfb,
	0xf4, 0xde, 0x16, 0x2b, 0x8b, 0x95, 0xf6, 0x38,
}

// obscure encodes a value as rclone obscure does.
func obscure(v string) string {
	block, _ := aes.NewCipher(rcloneKey)
	out := make([]byte, aes.BlockSize+len(v))
	iv := out[:aes.BlockSize]
	if _, err := rand.Read(iv); err != nil {
		panic(err)
	}
	cipher.NewCTR(block, iv).XORKeyStream(out[aes.BlockSize:], []byte(v))
	return base64.RawURLEncoding.EncodeToString(out)
}

// knownHosts checks SSH host keys (one per line, as ssh-keyscan prints
// them, with or without the host) and writes them for host and port.
func knownHosts(keys, host string, port int) (string, error) {
	var lines []string
	name := host
	if port != 22 {
		name = "[" + host + "]:" + strconv.Itoa(port)
	}
	for _, line := range strings.Split(strings.ReplaceAll(keys, "\r", ""), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		fields := strings.Fields(line)
		// "host type key" from ssh-keyscan: drop the host.
		if len(fields) >= 3 && !strings.Contains(fields[0], "ssh-") && !strings.HasPrefix(fields[0], "ecdsa-") {
			fields = fields[1:]
		}
		if len(fields) < 2 {
			return "", errors.New("Enter host keys as ssh-keyscan prints them, such as ssh-ed25519 AAAA…")
		}
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(fields[0] + " " + fields[1]))
		if err != nil {
			return "", errors.New("A host key is not a valid SSH public key")
		}
		lines = append(lines, name+" "+key.Type()+" "+base64.StdEncoding.EncodeToString(key.Marshal()))
	}
	if len(lines) == 0 {
		return "", errors.New("Enter the server's SSH host key, so " + product() + " can verify it is talking to the right server (ssh-keyscan -t ed25519 host)")
	}
	return strings.Join(lines, "\n") + "\n", nil
}

// sftpDestination describes an SFTP repository, reached through rclone's
// SFTP client (bundled with the agent) by restic's rclone backend. Its
// password or private key stays in the write-only variables until a run.
func sftpDestination(config map[string]any, d *destination) error {
	host := str(config, "host")
	if host == "" || strings.ContainsAny(host, " /@:[]") && net.ParseIP(strings.Trim(host, "[]")) == nil {
		return errors.New("Enter the SFTP server's host name or address")
	}
	host = strings.Trim(host, "[]")
	port := 22
	if p := str(config, "port"); p != "" {
		n, err := strconv.Atoi(p)
		if err != nil || n < 1 || n > 65535 {
			return errors.New("Enter a port from 1 to 65535")
		}
		port = n
	}
	user := str(config, "user")
	if user == "" || strings.ContainsAny(user, " @:/\x00") {
		return errors.New("Enter the SFTP user")
	}
	dir := str(config, "path")
	if dir == "" || strings.ContainsAny(dir, "\x00\r\n") || strings.Contains(dir, "..") {
		return errors.New("Enter the repository's directory on the SFTP server, such as /backups/storage-01")
	}
	hosts, err := knownHosts(str(config, "hostKey"), host, port)
	if err != nil {
		return err
	}
	auth := str(config, "auth")
	switch auth {
	case "password":
		d.secrets = []string{"SFTP_PASSWORD"}
	case "key":
		d.secrets = []string{"SFTP_PRIVATE_KEY"}
	default:
		return errors.New("Choose password or private key authentication")
	}
	const remote = "RCLONE_CONFIG_WMISFTP_"
	d.url = "rclone:wmisftp:" + dir
	for k, v := range map[string]string{"TYPE": "sftp", "HOST": host, "PORT": strconv.Itoa(port), "USER": user,
		"KNOWN_HOSTS_FILE": "${file:known_hosts}", "SHELL_TYPE": "none", "MD5SUM_COMMAND": "none", "SHA1SUM_COMMAND": "none"} {
		d.env[remote+k] = v
	}
	d.files["known_hosts"] = hosts
	d.build = func(env map[string]string) {
		if pw, ok := env["SFTP_PASSWORD"]; ok {
			delete(env, "SFTP_PASSWORD")
			if auth == "password" {
				env[remote+"PASS"] = obscure(pw)
			}
		}
		if key, ok := env["SFTP_PRIVATE_KEY"]; ok {
			delete(env, "SFTP_PRIVATE_KEY")
			if auth == "key" {
				d.files["key"] = strings.TrimSpace(key) + "\n"
				env[remote+"KEY_FILE"] = "${file:key}"
			}
		}
	}
	return nil
}

// checkPrivateKey refuses SSH private keys that cannot be parsed (or need
// a passphrase).
func checkPrivateKey(pem string) error {
	if pem == "" {
		return nil
	}
	if _, err := ssh.ParsePrivateKey([]byte(strings.TrimSpace(pem) + "\n")); err != nil {
		return errors.New("Enter an unencrypted SSH private key in OpenSSH or PEM format")
	}
	return nil
}

var (
	rcloneBackend = regexp.MustCompile(`^[a-z][a-z0-9]{1,30}$`)
	rcloneOption  = regexp.MustCompile(`^[a-z][a-z0-9_]{0,63}$`)
)

// rcloneOptions reads options written one per line as key = value.
func rcloneOptions(text string) (map[string]string, error) {
	out := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r", ""), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !ok || !rcloneOption.MatchString(k) {
			return nil, errors.New("Write rclone options one per line as key = value, with lowercase keys such as region = eu-west-1")
		}
		if k == "type" {
			return nil, errors.New("Choose the backend in its own field, not as an option")
		}
		out[k] = v
	}
	return out, nil
}

// rcloneDestination describes a repository on any rclone backend (Google
// Drive, OneDrive, Azure Blob and the rest), reached by restic's rclone
// backend. Plain options are fields; secret options (tokens, keys) are
// write-only variables named in lowercase, as rclone names them.
func rcloneDestination(config map[string]any, d *destination) error {
	backend := str(config, "backend")
	if !rcloneBackend.MatchString(backend) {
		return errors.New("Enter the rclone backend, such as drive, onedrive, azureblob or s3")
	}
	path := strings.TrimSpace(str(config, "path"))
	if strings.ContainsAny(path, "\x00\r\n") || strings.Contains(path, "..") {
		return errors.New("Enter the repository's path on the backend, such as backups/storage-01")
	}
	options, err := rcloneOptions(str(config, "options"))
	if err != nil {
		return err
	}
	const remote = "RCLONE_CONFIG_WMIREMOTE_"
	d.url = "rclone:wmiremote:" + path
	d.env[remote+"TYPE"] = backend
	for k, v := range options {
		d.env[remote+strings.ToUpper(k)] = v
	}
	// Options that run programs (ssh, *_command, …) or touch files on the
	// server are refused; the write-only ones are checked with the rest of
	// the variables (checkRepositoryEnv), and the agent checks again.
	if err := backupenv.Check(d.url, d.env); err != nil {
		return err
	}
	d.build = func(env map[string]string) {
		for k, v := range env {
			if rcloneOption.MatchString(k) {
				delete(env, k)
				env[remote+strings.ToUpper(k)] = v
			}
		}
	}
	return nil
}
