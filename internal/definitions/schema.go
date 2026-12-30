package definitions

import "encoding/json"

// types describe the spec keys for editors.
var types = map[string]map[string]any{
	"description":     {"type": "string"},
	"runtime":         {"type": "string", "description": "deno, python, bash, powershell, sql, ssh, go, … (wmi actions runtime)"},
	"settings":        {"type": "object", "description": "Runtime settings; environment names a Docker server, tag routes to workers"},
	"script":          {"type": "string"},
	"scriptFile":      {"type": "string", "description": "The script, beside this file"},
	"arguments":       {"type": "object", "description": "Default arguments"},
	"schema":          {"type": "object", "description": "Inputs (JSON Schema); inferred from the script when omitted"},
	"codebase":        {"type": "string"},
	"definition":      {"type": "object", "description": "OpenFlow definition: value.modules lists the steps", "required": []string{"value"}},
	"path":            {"type": "string"},
	"framework":       {"type": "string", "enum": []string{"visual", "react", "svelte", "vanilla"}},
	"files":           {"type": "object"},
	"access":          {"type": "string", "enum": []string{"members", "anonymous"}},
	"runAs":           {"type": "string", "enum": []string{"publisher", "viewer"}},
	"tables":          {"type": "array"},
	"method":          {"type": "string", "enum": []string{"GET", "POST", "PUT", "PATCH", "DELETE", "ANY"}},
	"kind":            {"type": "string"},
	"mode":            {"type": "string", "enum": []string{"async", "sync", "stream"}},
	"auth":            {"type": "string", "enum": []string{"none", "token", "signature", "user"}},
	"requestArg":      {"type": "string"},
	"rawResponse":     {"type": "boolean"},
	"timeoutSeconds":  {"type": "integer", "minimum": 1, "maximum": 300},
	"enabled":         {"type": "boolean"},
	"expression":      {"type": "string", "description": "Cron expression"},
	"timezone":        {"type": "string"},
	"runAt":           {"type": "string", "format": "date-time"},
	"missedPolicy":    {"type": "string"},
	"args":            {"type": "object"},
	"primary":         {"type": "boolean"},
	"config":          {"type": "object", "description": "The source's settings (see TRIGGERS.md)"},
	"secret":          {"type": "string", "description": "Shared secret with the source's credentials"},
	"argument":        {"type": "string", "description": "Pass the whole event as this argument"},
	"action":          {"type": "string", "description": "Name of the Action it runs"},
	"flow":            {"type": "string", "description": "Name of the Flow it runs"},
	"preprocessor":    {"type": "string", "description": "Name of the preprocessor Action"},
	"checkAction":     {"type": "string"},
	"errorHandler":    {"type": "string"},
	"recoveryHandler": {"type": "string"},
}

// Schema is the JSON Schema of a kind's definition file, for editors.
func Schema(kind string) map[string]any {
	props := map[string]any{"name": map[string]any{"type": "string"}, "folder": map[string]any{"type": "string"}}
	for _, f := range Fields[kind] {
		props[f] = types[f]
	}
	if kind == "action" {
		props["scriptFile"] = types["scriptFile"]
		delete(props, "script")
	}
	if kind == "app" {
		delete(props, "files")
	}
	return map[string]any{"$schema": "http://json-schema.org/draft-07/schema#", "title": "WeManageIt " + kind, "type": "object",
		"required": []string{"name"}, "additionalProperties": false, "properties": props}
}

// VariablesSchema is the schema of variables.yaml files.
func VariablesSchema() map[string]any {
	return map[string]any{"$schema": "http://json-schema.org/draft-07/schema#", "title": "WeManageIt variables", "type": "object",
		"additionalProperties": map[string]any{"type": "object", "additionalProperties": false,
			"properties": map[string]any{"value": map[string]any{"type": "string"}, "secret": map[string]any{"type": "boolean"}}}}
}

// EditorSchemas are the JSON Schema files of the VS Code extension
// (clients/vscode/schemas), by file name.
func EditorSchemas() map[string][]byte {
	out := map[string][]byte{}
	pretty := func(v any) []byte { b, _ := json.MarshalIndent(v, "", "  "); return append(b, '\n') }
	for _, k := range Kinds {
		out[k+".json"] = pretty(Schema(k))
	}
	out["variables.json"] = pretty(VariablesSchema())
	return out
}
