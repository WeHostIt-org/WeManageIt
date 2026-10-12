package agent

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestOSCheckHelper stands in for a package manager: it prints
// OSCHECK_OUTPUT and exits with OSCHECK_EXIT.
func TestOSCheckHelper(t *testing.T) {
	if os.Getenv("OSCHECK_HELPER") != "1" {
		return
	}
	fmt.Print(os.Getenv("OSCHECK_OUTPUT"))
	code, _ := strconv.Atoi(os.Getenv("OSCHECK_EXIT"))
	os.Exit(code)
}

// TestOSCheck lists pending updates with each supported package manager,
// read-only, with the age of its metadata and restart needs.
func TestOSCheck(t *testing.T) {
	t.Setenv("OSCHECK_HELPER", "1")
	var ran []string
	root := t.TempDir()
	client := &Client{config: Config{HostRoot: root}, osCommand: func(ctx context.Context, name string, args ...string) *exec.Cmd {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return exec.CommandContext(ctx, os.Args[0], "-test.run=^TestOSCheckHelper$")
	}}
	write := func(name, content string) {
		os.MkdirAll(filepath.Dir(filepath.Join(root, name)), 0755)
		os.WriteFile(filepath.Join(root, name), []byte(content), 0644)
	}
	stamp := time.Date(2026, 10, 10, 6, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		release, metadata, output, exit, command, manager, updates string
		security                                                   int
	}{
		{"ID=ubuntu\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\n", "var/lib/apt/lists/archive_Packages",
			"Listing...\nlibssl3/noble-updates,noble-security 3.0.13-0ubuntu3.4 amd64 [upgradable from: 3.0.13-0ubuntu3.1]\ncurl/noble-updates 8.5.0-2ubuntu10.5 amd64 [upgradable from: 8.5.0-2ubuntu10.4]\n",
			"0", "apt list --upgradable", "apt", "libssl3 3.0.13-0ubuntu3.1>3.0.13-0ubuntu3.4 security,curl 8.5.0-2ubuntu10.4>8.5.0-2ubuntu10.5", 1},
		{"ID=\"rocky\"\nID_LIKE=\"rhel centos fedora\"\nPRETTY_NAME=\"Rocky Linux 9.4\"\n", "var/cache/dnf/baseos.solv",
			"\nopenssl-libs.x86_64          1:3.0.7-27.el9        baseos\nkernel.x86_64                5.14.0-427.el9        baseos\n",
			"100", "dnf -q --cacheonly check-update", "dnf", "openssl-libs >1:3.0.7-27.el9,kernel >5.14.0-427.el9", 0},
		{"ID=alpine\nPRETTY_NAME=\"Alpine Linux v3.20\"\n", "var/cache/apk/APKINDEX.tar.gz",
			"busybox-1.36.1-r16 x86_64 {busybox} (GPL-2.0-only) [upgradable from: busybox-1.36.1-r15]\npy3-cryptography-42.0.8-r0 x86_64 {py3-cryptography} (Apache-2.0) [upgradable from: py3-cryptography-42.0.5-r0]\n",
			"0", "apk list -u", "apk", "busybox 1.36.1-r15>1.36.1-r16,py3-cryptography 42.0.5-r0>42.0.8-r0", 0},
		{"ID=\"opensuse-leap\"\nID_LIKE=\"suse opensuse\"\nPRETTY_NAME=\"openSUSE Leap 15.6\"\n", "var/cache/zypp/raw/repo-oss/repomd.xml",
			"Loading repository data...\nS | Repository            | Name    | Current Version | Available Version | Arch\n--+-----------------------+---------+-----------------+-------------------+-------\nv | Update repository     | openssl | 3.1.4-1.1       | 3.1.4-2.1         | x86_64\nv | SLE-Security-Updates  | glibc   | 2.38-1          | 2.38-2            | x86_64\n",
			"0", "zypper --non-interactive --no-refresh list-updates", "zypper", "openssl 3.1.4-1.1>3.1.4-2.1,glibc 2.38-1>2.38-2 security", 1},
	} {
		os.RemoveAll(root)
		write("etc/os-release", c.release)
		write(c.metadata, "metadata")
		os.Chtimes(filepath.Join(root, c.metadata), stamp, stamp)
		write("run/reboot-required", "")
		t.Setenv("OSCHECK_OUTPUT", c.output)
		t.Setenv("OSCHECK_EXIT", c.exit)
		ran = nil
		res := client.osCheck(context.Background())
		updates := []string{}
		for _, u := range res.Updates {
			s := u.Name + " " + u.Current + ">" + u.Available
			if u.Security {
				s += " security"
			}
			updates = append(updates, s)
		}
		if res.Error != "" || res.Manager != c.manager || strings.Join(updates, ",") != c.updates || res.Security != c.security ||
			len(ran) != 1 || ran[0] != "chroot "+root+" "+c.command || res.MetadataAt == nil || !res.MetadataAt.Equal(stamp) || !res.RebootRequired ||
			!strings.Contains(res.Evidence, strings.Fields(c.output)[0]) || res.Distribution == "" {
			t.Errorf("%s: %+v (ran %q, updates %q)", c.manager, res, ran, updates)
		}
	}
	// A failing package manager, an unknown system, and no host root.
	t.Setenv("OSCHECK_EXIT", "1")
	if res := client.osCheck(context.Background()); !strings.Contains(res.Error, "exited with status 1") {
		t.Errorf("failed %+v", res)
	}
	write("etc/os-release", "ID=gentoo\nPRETTY_NAME=\"Gentoo Linux\"\n")
	if res := client.osCheck(context.Background()); !strings.Contains(res.Error, "Checking updates on Gentoo Linux is not supported") {
		t.Errorf("gentoo %+v", res)
	}
	client.config.HostRoot = ""
	if res := client.osCheck(context.Background()); !strings.Contains(res.Error, "-host-root") {
		t.Errorf("no host root %+v", res)
	}
}
