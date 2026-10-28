package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRepositoryProblems(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "etc", "apt", "sources.list.d"), 0755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "etc", "apt", "sources.list.d", "crowdsec_crowdsec.list"), []byte("# packagecloud\ndeb [signed-by=/etc/apt/keyrings/crowdsec.gpg] https://packagecloud.io/crowdsec/crowdsec/debian/ trixie main\n"), 0644)
	os.WriteFile(filepath.Join(root, "etc", "apt", "sources.list.d", "debian.sources"), []byte("Types: deb\nURIs: https://deb.debian.org/debian\nSuites: trixie\n"), 0644)

	apt := `Hit:1 https://deb.debian.org/debian trixie InRelease
Ign:2 https://packagecloud.io/crowdsec/crowdsec/debian trixie InRelease
Err:3 https://packagecloud.io/crowdsec/crowdsec/debian trixie Release
  404  Not Found [IP: 54.183.38.243 443]
Reading package lists...
E: The repository 'https://packagecloud.io/crowdsec/crowdsec/debian trixie Release' does not have a Release file.
N: Updating from such a repository can't be done securely, and is therefore disabled by default.
W: Failed to fetch https://deb.debian.org/debian/dists/trixie/InRelease  Temporary failure resolving 'deb.debian.org'
E: The repository 'https://packagecloud.io/crowdsec/crowdsec/debian trixie Release' does not have a Release file.
`
	got := repositoryProblems("apt", apt, root)
	if len(got) != 2 {
		t.Fatalf("apt: %+v", got)
	}
	if got[0].Name != "crowdsec_crowdsec.list" || got[0].URL != "https://packagecloud.io/crowdsec/crowdsec/debian trixie" || !got[0].Error {
		t.Fatalf("apt error: %+v", got[0])
	}
	if got[1].Name != "debian.sources" || got[1].URL != "https://deb.debian.org/debian" || got[1].Error {
		t.Fatalf("apt warning: %+v", got[1])
	}

	dnf := `Errors during downloading metadata for repository 'crowdsec':
  - Curl error (6): Couldn't resolve host name for https://packagecloud.io/crowdsec/crowdsec/el/9/x86_64/repodata/repomd.xml
Error: Failed to download metadata for repo 'crowdsec': Cannot download repomd.xml`
	got = repositoryProblems("dnf", dnf, root)
	if len(got) == 0 || got[0].Name != "crowdsec" || got[0].URL == "" {
		t.Fatalf("dnf: %+v", got)
	}

	apk := "fetch https://dl-cdn.alpinelinux.org/alpine/v3.20/main/x86_64/APKINDEX.tar.gz\nWARNING: fetching https://dl-cdn.alpinelinux.org/alpine/v3.20/community: temporary error (try again later)\n"
	got = repositoryProblems("apk", apk, root)
	if len(got) != 1 || got[0].URL != "https://dl-cdn.alpinelinux.org/alpine/v3.20/community" || got[0].Error {
		t.Fatalf("apk: %+v", got)
	}

	zypper := "Retrieving repository 'crowdsec' metadata [error]\nRepository 'crowdsec' is invalid.\n[crowdsec|https://packagecloud.io/crowdsec/crowdsec/opensuse/15.5] Valid metadata not found at specified URL\n"
	got = repositoryProblems("zypper", zypper, root)
	if len(got) < 2 || got[0].Name != "crowdsec" || got[len(got)-1].URL != "https://packagecloud.io/crowdsec/crowdsec/opensuse/15.5" {
		t.Fatalf("zypper: %+v", got)
	}
}
