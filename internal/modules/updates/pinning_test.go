package updates

import "testing"

func TestPin(t *testing.T) {
	digest := "sha256:" + "ab12cd34ef56ab12cd34ef56ab12cd34ef56ab12cd34ef56ab12cd34ef56ab12"
	for image, want := range map[string]string{
		"nginx":                                "untagged",
		"nginx:latest":                         "floating",
		"registry.example.org:5000/app":        "untagged",
		"registry.example.org:5000/app:stable": "floating",
		"postgres:16":                          "floating",
		"postgres:16-alpine":                   "floating",
		"node:20.11":                           "floating",
		"node:20.11-bookworm-slim":             "floating",
		"debian:bookworm":                      "floating",
		"redis:7.2.4":                          "version",
		"redis:7.2.4-alpine":                   "version",
		"traefik:v3.0.4":                       "version",
		"ghcr.io/org/app:sha-1a2b3c4":          "version",
		"ubuntu:24.04":                         "floating",
		"ubuntu:noble-20240605":                "version",
		"app:2024.06.1":                        "version",
		"nginx@" + digest:                      "digest",
		"nginx:1.27@" + digest:                 "digest",
	} {
		if got := Pin(image, "").Kind; got != want {
			t.Errorf("%s: %s, want %s", image, got, want)
		}
	}
	p := Pin("nginx:latest", digest)
	if p.Risk == "" || p.Pinned != "nginx:latest@"+digest {
		t.Fatalf("pin %+v", p)
	}
	if p := Pin("registry.example.org:5000/app", digest); p.Pinned != "registry.example.org:5000/app@"+digest {
		t.Fatalf("untagged pin %+v", p)
	}
	if p := Pin("redis:7.2.4", digest); p.Risk != "" || p.Pinned != "" {
		t.Fatalf("versioned %+v", p)
	}
}
