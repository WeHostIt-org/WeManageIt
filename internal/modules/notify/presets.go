package notify

import "wemanageit/internal/pluginkit"

// Preset fills in a new source's verification and mapping for a kind of
// sender, and the event types it sends, which a new source adds to the
// catalog.
type Preset struct {
	Key          string       `json:"key"`
	Name         string       `json:"name"`
	Description  string       `json:"description"`
	Verification Verification `json:"verification"`
	Mapping      Mapping      `json:"mapping"`
	// Payload documents what the sender posts, when the preset defines it.
	Payload string `json:"payload,omitempty"`
	// Guide is the steps that connect the sender, shown on the Setup tab.
	Guide []string `json:"guide"`
	// EventTypes are the types the preset's mapping gives.
	EventTypes []PresetType `json:"eventTypes,omitempty"`
	// Mode is webhook or poll (plugin sources only).
	Mode string `json:"mode"`
	// Plugin and PluginName name the plugin a preset comes from (plugin
	// API 8); Settings are what a source of its kind asks for and Setup is
	// the plugin's setup guide, in Markdown.
	Plugin     string                    `json:"plugin,omitempty"`
	PluginName string                    `json:"pluginName,omitempty"`
	Settings   []pluginkit.NotifySetting `json:"settings,omitempty"`
	Setup      string                    `json:"setup,omitempty"`
	// Problem says why a plugin's preset cannot be used.
	Problem string `json:"problem,omitempty"`
	// PluginVersion is the plugin's version and IntervalSec how often a
	// poll source is checked.
	PluginVersion string `json:"pluginVersion,omitempty"`
	IntervalSec   int    `json:"intervalSec,omitempty"`
	// handler is the plugin's poll or webhook handler; interval is how
	// often a poll runs, in seconds.
	handler  string
	interval int
}

// PresetType is an event type a preset sends.
type PresetType struct {
	Key             string `json:"key"`
	Label           string `json:"label"`
	Description     string `json:"description"`
	DefaultSeverity string `json:"defaultSeverity"`
}

// Presets are the built-in presets.
var Presets = []Preset{
	{
		Key:         "generic",
		Name:        "Generic Webhook",
		Description: "Any sender. Choose how it proves itself, then write the mapping from a captured sample.",
		Guide: []string{
			"Point the sender's webhook at the endpoint above.",
			"Set it to prove itself as the verification above says, with the source's secret.",
			"Send one request. It appears as a sample on the Mapping tab, where the mapping turns it into an event.",
			"Use Send Test to check the whole path, then watch the Events tab.",
		},
		Verification: Verification{Method: "hmac", Header: "X-Signature", Prefix: "sha256=", Encoding: "hex"},
		Mapping: Mapping{
			Type:     `{{.body.type | default "webhook.received"}}`,
			Title:    `{{.body.title}}`,
			Body:     `{{.body.message}}`,
			Severity: `{{.body.severity}}`,
			Link:     `{{.body.url}}`,
		},
	},
	{
		Key:  "wehostit-website",
		Name: "WeHostIt Website",
		Description: "Orders, contact forms and payment problems from the WeHostIt website, signed with a timestamped HMAC. " +
			"The event type is whatever the site sends, such as website.order.created.",
		Guide: []string{
			"Give the website the endpoint above and the source's secret.",
			"The website signs each request as the payload below shows: an HMAC of the timestamp, a dot and the body, with a delivery ID.",
			"Send an event from the website, or use Send Test here, then watch the Events tab.",
		},
		Verification: Verification{Method: "hmac", Header: "X-WHI-Signature", Prefix: "sha256=", Encoding: "hex",
			TimestampHeader: "X-WHI-Timestamp", ToleranceSeconds: 300, DeliveryHeader: "X-WHI-Delivery"},
		Mapping: Mapping{
			Type:       `{{.body.type}}`,
			Title:      `{{.body.title}}`,
			Body:       `{{.body.message}}`,
			Severity:   `{{.body.severity}}`,
			Link:       `{{.body.url}}`,
			DedupKey:   `{{.body.key}}`,
			FieldsFrom: "body.fields",
		},
		Payload: `POST with Content-Type: application/json
X-WHI-Timestamp: <unix seconds>
X-WHI-Delivery: <an ID unique to the delivery>
X-WHI-Signature: sha256=<hex HMAC-SHA256 of timestamp "." body, with the source's secret>

{"type": "website.order.created", "title": "New order #1042", "message": "...", "severity": "info",
 "url": "https://...", "key": "optional deduplication key", "fields": {"order": "1042", "total": "49.00"}}`,
	},
	{
		Key:  "gitlab",
		Name: "GitLab",
		Description: "Pushes, merge requests, pipelines, deployments, issues, comments, releases and members from a GitLab project or group webhook, " +
			"proved by its secret token. A failed pipeline or deployment stays open until the next one succeeds.",
		Guide: []string{
			"In GitLab, open the project (or group) and go to Settings → Webhooks, then Add New Webhook.",
			"Paste the endpoint above as the URL, and the source's secret as the Secret Token.",
			"Tick the events to send: Push, Merge Request, Pipeline, Deployment, Issues, Comments, Releases and, for a group, Member events. Others are dropped.",
			"Keep SSL verification on, save, then use Test on the webhook and watch the Events tab.",
		},
		Verification: Verification{Method: "token", Header: "X-Gitlab-Token", DeliveryHeader: "X-Gitlab-Event-UUID"},
		Mapping:      gitlabMapping,
		EventTypes: []PresetType{
			{"gitlab.push", "Push", "Commits pushed to a branch.", "info"},
			{"gitlab.merge_request.opened", "Merge Request Opened", "A merge request was opened or reopened.", "info"},
			{"gitlab.merge_request.merged", "Merge Request Merged", "A merge request was merged.", "info"},
			{"gitlab.merge_request.closed", "Merge Request Closed", "A merge request was closed without merging.", "info"},
			{"gitlab.merge_request.approved", "Merge Request Approved", "A merge request was approved.", "info"},
			{"gitlab.pipeline.failed", "Pipeline Failed", "A pipeline failed. It stays open until a pipeline on the same ref succeeds.", "warning"},
			{"gitlab.pipeline.succeeded", "Pipeline Succeeded", "A pipeline succeeded, resolving a failure on the same ref.", "info"},
			{"gitlab.pipeline.canceled", "Pipeline Canceled", "A pipeline was canceled.", "info"},
			{"gitlab.deployment.success", "Deployment Succeeded", "A deployment finished, resolving a failure in the same environment.", "info"},
			{"gitlab.deployment.failed", "Deployment Failed", "A deployment failed. It stays open until a deployment to the same environment succeeds.", "warning"},
			{"gitlab.issue.opened", "Issue Opened", "An issue was opened or reopened.", "info"},
			{"gitlab.issue.closed", "Issue Closed", "An issue was closed.", "info"},
			{"gitlab.note", "Comment", "A comment on a commit, merge request, issue or snippet.", "info"},
			{"gitlab.release", "Release", "A release was published.", "info"},
			{"gitlab.member", "Member Change", "Someone was added to, removed from or changed in a group.", "info"},
		},
	},
	{
		Key:  "authentik",
		Name: "Authentik",
		Description: "Sign-ins, failed sign-ins, password changes, policy and configuration problems, updates and model changes from Authentik, " +
			"sent by a notification rule through a generic webhook transport with a token header.",
		Guide: []string{
			"In Authentik's admin interface, go to Customization → Property Mappings and create two Webhook Mappings with the code below: one for the body, one for the headers.",
			"In the header mapping, replace <the source's secret> with the source's secret.",
			"Go to Events → Notification Transports and create a transport: mode Webhook (generic), the endpoint above as the Webhook URL, and the two mappings as Webhook Body Mapping and Webhook Header Mapping.",
			"Go to Events → Notification Rules, create or open a rule, choose the transport, a group to notify and a severity, and bind the event matcher policies for the events you want.",
			"Use Test on the transport, then watch the Events tab. One event notifies once, however many people the rule's group has.",
		},
		Verification: Verification{Method: "token", Header: "X-Authentik-Token", DeliveryHeader: "X-Authentik-Delivery"},
		Mapping:      authentikMapping,
		Payload: `Webhook Body Mapping (Customization → Property Mappings → Webhook Mapping):

event = notification.event
return {
    "action": event.action if event else "",
    "severity": notification.severity,
    "body": notification.body,
    "user": (event.user or {}).get("username", "") if event else "",
    "client_ip": (event.client_ip or "") if event else "",
    "context": event.context if event else {},
}

Webhook Header Mapping:

return {
    "X-Authentik-Token": "<the source's secret>",
    "X-Authentik-Delivery": str(notification.event.pk) if notification.event else "",
}`,
		EventTypes: []PresetType{
			{"authentik.login.failed", "Failed Sign-In", "Someone failed to sign in.", "warning"},
			{"authentik.login.succeeded", "Sign-In", "Someone signed in.", "info"},
			{"authentik.password.changed", "Password Changed", "A user's password was set or changed.", "info"},
			{"authentik.policy.exception", "Policy Exception", "A policy failed while it ran.", "warning"},
			{"authentik.configuration.error", "Configuration Error", "Authentik found a problem with its configuration.", "warning"},
			{"authentik.update.available", "Update Available", "A new Authentik version is out.", "info"},
			{"authentik.model.created", "Object Created", "An object such as a user, group, flow or provider was created.", "info"},
			{"authentik.model.updated", "Object Updated", "An object such as a user, group, flow or provider was changed.", "info"},
			{"authentik.model.deleted", "Object Deleted", "An object such as a user, group, flow or provider was deleted.", "info"},
			{"authentik.notification", "Notification", "A notification without an event action, as Authentik sends without the body mapping.", "info"},
		},
	},
}

// gitlabMapping reads GitLab's webhook payloads, which name their kind in
// object_kind (member events carry only event_name). Pipelines and
// deployments between start and finish are dropped, as are kinds and
// actions without an event type.
var gitlabMapping = Mapping{
	DropWhen: `{{- $k := print .body.object_kind -}}
{{- if eq $k "push"}}{{if eq (print .body.total_commits_count) "0"}}drop{{end}}
{{- else if eq $k "merge_request"}}{{with .body.object_attributes}}{{if not (eq (print .action) "open" "reopen" "merge" "close" "approved" "approval")}}drop{{end}}{{end}}
{{- else if eq $k "pipeline"}}{{with .body.object_attributes}}{{if not (eq (print .status) "failed" "success" "canceled")}}drop{{end}}{{end}}
{{- else if eq $k "deployment"}}{{if not (eq (print .body.status) "success" "failed")}}drop{{end}}
{{- else if eq $k "issue"}}{{with .body.object_attributes}}{{if not (eq (print .action) "open" "reopen" "close")}}drop{{end}}{{end}}
{{- else if eq $k "note"}}
{{- else if eq $k "release"}}{{if ne (print .body.action) "create"}}drop{{end}}
{{- else if submatch "^(user_)" (print .body.event_name)}}
{{- else}}drop{{end -}}`,
	Type: `{{- $k := print .body.object_kind -}}
{{- if eq $k "push"}}gitlab.push
{{- else if eq $k "merge_request"}}{{with .body.object_attributes}}{{$a := print .action}}gitlab.merge_request.{{if eq $a "open" "reopen"}}opened{{else if eq $a "merge"}}merged{{else if eq $a "close"}}closed{{else}}approved{{end}}{{end}}
{{- else if eq $k "pipeline"}}{{with .body.object_attributes}}gitlab.pipeline.{{if eq (print .status) "success"}}succeeded{{else}}{{.status}}{{end}}{{end}}
{{- else if eq $k "deployment"}}gitlab.deployment.{{.body.status}}
{{- else if eq $k "issue"}}{{with .body.object_attributes}}gitlab.issue.{{if eq (print .action) "close"}}closed{{else}}opened{{end}}{{end}}
{{- else if eq $k "note"}}gitlab.note
{{- else if eq $k "release"}}gitlab.release
{{- else}}gitlab.member{{end -}}`,
	Title: `{{- $k := print .body.object_kind -}}
{{- if eq $k "push"}}{{.body.user_name}} pushed {{.body.total_commits_count}} {{if eq (print .body.total_commits_count) "1"}}commit{{else}}commits{{end}} to {{replace "refs/heads/" "" (print .body.ref)}}{{with .body.project}} in {{.path_with_namespace}}{{end}}
{{- else if eq $k "merge_request"}}{{with .body.object_attributes}}{{$a := print .action}}Merge request !{{.iid}} {{if eq $a "open"}}opened{{else if eq $a "reopen"}}reopened{{else if eq $a "merge"}}merged{{else if eq $a "close"}}closed{{else}}approved{{end}}: {{.title}}{{end}}
{{- else if eq $k "pipeline"}}{{with .body.object_attributes}}Pipeline {{if eq (print .status) "success"}}succeeded{{else}}{{.status}}{{end}} on {{.ref}}{{end}}{{with .body.project}} in {{.path_with_namespace}}{{end}}
{{- else if eq $k "deployment"}}Deployment to {{.body.environment}} {{if eq (print .body.status) "success"}}succeeded{{else}}failed{{end}}{{with .body.project}} in {{.path_with_namespace}}{{end}}
{{- else if eq $k "issue"}}{{with .body.object_attributes}}Issue #{{.iid}} {{if eq (print .action) "close"}}closed{{else if eq (print .action) "reopen"}}reopened{{else}}opened{{end}}: {{.title}}{{end}}
{{- else if eq $k "note"}}{{with .body.user}}{{.name}}{{end}} commented on {{with .body.merge_request}}merge request !{{.iid}}: {{.title}}{{else}}{{with .body.issue}}issue #{{.iid}}: {{.title}}{{else}}{{with .body.commit}}commit {{submatch "^(.{8})" (print .id)}}{{else}}a snippet{{end}}{{end}}{{end}}
{{- else if eq $k "release"}}Release {{.body.name}} published{{with .body.project}} in {{.path_with_namespace}}{{end}}
{{- else}}{{$e := print .body.event_name}}{{.body.user_name}} {{if eq $e "user_add_to_group" "user_add_to_team"}}added to{{else if eq $e "user_remove_from_group" "user_remove_from_team"}}removed from{{else if eq $e "user_access_request_to_group"}}asked to join{{else}}changed in{{end}} {{.body.group_name}}{{end -}}`,
	Body: `{{- $k := print .body.object_kind -}}
{{- if eq $k "merge_request"}}{{with .body.object_attributes}}{{.source_branch}} → {{.target_branch}}{{end}}
{{- else if eq $k "pipeline"}}{{with .body.commit}}{{.message | default "" | truncate 500}}{{end}}
{{- else if eq $k "deployment"}}{{.body.commit_title}}
{{- else if eq $k "issue"}}{{with .body.object_attributes}}{{.description | default "" | truncate 500}}{{end}}
{{- else if eq $k "note"}}{{with .body.object_attributes}}{{.note | default "" | truncate 500}}{{end}}
{{- else if eq $k "release"}}{{.body.description | default "" | truncate 500}}
{{- else if ne $k "push"}}{{with .body.group_access}}Access: {{.}}{{end}}{{end -}}`,
	Link: `{{- $k := print .body.object_kind -}}
{{- if eq $k "push"}}{{with .body.project}}{{.web_url}}{{end}}/-/commits/{{replace "refs/heads/" "" (print .body.ref)}}
{{- else if eq $k "pipeline"}}{{with .body.object_attributes}}{{if .url}}{{.url}}{{else}}{{with $.body.project}}{{.web_url}}{{end}}/-/pipelines/{{printf "%.0f" .id}}{{end}}{{end}}
{{- else if eq $k "deployment"}}{{.body.deployable_url}}
{{- else if eq $k "release"}}{{.body.url}}
{{- else}}{{with .body.object_attributes}}{{.url}}{{end}}{{end -}}`,
	SubjectKind: `{{if .body.project}}project{{else if .body.group_path}}group{{end}}`,
	SubjectID:   `{{with .body.project}}{{.path_with_namespace}}{{else}}{{.body.group_path}}{{end}}`,
	SubjectName: `{{with .body.project}}{{.name}}{{else}}{{.body.group_name}}{{end}}`,
	DedupKey: `{{- $k := print .body.object_kind -}}
{{- if eq $k "pipeline"}}{{with .body.object_attributes}}{{if ne (print .status) "canceled"}}gitlab:pipeline:{{with $.body.project}}{{.path_with_namespace}}{{end}}:{{.ref}}{{end}}{{end}}
{{- else if eq $k "deployment"}}gitlab:deploy:{{with .body.project}}{{.path_with_namespace}}{{end}}:{{.body.environment}}{{end -}}`,
	ResolveWhen: `{{- $k := print .body.object_kind -}}
{{- if eq $k "pipeline"}}{{with .body.object_attributes}}{{eq (print .status) "success"}}{{end}}
{{- else if eq $k "deployment"}}{{eq (print .body.status) "success"}}{{end -}}`,
	Fields: map[string]string{
		"project": `{{with .body.project}}{{.path_with_namespace}}{{else}}{{.body.group_path}}{{end}}`,
		"ref": `{{- $k := print .body.object_kind -}}
{{- if eq $k "push"}}{{replace "refs/heads/" "" (print .body.ref)}}
{{- else if eq $k "pipeline"}}{{with .body.object_attributes}}{{.ref}}{{end}}
{{- else if eq $k "merge_request"}}{{with .body.object_attributes}}{{.source_branch}}{{end}}
{{- else if eq $k "deployment"}}{{.body.ref}}
{{- else if eq $k "release"}}{{.body.tag}}{{end -}}`,
		"user": `{{with .body.user}}{{.name}}{{else}}{{.body.user_name}}{{end}}`,
		"status": `{{- $k := print .body.object_kind -}}
{{- if eq $k "pipeline"}}{{with .body.object_attributes}}{{.status}}{{end}}
{{- else if eq $k "deployment"}}{{.body.status}}
{{- else if eq $k "merge_request" "issue"}}{{with .body.object_attributes}}{{.action}}{{end}}
{{- else if eq $k "release"}}{{.body.action}}{{end -}}`,
	},
}

// authentikUser is who an Authentik event is about: the preset mapping's
// user, or Authentik's own event_user_username without it.
const authentikUser = `{{.body.user | default (.body.event_user_username | default "")}}`

// authentikMapping reads the body the Authentik preset's webhook mapping
// sends, and Authentik's own body when the mapping is left out.
var authentikMapping = Mapping{
	Type: `{{- $a := print .body.action -}}
{{- if eq $a "login_failed"}}authentik.login.failed
{{- else if eq $a "login"}}authentik.login.succeeded
{{- else if eq $a "password_set"}}authentik.password.changed
{{- else if eq $a "policy_exception"}}authentik.policy.exception
{{- else if eq $a "configuration_error"}}authentik.configuration.error
{{- else if eq $a "update_available"}}authentik.update.available
{{- else if eq $a "model_created"}}authentik.model.created
{{- else if eq $a "model_updated"}}authentik.model.updated
{{- else if eq $a "model_deleted"}}authentik.model.deleted
{{- else if eq $a "" "<nil>" "<no value>"}}authentik.notification
{{- else}}authentik.{{snake $a}}{{end -}}`,
	Title: `{{- $a := print .body.action -}}
{{- $u := .body.user | default (.body.event_user_username | default "") -}}
{{- if eq $a "login_failed"}}Failed sign-in{{with .body.context}}{{with .username}} for {{.}}{{end}}{{end}}
{{- else if eq $a "login"}}{{$u}} signed in
{{- else if eq $a "password_set"}}Password changed for {{$u}}
{{- else if eq $a "policy_exception"}}Policy exception{{with .body.context}}{{with .message}}: {{.}}{{end}}{{end}}
{{- else if eq $a "configuration_error"}}Configuration error{{with .body.context}}{{with .message}}: {{.}}{{end}}{{end}}
{{- else if eq $a "update_available"}}Authentik {{with .body.context}}{{with .new_version}}{{.}} {{end}}{{end}}is available
{{- else if eq $a "model_created" "model_updated" "model_deleted"}}{{with .body.context}}{{with .model}}{{.model_name}} {{.name}} {{end}}{{end}}{{replace "model_" "" $a}}{{with $u}} by {{.}}{{end}}
{{- else if eq $a "" "<nil>" "<no value>"}}{{.body.body | default "Authentik notification" | truncate 120}}
{{- else}}Authentik: {{replace "_" " " $a}}{{with $u}} by {{.}}{{end}}{{end -}}`,
	Body:        `{{.body.body}}`,
	Severity:    `{{.body.severity}}`,
	SubjectKind: `{{if .body.user | default (.body.event_user_username | default "")}}user{{end}}`,
	SubjectID:   authentikUser,
	SubjectName: authentikUser,
	FieldsFrom:  "body.context",
	Fields: map[string]string{
		"action":    `{{.body.action}}`,
		"user":      authentikUser,
		"client_ip": `{{.body.client_ip}}`,
	},
}

func presetByKey(key string) (Preset, bool) {
	for _, p := range Presets {
		if p.Key == key {
			return p, true
		}
	}
	return Preset{}, false
}
