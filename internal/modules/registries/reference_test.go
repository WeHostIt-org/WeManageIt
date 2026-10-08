package registries

import "testing"

func TestSplitReference(t *testing.T) {
	for image, want := range map[string][3]string{
		"nginx":                          {"docker.io", "library/nginx", "latest"},
		"nginx:1.27-alpine":              {"docker.io", "library/nginx", "1.27-alpine"},
		"team/app:2":                     {"docker.io", "team/app", "2"},
		"docker.io/library/redis:7":      {"docker.io", "library/redis", "7"},
		"ghcr.io/org/tool":               {"ghcr.io", "org/tool", "latest"},
		"registry.local:5000/a/b/c:v1.2": {"registry.local:5000", "a/b/c", "v1.2"},
		"localhost/app:dev":              {"localhost", "app", "dev"},
	} {
		host, repo, tag, err := splitReference(image)
		if err != nil || [3]string{host, repo, tag} != want {
			t.Errorf("%s: %s %s %s %v", image, host, repo, tag, err)
		}
	}
	for _, image := range []string{"nginx@sha256:" + "a1b2", "UPPER/case:1", "app:"} {
		if _, _, _, err := splitReference(image); err == nil {
			t.Errorf("%s accepted", image)
		}
	}
}
