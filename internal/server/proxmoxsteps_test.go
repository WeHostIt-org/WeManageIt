package server

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestProxmoxStepEditorBodies saves what the web editors send: a new step
// from each Start From a Template choice and from Add Step, and a new
// profile, each with the read-only fields a new one echoes back empty
// (updatedAt ""), which once made every save "Invalid request body".
func TestProxmoxStepEditorBodies(t *testing.T) {
	f := newIncidentFixture(t)
	admin := f.admin
	var blanks []map[string]any
	if err := json.Unmarshal(f.call(admin, "GET", "/api/proxmox-provisioning/step-templates", nil, 200), &blanks); err != nil || len(blanks) == 0 {
		t.Fatalf("step templates: %v %d", err, len(blanks))
	}
	// fresh is the web's StepLibrary fresh(t): the template's fields, and
	// the read-only ones of a step not saved yet.
	fresh := func(tpl map[string]any) map[string]any {
		get := func(k string, d any) any {
			if v, ok := tpl[k]; ok && v != nil {
				return v
			}
			return d
		}
		return map[string]any{"id": "", "name": get("name", ""), "kind": get("kind", "custom"), "description": get("description", ""),
			"params": get("params", []any{}), "apply": get("apply", ""), "check": get("check", ""), "os": get("os", []any{}),
			"roles": get("roles", []any{}), "runsOn": get("runsOn", "guest"), "hook": get("hook", ""), "template": get("template", ""),
			"version": 0, "updatedBy": "", "updatedAt": "", "available": true}
	}
	for _, tpl := range blanks {
		body := fresh(tpl)
		// Custom shell and Cloud-init start empty: the user writes them.
		if body["apply"] == "" && body["runsOn"] != "core" {
			body["apply"] = "true"
			if body["kind"] == "cloudinit" {
				body["apply"] = "packages: [curl]\n"
			}
		}
		f.call(admin, "POST", "/api/proxmox-provisioning/steps", body, 200)
	}
	blank := fresh(map[string]any{"name": "own step", "apply": "true", "check": "true"})
	id := idFrom(f.call(admin, "POST", "/api/proxmox-provisioning/steps", blank, 200))

	// Editing it sends back what the list gave, updatedAt included.
	var steps []map[string]any
	f.decode(f.call(admin, "GET", "/api/proxmox-provisioning/steps", nil, 200), &steps)
	for _, s := range steps {
		if s["id"] == id {
			s["description"] = "edited"
			delete(s, "reason")
			f.call(admin, "PUT", "/api/proxmox-provisioning/steps/"+id, s, 200)
		}
	}

	// The profile editor's blankProfile(), with one step.
	f.call(admin, "POST", "/api/proxmox-provisioning/profiles", map[string]any{"id": "", "name": "editor-profile", "description": "", "includes": []any{},
		"variables": []any{}, "steps": []map[string]any{{"step": id, "values": []any{}}}, "version": 0, "updatedBy": "", "updatedAt": ""}, 200)

	// Still strict: an unknown field is refused.
	bad := fresh(map[string]any{"name": "strict", "apply": "true"})
	bad["surprise"] = 1
	f.call(admin, "POST", "/api/proxmox-provisioning/steps", bad, 400)
}

// TestProxmoxBuiltinSteps: the built-in steps are in the library without
// being added, cannot be changed or removed, check their ticked values, and
// go through an export and import by their ID.
func TestProxmoxBuiltinSteps(t *testing.T) {
	f := newIncidentFixture(t)
	admin := f.admin
	const base = "/api/proxmox-provisioning"
	const install = "builtin:install-packages"
	var steps []map[string]any
	f.decode(f.call(admin, "GET", base+"/steps", nil, 200), &steps)
	if len(steps) != 2 || steps[1]["id"] != install || steps[1]["builtIn"] != true || steps[1]["available"] != true {
		t.Fatalf("steps %+v", steps)
	}
	delete(steps[1], "reason")
	f.call(admin, "PUT", base+"/steps/"+install, steps[1], 400)
	f.call(admin, "DELETE", base+"/steps/"+install, nil, 400)

	profile := func(name, option, value string) map[string]any {
		return map[string]any{"name": name, "steps": []map[string]any{{"step": "builtin:setup-update"},
			{"step": install, "values": []map[string]any{{"name": option, "value": value}}}}}
	}
	f.call(admin, "POST", base+"/profiles", profile("bad", "essentials", "sudo surprise"), 400)
	f.call(admin, "POST", base+"/profiles", profile("bad", "docker", "maybe"), 400)
	id := idFrom(f.call(admin, "POST", base+"/profiles", profile("debian", "essentials", "sudo git"), 200))
	text := string(f.call(admin, "GET", base+"/profiles/"+id+"/export", nil, 200))
	if !strings.Contains(text, "step: "+install) || strings.Contains(text, "apt-get") {
		t.Fatalf("export:\n%s", text)
	}
	text = strings.Replace(text, "name: debian", "name: copy", 1)
	copied := idFrom(f.call(admin, "POST", base+"/import", map[string]any{"yaml": text}, 200))
	dry := string(f.call(admin, "POST", base+"/profiles/"+copied+"/dry-run", map[string]any{"guest": map[string]any{"name": "web-1", "vmid": 101, "role": "qemu"}}, 200))
	if !strings.Contains(dry, "sudo git") || !strings.Contains(dry, "upgrade --with-new-pkgs") {
		t.Fatalf("dry run: %s", dry)
	}
}
