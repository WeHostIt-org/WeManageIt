package hostinfo

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
)

// Folder operations serve software that may use one folder on the host, such
// as a plugin's connection.folders (plugin API 20), rather than a person
// browsing files. They follow no link the software did not see: the folder's
// path is resolved first, what it leads to is checked, it is opened one name
// at a time refusing links, and the file itself is opened without following
// one. Keys, credentials, the agent's own files and the like are refused for
// reading too, wherever links lead.
//
// They are their own actions, so an agent from before them answers "Unknown
// host operation" instead of doing less checking.
const (
	FolderList  = "folder-list"
	FolderRead  = "folder-read"
	FolderWrite = "folder-write"
)

// privateFolders are paths no folder operation may be in, besides the ones
// host changes never touch (protect.go): the kernel's, run-time sockets,
// accounts, keys and credential stores.
var privateFolders = []string{
	"/proc", "/sys", "/dev", "/run", "/var/run", "/lost+found",
	// Accounts and sign-in.
	"/etc/shadow", "/etc/shadow-", "/etc/gshadow", "/etc/gshadow-", "/etc/sudoers", "/etc/sudoers.d", "/etc/pam.d", "/etc/security",
	"/etc/krb5.keytab", "/etc/sssd", "/var/lib/sss", "/etc/ldap.secret",
	// Keys.
	"/etc/ssh", "/etc/ssl/private", "/etc/pki", "/etc/letsencrypt", "/etc/wireguard", "/etc/openvpn", "/etc/ipsec.d", "/etc/ipsec.secrets",
	"/etc/swanctl", "/etc/tailscale", "/var/lib/tailscale", "/etc/NetworkManager/system-connections", "/etc/wpa_supplicant", "/etc/cloudflared",
	// Container runtimes and clusters.
	"/etc/containers", "/etc/containerd", "/var/lib/containers", "/etc/crio", "/var/lib/crio", "/etc/kubernetes", "/var/lib/kubelet",
	"/etc/rancher", "/var/lib/rancher", "/var/lib/etcd", "/var/snap/docker",
	// WeManageIt and secret managers.
	"/var/lib/wemanageit", "/etc/vault.d", "/var/lib/vault", "/opt/vault", "/etc/credstore", "/etc/credstore.encrypted", "/var/lib/systemd",
	"/etc/teleport.yaml", "/var/lib/teleport", "/etc/crowdsec",
}

// privateNames are folders that hold keys and credentials in any home.
var privateNames = []string{".ssh", ".gnupg", ".docker", ".aws", ".azure", ".kube", ".gcloud", ".oci", ".password-store", ".vault-token", ".netrc", ".pgpass", ".git-credentials", ".step"}

// sharedFolders hold other software's files, so they are nobody's folder.
var sharedFolders = []string{"/", "/etc", "/root", "/home", "/var", "/srv", "/opt", "/mnt", "/media", "/tmp", "/var/tmp", "/var/lib", "/etc/ssl"}

// PrivatePath names the private place the host path p is, or is in: "" for
// none.
func PrivatePath(p string) string {
	in := func(s string) bool { return p == s || strings.HasPrefix(p, s+"/") }
	protectMu.RLock()
	defer protectMu.RUnlock()
	for _, list := range [][]string{privateFolders, protectedChanges, protectExtra} {
		for _, s := range list {
			if in(s) {
				return s
			}
		}
	}
	for _, name := range strings.Split(p, "/") {
		if slices.Contains(privateNames, name) {
			return name
		}
	}
	// Under any home, and root's: ~/.config/gcloud and the like.
	if i := strings.Index(p+"/", "/.config/"); i >= 0 {
		return "/.config"
	}
	return ""
}

// CheckFolder refuses a folder that software may not be given: a private
// one, or one that is everyone's.
func CheckFolder(dir string) error {
	if slices.Contains(sharedFolders, dir) {
		return &Error{403, dir + " holds other software's files; use a folder of its own in it"}
	}
	if s := PrivatePath(dir); s != "" {
		return &Error{403, dir + " is in " + s + ", which may hold keys or run the server"}
	}
	return nil
}

// openFolder opens the folder dir for a folder operation. Links in its path
// are resolved and what they lead to is checked; it is then opened name by
// name, so a name swapped for a link meanwhile is refused.
func openFolder(root, dir string) (*os.Root, string, error) {
	if err := CheckFolder(dir); err != nil {
		return nil, "", err
	}
	r, err := open(root)
	if err != nil {
		return nil, "", err
	}
	real, err := resolveIn(r, dir)
	if err == nil {
		if cerr := CheckFolder(real); cerr != nil {
			err = &Error{403, dir + " leads to " + cerr.Error()}
		}
	}
	if err != nil {
		r.Close()
		return nil, "", fileError(err)
	}
	for _, name := range strings.Split(strings.TrimPrefix(real, "/"), "/") {
		next, err := step(r, name)
		r.Close()
		if err != nil {
			return nil, "", fileError(err)
		}
		r = next
	}
	return r, real, nil
}

// errSwapped refuses a folder that became a link while it was opened.
var errSwapped = &Error{409, "A folder in this path changed while it was opened"}

// step opens the folder name in r, refusing a link.
func step(r *os.Root, name string) (*os.Root, error) {
	info, err := r.Lstat(name)
	if err != nil {
		return nil, err
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		return nil, errSwapped
	}
	if !info.IsDir() {
		return nil, &Error{400, "Not a directory"}
	}
	next, err := r.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if now, err := next.Stat("."); err != nil || !os.SameFile(info, now) {
		next.Close()
		return nil, errSwapped
	}
	return next, nil
}

// folderFile splits a file's path and opens its folder.
func folderFile(root, p string) (*os.Root, string, string, error) {
	clean, err := CleanPath(p)
	if err != nil {
		return nil, "", "", err
	}
	if clean == "/" {
		return nil, "", "", &Error{400, "Name a file"}
	}
	if s := PrivatePath(clean); s != "" {
		return nil, "", "", &Error{403, clean + " is in " + s + ", which may hold keys or run the server"}
	}
	d, real, err := openFolder(root, path.Dir(clean))
	if err != nil {
		return nil, "", "", err
	}
	if s := PrivatePath(path.Join(real, path.Base(clean))); s != "" {
		d.Close()
		return nil, "", "", &Error{403, clean + " leads into " + s + ", which may hold keys or run the server"}
	}
	return d, path.Base(clean), clean, nil
}

// ListFolder lists a folder as List does.
func ListFolder(root, p string) (*Listing, error) {
	clean, err := CleanPath(p)
	if err != nil {
		return nil, err
	}
	d, _, err := openFolder(root, clean)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	return listIn(d, clean, ".")
}

// ReadFolderFile reads a regular file as Read does, never through a link.
func ReadFolderFile(root, p string) (*File, error) {
	d, name, clean, err := folderFile(root, p)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	f, info, err := openPlain(d, name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	limit := &Error{400, fmt.Sprintf("File exceeds the %d MiB download limit", MaxFileBytes>>20)}
	if info.Size() > MaxFileBytes {
		return nil, limit
	}
	content, err := io.ReadAll(io.LimitReader(f, MaxFileBytes+1))
	if err != nil {
		return nil, fileError(err)
	}
	if len(content) > MaxFileBytes {
		return nil, limit
	}
	sum := sha256.Sum256(content)
	return &File{Path: clean, Name: name, Size: int64(len(content)), Modified: info.ModTime().UTC(), SHA256: hex.EncodeToString(sum[:]), Content: content}, nil
}

var errPlain = &Error{400, "Only a regular file can be used here, not a link"}

// openPlain opens the regular file name in d without following a link, and
// checks that what it opened is what it looked at.
func openPlain(d *os.Root, name string) (*os.File, fs.FileInfo, error) {
	before, err := d.Lstat(name)
	if err != nil {
		return nil, nil, fileError(err)
	}
	if !before.Mode().IsRegular() {
		return nil, nil, errPlain
	}
	f, err := openNoFollow(d, name, readFlag, 0)
	if err != nil {
		return nil, nil, fileError(err)
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) {
		f.Close()
		return nil, nil, errPlain
	}
	return f, info, nil
}

// WriteFolderFile replaces or creates a regular file as Write does, in a
// folder opened without following links and never over a link.
func WriteFolderFile(root, p string, c Change, src io.Reader) (*Entry, error) {
	if _, _, err := changeable(root, p); err != nil {
		return nil, err
	}
	d, name, _, err := folderFile(root, p)
	if err != nil {
		return nil, err
	}
	defer d.Close()
	info, err := d.Lstat(name)
	if err == nil && !info.Mode().IsRegular() {
		return nil, errPlain
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, changeError(err)
	}
	return writeIn(d, name, c, src)
}
