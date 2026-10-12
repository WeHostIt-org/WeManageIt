package backuppolicies

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestObscure checks obscured values with rclone itself.
func TestObscure(t *testing.T) {
	name := os.Getenv("WMI_TEST_RCLONE")
	if name == "" {
		name = "rclone"
	}
	rclone, err := exec.LookPath(name)
	if err != nil {
		t.Skip("rclone required (set WMI_TEST_RCLONE)")
	}
	for _, secret := range []string{"hunter2", "p@ss wörd with spaces", strings.Repeat("x", 300)} {
		out, err := exec.Command(rclone, "reveal", obscure(secret)).Output()
		if err != nil || strings.TrimRight(string(out), "\r\n") != secret {
			t.Fatalf("rclone revealed %q (%v), want %q", out, err, secret)
		}
	}
}

func TestKnownHosts(t *testing.T) {
	key := "AAAAC3NzaC1lZDI1NTE5AAAAIOMqqnkVzrm0SdG6UOoqKLsabgH5C9okWi0dh2l9GKJl"
	got, err := knownHosts("# comment\nbackup.example.org ssh-ed25519 "+key+"\n", "backup.example.org", 2222)
	if err != nil || got != "[backup.example.org]:2222 ssh-ed25519 "+key+"\n" {
		t.Fatalf("%q %v", got, err)
	}
	if got, _ = knownHosts("ssh-ed25519 "+key, "10.0.0.5", 22); got != "10.0.0.5 ssh-ed25519 "+key+"\n" {
		t.Fatalf("%q", got)
	}
	for _, bad := range []string{"", "ssh-ed25519 not-base64", "just-text"} {
		if _, err := knownHosts(bad, "h", 22); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
