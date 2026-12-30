package integrations

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const (
	terraformDir = "integrations/terraform/"
	ansibleDir   = "integrations/ansible/ansible_collections/wemanageit/wemanageit/"
)

// Files are the generated files of the provider and the collection, by
// path from the repository's root. go run ./cmd/clients writes them.
func Files() map[string]string {
	out := map[string]string{
		terraformDir + "internal/provider/resources.json": string(table),
		ansibleDir + "plugins/module_utils/resources.py":  pythonTable(),
	}
	for _, r := range Resources() {
		out[terraformDir+"docs/resources/"+r.Name+".md"] = terraformDoc(r)
		out[ansibleDir+"plugins/modules/"+r.Name+".py"] = ansibleModule(r)
	}
	return out
}

const pythonHead = `# -*- coding: utf-8 -*-
# Copyright: WeManageIt contributors
# GNU Affero General Public License v3.0 only (see https://www.gnu.org/licenses/agpl-3.0.txt)
# SPDX-License-Identifier: AGPL-3.0-only
# Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit.
`

func pythonTable() string {
	return pythonHead + `"""What the resource modules manage."""

from __future__ import absolute_import, division, print_function

__metaclass__ = type

import json

RESOURCES = dict((r["name"], r) for r in json.loads(r'''
` + strings.TrimSpace(string(table)) + `
'''))
`
}

// quoted is a YAML string.
func quoted(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func ansibleModule(r Resource) string {
	b := &strings.Builder{}
	p := func(format string, args ...any) { fmt.Fprintf(b, format, args...) }
	p("#!/usr/bin/python\n%s\nfrom __future__ import absolute_import, division, print_function\n\n__metaclass__ = type\n\n", pythonHead)
	known := r.Known()
	p("DOCUMENTATION = r\"\"\"\nmodule: %s\nshort_description: Manage a WeManageIt %s\ndescription:\n  - %s\n", r.Name, strings.ToLower(r.Title[:1])+r.Title[1:], quoted(r.Doc))
	if len(known) > 0 {
		p("  - %s\n", quoted("Objects are found by "+strings.Join(known, ", ")+"."))
	}
	p("version_added: \"%s\"\noptions:\n", first(r.Since, "0.2.0"))
	secret := false
	for _, f := range r.Fields {
		secret = secret || f.Secret
		p("  %s:\n    description: %s\n    type: %s\n", f.Name, quoted(f.Doc), ansibleType(f))
		if f.Kind == "strings" || f.Kind == "json" && f.Shape == "list" {
			p("    elements: %s\n", map[bool]string{true: "str", false: "dict"}[f.Kind == "strings"])
		}
		if len(f.Choices) > 0 {
			p("    choices: [%s]\n", strings.Join(f.Choices, ", "))
		}
		if slices.Contains(known, f.Name) {
			p("    required: true\n")
		}
		if f.Default != nil {
			p("    default: %s\n", yamlValue(f.Default))
		}
	}
	if secret {
		p("  update_secrets:\n    description: \"Secrets cannot be compared, as WeManageIt never returns them. on_create sends them for a new object or together with another change; always sends them on every run.\"\n    type: str\n    choices: [on_create, always]\n    default: on_create\n")
	}
	p("  state:\n    description: %s\n    type: str\n    choices: [present, absent]\n    default: present\n", quoted("Whether it should exist."+map[string]string{"none": " This object is not removed by absent, which fails.", "reset": " absent sets it back to the defaults."}[r.Delete]))
	p("  url:\n    description: Core's address. Defaults to WMI_URL.\n    type: str\n  api_key:\n    description: An administrator's API key. Defaults to WMI_API_KEY.\n    type: str\n")
	p("  validate_certs:\n    description: Check Core's certificate.\n    type: bool\n    default: true\n  ca_path:\n    description: A PEM bundle to trust. Defaults to WMI_CA_FILE.\n    type: path\n  timeout:\n    description: Seconds to wait for an answer.\n    type: int\n    default: 60\n")
	p("notes:\n  - Supports check mode.\nauthor: WeManageIt contributors\n\"\"\"\n\n")
	p("EXAMPLES = r\"\"\"\n- name: %s\n  wemanageit.wemanageit.%s:\n", r.Title, r.Name)
	for _, f := range r.Fields {
		if f.Required || f.Secret {
			p("    %s: %s\n", f.Name, sample(f))
		}
	}
	p("\"\"\"\n\nRETURN = r\"\"\"\nobject:\n  description: The object as WeManageIt returns it, without secrets.\n  returned: when present\n  type: dict\n")
	if r.Returns != nil {
		p("%s:\n  description: %s\n  returned: when created\n  type: str\n", r.Returns.Name, quoted(r.Returns.Doc))
	}
	p("\"\"\"\n\nfrom ansible_collections.wemanageit.wemanageit.plugins.module_utils.resource import run\n\n\ndef main():\n    run(%q)\n\n\nif __name__ == \"__main__\":\n    main()\n", r.Name)
	return b.String()
}

func ansibleType(f Field) string {
	switch f.Kind {
	case "string":
		return "str"
	case "strings":
		return "list"
	case "json":
		return f.Shape
	}
	return f.Kind
}

func yamlValue(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// sample is an example's placeholder.
func sample(f Field) string {
	switch {
	case f.Secret && f.Kind == "json":
		return "{ url: \"{{ vault_value }}\" }"
	case f.Secret:
		return "\"{{ vault_value }}\""
	case f.Kind == "json" && f.Shape == "list":
		return "[]"
	case f.Kind == "json":
		return "{}"
	case f.Kind == "int":
		return "7"
	case len(f.Choices) > 0:
		return f.Choices[0]
	}
	return "example"
}

func terraformDoc(r Resource) string {
	b := &strings.Builder{}
	p := func(format string, args ...any) { fmt.Fprintf(b, format, args...) }
	p("---\npage_title: \"wemanageit_%s Resource\"\ndescription: %s\n---\n\n<!-- Generated from internal/integrations/resources.json by go run ./cmd/clients. Do not edit. -->\n\n# wemanageit_%s\n\n%s\n\n## Arguments\n\n| Name | Type | | Description |\n|---|---|---|---|\n", r.Name, quoted(r.Title), r.Name, r.Doc)
	for _, f := range r.Fields {
		kind := map[string]string{"string": "String", "int": "Number", "bool": "Bool", "strings": "List of strings", "json": "JSON string"}[f.Kind]
		notes := []string{map[bool]string{true: "required", false: "optional"}[f.Required]}
		if f.Default != nil {
			notes = append(notes, "default `"+yamlValue(f.Default)+"`")
		}
		if f.Replace || r.Immutable {
			notes = append(notes, "replaces")
		}
		name := f.Name
		if f.Secret {
			name += "_wo"
			notes = append(notes, "write-only")
		}
		p("| `%s` | %s | %s | %s |\n", name, kind, strings.Join(notes, ", "), strings.ReplaceAll(f.Doc, "|", "\\|"))
		if f.Secret {
			p("| `%s_version` | Number | optional | Raise it to send `%s` again after changing it. |\n", name, name)
		}
	}
	p("\n## Attributes\n\n- `id`: its ID.\n- `version`: its version in WeManageIt, which guards against overwriting someone else's change.\n")
	if r.Returns != nil {
		p("- `%s` (sensitive): %s\n", r.Returns.Name, r.Returns.Doc)
	}
	if r.Returns != nil {
		p("\nIt cannot be imported.\n")
	} else {
		id := "<id>"
		switch {
		case r.Link != nil:
			id = "<" + strings.Join(r.Known(), ">/<") + ">"
		case r.Special == "sections":
			id = "instance` or `group/<group ID>"
		case r.Single != "":
			id = "<" + r.Single + ">"
		}
		p("\n## Import\n\nThe import ID is `%s`:\n\n```sh\nterraform import wemanageit_%s.example %s\n```\n", id, r.Name, strings.Split(id, "`")[0])
	}
	return b.String()
}
