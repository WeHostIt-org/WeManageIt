package environments

import (
	"errors"
	"strings"
	"testing"
)

// TestSecurityComposeHostFiles checks that, with bind mounts denied, Compose
// cannot read host files through anything but volumes either.
func TestSecurityComposeHostFiles(t *testing.T) {
	deny := Security{DenyBindMounts: true}
	refused := map[string]struct {
		file   string
		values map[string]string
		want   string
	}{
		"secret file":          {"services: {a: {image: x}}\nsecrets: {s: {file: /etc/shadow}}", nil, whatHostFiles},
		"config file":          {"configs: {c: {file: ./app.conf}}", nil, whatHostFiles},
		"secret file variable": {"secrets: {s: {file: \"${SRC}\"}}", map[string]string{"SRC": "/root/.ssh/id_rsa"}, whatHostFiles},
		"env_file string":      {"services: {a: {image: x, env_file: /etc/environment}}", nil, whatHostFiles},
		"env_file list":        {"services: {a: {image: x, env_file: [.env, /proc/self/environ]}}", nil, whatHostFiles},
		"env_file path list":   {"services: {a: {image: x, env_file: [{path: /etc/environment, required: false}]}}", nil, whatHostFiles},
		"build string":         {"services: {a: {build: .}}", nil, whatBuild},
		"build absolute":       {"services: {a: {build: /}}", nil, whatBuild},
		"build context":        {"services: {a: {build: {context: ../.., dockerfile: Dockerfile}}}", nil, whatBuild},
		"build no context":     {"services: {a: {build: {dockerfile: Dockerfile}}}", nil, whatBuild},
		"build context var":    {"services: {a: {build: {context: \"${CTX:-/}\"}}}", nil, whatBuild},
		"include string":       {"include: /srv/other/compose.yaml", nil, whatHostFiles},
		"include list":         {"include: [../other.yaml]", nil, whatHostFiles},
		"include path":         {"include: [{path: [/a.yaml, /b.yaml], project_directory: /}]", nil, whatHostFiles},
		"extends file":         {"services: {a: {extends: {file: /srv/base.yaml, service: web}}}", nil, whatHostFiles},
		"volume o bind":        {"services: {a: {image: x, volumes: [data:/data]}}\nvolumes: {data: {driver: local, driver_opts: {type: none, o: bind, device: /etc}}}", nil, whatBind},
		"volume o rbind":       {"volumes: {data: {driver_opts: {o: \"ro,rbind\", device: /}}}", nil, whatBind},
		"volume type none":     {"volumes: {data: {driver_opts: {type: none, device: /var/run}}}", nil, whatBind},
	}
	for name, c := range refused {
		err := deny.CheckCompose("prod", []string{c.file}, c.values)
		var r *Restricted
		if !errors.As(err, &r) || !strings.Contains(err.Error(), c.want) || !strings.HasPrefix(err.Error(), "prod does not allow") {
			t.Errorf("%s: %v", name, err)
		}
	}
	allowed := map[string]string{
		"external secret":   "secrets: {s: {external: true}}\nconfigs: {c: {content: hello}, e: {environment: X}}",
		"named volume":      "services: {a: {image: x, volumes: [data:/data]}}\nvolumes: {data: {}, cache: {driver: local}}",
		"nfs volume":        "volumes: {nfs: {driver_opts: {type: nfs, o: \"addr=10.0.0.1,rw\", device: \":/export\"}}}",
		"git build":         "services: {a: {build: \"https://github.com/docker/rootfs.git#main\"}, b: {build: {context: \"git@github.com:org/repo.git\"}}, c: {build: {context: \"http://example.com/ctx.tar.gz\"}}}",
		"extends same file": "services: {base: {image: x}, a: {extends: {service: base}}}",
		"empty env_file":    "services: {a: {image: x, env_file: []}}",
	}
	for name, file := range allowed {
		if err := deny.CheckCompose("prod", []string{file}, nil); err != nil {
			t.Errorf("%s refused: %v", name, err)
		}
	}
	// Only with bind mounts denied.
	other := Security{DenyPrivileged: true}
	if err := other.CheckCompose("dev", []string{"services: {a: {build: ., env_file: .env}}\nsecrets: {s: {file: /x}}"}, nil); err != nil {
		t.Fatal(err)
	}
}
