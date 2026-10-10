package agent

import (
	"archive/tar"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
)

// packageFiles are the operating system release and package database files
// a host inventory needs: dpkg, apk and rpm (Berkeley DB, NDB and SQLite).
var packageFiles = []string{
	"etc/os-release", "usr/lib/os-release", "etc/lsb-release", "etc/alpine-release", "etc/debian_version",
	"etc/redhat-release", "etc/centos-release", "etc/rocky-release", "etc/almalinux-release", "etc/oracle-release",
	"etc/system-release", "etc/SuSE-release", "etc/photon-release",
	"var/lib/dpkg/status", "lib/apk/db/installed",
	"var/lib/rpm/rpmdb.sqlite", "var/lib/rpm/Packages.db", "var/lib/rpm/Packages",
	"usr/lib/sysimage/rpm/rpmdb.sqlite", "usr/lib/sysimage/rpm/Packages.db", "usr/lib/sysimage/rpm/Packages",
}

// packageDirs hold one package database file per package (distroless dpkg).
var packageDirs = []string{"var/lib/dpkg/status.d"}

const maxPackageBytes = 512 << 20

// packages streams a tar archive of the host's package databases from
// -host-root, for Core to build the host's SBOM. Paths are opened through
// os.Root, so links cannot lead outside the host root.
func (c *Client) packages(out io.Writer) error {
	if c.config.HostRoot == "" {
		return errors.New("Host access is not enabled on this server. Restart the agent with -host-root")
	}
	root, err := os.OpenRoot(c.config.HostRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	names := append([]string{}, packageFiles...)
	for _, dir := range packageDirs {
		entries, err := fs.ReadDir(root.FS(), dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if e.Type().IsRegular() {
				names = append(names, path.Join(dir, e.Name()))
			}
		}
	}
	tw := tar.NewWriter(out)
	var total int64
	for _, name := range names {
		f, err := root.Open(name)
		if err != nil {
			continue
		}
		info, err := f.Stat()
		if err != nil || !info.Mode().IsRegular() {
			f.Close()
			continue
		}
		if total += info.Size(); total > maxPackageBytes {
			f.Close()
			return errors.New("The host's package databases are larger than 512 MiB")
		}
		err = tw.WriteHeader(&tar.Header{Name: name, Mode: 0644, Size: info.Size(), ModTime: info.ModTime(), Typeflag: tar.TypeReg})
		if err == nil {
			_, err = io.Copy(tw, io.LimitReader(f, info.Size()))
		}
		f.Close()
		if err != nil {
			return err
		}
	}
	return tw.Close()
}
