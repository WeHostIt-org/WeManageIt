package selfupgrade

import "testing"

func TestEligible(t *testing.T) {
	for image, want := range map[string]bool{
		"registry.wehostit.org/wehostit_staff/wemanageit/server:latest": true,
		"registry.wehostit.org/wehostit_staff/wemanageit/server":        true,
		"localhost:5000/wemanageit/agent":                               true,
		"localhost:5000/wemanageit/agent:latest":                        true,
		"registry.wehostit.org/wehostit_staff/wemanageit/server:1.4.0":  false,
		"registry.wehostit.org/wehostit_staff/wemanageit/server:1":      false,
		"wemanageit/server:latest@sha256:0123":                          false,
		"":                                                              false,
	} {
		if got, reason := Eligible(image); got != want || (!got && reason == "") {
			t.Errorf("Eligible(%q) = %v %q, want %v", image, got, reason, want)
		}
	}
}

func TestRepositoryAndTag(t *testing.T) {
	for image, want := range map[string][2]string{
		"registry.wehostit.org/wehostit_staff/wemanageit/server:latest": {"registry.wehostit.org/wehostit_staff/wemanageit/server", "latest"},
		"registry.wehostit.org/wehostit_staff/wemanageit/server":        {"registry.wehostit.org/wehostit_staff/wemanageit/server", "latest"},
		"localhost:5000/wemanageit/agent":                               {"localhost:5000/wemanageit/agent", "latest"},
		"localhost:5000/wemanageit/agent:edge":                          {"localhost:5000/wemanageit/agent", "edge"},
		"wemanageit/server@sha256:0123":                                 {"wemanageit/server", "latest"},
	} {
		if got := Repository(image); got != want[0] {
			t.Errorf("Repository(%q) = %q", image, got)
		}
		if got := Tag(image); got != want[1] {
			t.Errorf("Tag(%q) = %q", image, got)
		}
	}
	img := LocalImage{RepoDigests: []string{"registry.example.org/wmi/server@sha256:aa"}}
	if !img.HasDigest("sha256:aa") || img.HasDigest("sha256:a") || img.HasDigest("sha256:bb") {
		t.Error("HasDigest")
	}
}

func TestParseMountinfo(t *testing.T) {
	id := "3f4e1a2b3c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f708192a3b4c5d6e7"
	docker := "1500 1490 0:120 / / rw,relatime master:1 - overlay overlay rw\n" +
		"1510 1500 8:1 /var/lib/docker/containers/" + id + "/resolv.conf /etc/resolv.conf rw,relatime - ext4 /dev/sda1 rw\n" +
		"1511 1500 8:1 /var/lib/docker/containers/" + id + "/hostname /etc/hostname rw,relatime - ext4 /dev/sda1 rw\n"
	if got := ParseMountinfo(docker); got != id {
		t.Errorf("Docker: got %q", got)
	}
	podman := "900 890 0:50 /containers/storage/overlay-containers/" + id + "/userdata/hostname /etc/hostname rw - tmpfs tmpfs rw\n"
	if got := ParseMountinfo(podman); got != id {
		t.Errorf("Podman: got %q", got)
	}
	if got := ParseMountinfo("1 0 8:1 / / rw - ext4 /dev/sda1 rw\n"); got != "" {
		t.Errorf("outside a container: got %q", got)
	}
}
