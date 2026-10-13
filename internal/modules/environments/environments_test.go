package environments

import "testing"

func TestEndpointValidation(t *testing.T) {
	for _, endpoint := range []string{"http://host:2375", "https://user:secret@host", "https://host/path", "unix:///etc/passwd", "unix:///run/user/1000/../../etc/x.sock", "unix:///run/user/x/podman/podman.sock", "unix:///tmp/podman.sock", "https://host?x=1", "https://host#x", "file:///etc/passwd"} {
		if Validate(Input{Name: "test", Endpoint: endpoint}) == nil {
			t.Errorf("accepted %s", endpoint)
		}
	}
	for _, endpoint := range []string{"unix:///var/run/docker.sock", "unix:///run/docker.sock", "unix:///run/podman/podman.sock", "unix:///var/run/podman/podman.sock", "unix:///run/user/1000/podman/podman.sock", "unix:///run/user/1000/docker.sock", "https://docker.example:2376"} {
		if err := Validate(Input{Name: "test", Endpoint: endpoint}); err != nil {
			t.Errorf("rejected %s: %v", endpoint, err)
		}
	}
}
