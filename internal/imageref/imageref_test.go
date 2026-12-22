package imageref

import (
	"slices"
	"strings"
	"testing"
)

func TestNewerTagFixtures(t *testing.T) {
	for _, c := range []struct {
		name, current string
		tags          []string
		reach         string
		want          []Candidate
	}{
		{"semver", "1.27.1", []string{"1.27.4", "1.28.0", "2.0.0", "latest", "1.27", "1.29.0-rc1"}, Major, []Candidate{{"1.27.4", Patch}, {"1.28.0", Minor}, {"2.0.0", Major}}},
		{"patch only", "v1.2.3", []string{"v1.2.10", "v1.3.0", "1.2.11"}, Patch, []Candidate{{"v1.2.10", Patch}}},
		{"suffix track", "16.3-alpine3.19", []string{"16.4-alpine3.20", "16.4", "16.4-bookworm", "17.0-alpine3.20"}, Minor, []Candidate{{"16.4-alpine3.20", Minor}}},
		{"calendar", "2025.9.1", []string{"2025.10.0", "2026.1.0"}, Minor, []Candidate{{"2025.10.0", Minor}}},
		{"date", "20240605", []string{"20240701", "20250101", "7"}, Patch, []Candidate{{"20250101", Patch}}},
		{"floating", "16", []string{"17"}, Major, []Candidate{}},
		{"latest", "latest", []string{"1.0.0"}, Major, []Candidate{}},
		{"hostile tags", "1.0.0", []string{"1.0.1;rm -rf /", "1.0.2\n", "1.0.3+build", "$(id)", strings.Repeat("9", 300)}, Major, []Candidate{}},
	} {
		if got := Newer(c.current, c.tags, c.reach, 3); !slices.Equal(got, c.want) {
			t.Errorf("%s: Newer(%s) = %v, want %v", c.name, c.current, got, c.want)
		}
	}
	if Within(Major, Minor) || !Within(Digest, Patch) || Within("", Major) || Within("huge", Major) {
		t.Error("Within")
	}
}

func TestValid(t *testing.T) {
	d := "sha256:" + strings.Repeat("a", 64)
	for _, ref := range []string{"nginx", "nginx:1.27", "ghcr.io/team/web:1@" + d, "registry.example.com:5000/a/b_c:v1", "localhost/x", "web@" + d} {
		if !Valid(ref) {
			t.Errorf("%q refused", ref)
		}
	}
	for _, ref := range []string{"", "nginx:", "nginx@", "nginx@sha256:abc", "Nginx", "a b", "nginx:1;id", "nginx:`id`", "https://example.com/x", "nginx:1\n", "../etc", "nginx:" + strings.Repeat("1", 200)} {
		if Valid(ref) {
			t.Errorf("%q accepted", ref)
		}
	}
	if Host("nginx") != "docker.io" || Host("team/web:1") != "docker.io" || Host("Registry.example.com:5000/a") != "registry.example.com:5000" {
		t.Error("Host")
	}
}

const digestA, digestB = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

func find(t *testing.T, file, content string) ([]Pin, []Skipped) {
	t.Helper()
	pins, skipped, err := Find(file, content)
	if err != nil {
		t.Fatal(err)
	}
	return pins, skipped
}

func TestComposeFile(t *testing.T) {
	file := "# keep\r\nservices:\r\n  web:\r\n    image: ghcr.io/team/web:1.27.1 # pinned\r\n  db:\r\n    image: 'postgres:16.3'\r\n  flow: {image: redis:7.2.1, restart: always}\r\n  vars:\r\n    image: ${IMAGE}\r\n  built:\r\n    build: .\r\n"
	pins, skipped := find(t, "deploy/compose.yaml", file)
	if len(pins) != 3 || pins[0].Where != "web" || pins[1].Reference != "postgres:16.3" || len(skipped) != 1 || skipped[0].Where != "vars" {
		t.Fatalf("%+v %+v", pins, skipped)
	}
	out, err := Apply("deploy/compose.yaml", file, []Edit{{"web", "ghcr.io/team/web:1.27.1", "ghcr.io/team/web:1.27.4@" + digestA}, {"db", "postgres:16.3", "postgres:16.4"}, {"flow", "redis:7.2.1", "redis:7.2.5"}})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.NewReplacer("web:1.27.1", "web:1.27.4@"+digestA, "16.3", "16.4", "7.2.1", "7.2.5").Replace(file)
	if out != want {
		t.Fatalf("got\n%s", out)
	}
	for _, e := range []Edit{
		{"web", "ghcr.io/team/web:1.0", "ghcr.io/team/web:1.1"},
		{"web", "ghcr.io/team/web:1.27.1", "ghcr.io/other/web:1.27.4"},
		{"web", "ghcr.io/team/web:1.27.1", "ghcr.io/team/web:1.27.4\n  evil: x"},
		{"web", "ghcr.io/team/web:1.27.1", "ghcr.io/team/web"},
	} {
		if _, err := Apply("compose.yaml", file, []Edit{e}); err == nil {
			t.Errorf("%+v accepted", e)
		}
	}
}

func TestDockerfile(t *testing.T) {
	file := "ARG BASE=x\nFROM --platform=$BUILDPLATFORM golang:1.24.1 AS build\nRUN go build\nfrom build as test\nFROM ${BASE}\nFROM scratch\nFROM alpine:3.20.1@" + digestA + "\n"
	pins, skipped := find(t, "app/Dockerfile.prod", file)
	if len(pins) != 2 || pins[0].Where != "stage build" || pins[1].Reference != "alpine:3.20.1@"+digestA || len(skipped) != 1 {
		t.Fatalf("%+v %+v", pins, skipped)
	}
	out, err := Apply("app/Dockerfile.prod", file, []Edit{{pins[1].Where, pins[1].Reference, "alpine:3.20.3@" + digestB}})
	if err != nil || out != strings.Replace(file, "alpine:3.20.1@"+digestA, "alpine:3.20.3@"+digestB, 1) {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestKubernetesManifest(t *testing.T) {
	file := `apiVersion: apps/v1
kind: Deployment
metadata: {name: web}
spec:
  template:
    spec:
      initContainers:
        - {name: init, image: busybox:1.36.0}
      containers:
        - name: app
          image: "ghcr.io/team/web:1.0.0"
---
apiVersion: v1
kind: List
items:
  - apiVersion: batch/v1
    kind: CronJob
    metadata:
      name: tidy
    spec:
      jobTemplate: {spec: {template: {spec: {containers: [{name: run, image: alpine:3.20.1}]}}}}
`
	pins, _ := find(t, "k8s/web.yaml", file)
	where := []string{}
	for _, p := range pins {
		where = append(where, p.Where)
	}
	if !slices.Equal(where, []string{"Deployment/web init", "Deployment/web app", "CronJob/tidy run"}) {
		t.Fatal(where)
	}
	out, err := Apply("k8s/web.yaml", file, []Edit{{"CronJob/tidy run", "alpine:3.20.1", "alpine:3.20.3"}, {"Deployment/web app", "ghcr.io/team/web:1.0.0", "ghcr.io/team/web:1.0.1"}})
	if err != nil || out != strings.NewReplacer("3.20.1", "3.20.3", "web:1.0.0", "web:1.0.1").Replace(file) {
		t.Fatalf("%v\n%s", err, out)
	}
}

func TestHelmValues(t *testing.T) {
	file := "image:\n  registry: ghcr.io\n  repository: team/web\n  tag: 1.29\nsidecar:\n  image: envoy:1.30.1\ncache:\n  image: {repository: redis, tag: \"7.2.1\", digest: " + digestA + "}\nchart:\n  image:\n    repository: team/api\n    tag: \"\"\n"
	pins, skipped := find(t, "chart/values.yaml", file)
	if len(pins) != 3 || pins[0].Reference != "ghcr.io/team/web:1.29" || pins[0].Where != "image" || pins[2].Reference != "redis:7.2.1@"+digestA || len(skipped) != 1 {
		t.Fatalf("%+v %+v", pins, skipped)
	}
	// 1.30 unquoted would become the number 1.3.
	out, err := Apply("chart/values.yaml", file, []Edit{{"image", "ghcr.io/team/web:1.29", "ghcr.io/team/web:1.30"}, {"cache.image", pins[2].Reference, "redis:7.2.5@" + digestB}})
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.NewReplacer("tag: 1.29", `tag: "1.30"`, "7.2.1", "7.2.5", digestA, digestB).Replace(file); out != want {
		t.Fatalf("got\n%s", out)
	}
	if _, err = Apply("chart/values.yaml", file, []Edit{{"cache.image", pins[2].Reference, "redis:7.2.5"}}); err == nil {
		t.Fatal("a stale digest was kept")
	}
	if pins, skipped := find(t, "chart/templates/web.yaml", "image: {{ .Values.image }}"); len(pins)+len(skipped) > 0 {
		t.Fatal("template read")
	}
}

func FuzzApply(f *testing.F) {
	f.Add("compose.yaml", "services:\n  a:\n    image: x:1\n")
	f.Add("values.yaml", "image: {repository: a, tag: 1.0}")
	f.Add("Dockerfile", "FROM a:1 AS b\nFROM b")
	f.Fuzz(func(t *testing.T, file, content string) {
		pins, _, err := Find(file, content)
		if err != nil {
			return
		}
		for _, p := range pins {
			if !Valid(p.Reference) {
				t.Fatalf("invalid pin %q", p.Reference)
			}
			name, _, _ := Split(p.Reference)
			_, _ = Apply(file, content, []Edit{{p.Where, p.Reference, name + ":9.9.9@" + digestA}})
		}
	})
}
