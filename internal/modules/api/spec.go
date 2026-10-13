package api

import (
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/definitions"
	"wemanageit/internal/hostinfo"
	"wemanageit/internal/modules/aci"
	"wemanageit/internal/modules/actions"
	"wemanageit/internal/modules/alerts"
	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/modules/apps"
	"wemanageit/internal/modules/auth"
	"wemanageit/internal/modules/automation"
	"wemanageit/internal/modules/backuppolicies"
	"wemanageit/internal/modules/backups"
	"wemanageit/internal/modules/builders"
	"wemanageit/internal/modules/builds"
	"wemanageit/internal/modules/certificates"
	"wemanageit/internal/modules/checkouts"
	"wemanageit/internal/modules/containers"
	"wemanageit/internal/modules/delivery"
	"wemanageit/internal/modules/environments"
	"wemanageit/internal/modules/fleets"
	"wemanageit/internal/modules/flows"
	gitmodule "wemanageit/internal/modules/git"
	"wemanageit/internal/modules/gitops"
	"wemanageit/internal/modules/hosts"
	"wemanageit/internal/modules/imports"
	"wemanageit/internal/modules/jobs"
	"wemanageit/internal/modules/kubernetes"
	"wemanageit/internal/modules/monitoring"
	"wemanageit/internal/modules/moves"
	"wemanageit/internal/modules/pangolin"
	"wemanageit/internal/modules/pbs"
	"wemanageit/internal/modules/procedures"
	"wemanageit/internal/modules/proxmox"
	"wemanageit/internal/modules/registries"
	"wemanageit/internal/modules/resources"
	"wemanageit/internal/modules/routes"
	"wemanageit/internal/modules/schedules"
	"wemanageit/internal/modules/servicelogs"
	"wemanageit/internal/modules/settings"
	"wemanageit/internal/modules/stacks"
	"wemanageit/internal/modules/templates"
	"wemanageit/internal/modules/terminals"
	"wemanageit/internal/modules/triggers"
	"wemanageit/internal/modules/updates"
	"wemanageit/internal/modules/versions"
	"wemanageit/internal/modules/vulnerabilities"
	"wemanageit/internal/modules/webhooks"
	"wemanageit/internal/modules/websites"
	"wemanageit/internal/modules/workers"
	"wemanageit/internal/modules/workspaces"
	"wemanageit/internal/platform"
)

type schema = map[string]any

func ref(name string) schema   { return schema{"$ref": "#/components/schemas/" + name} }
func array(item schema) schema { return schema{"type": "array", "items": item} }
func fields(spec string) schema {
	p := schema{}
	for _, field := range strings.Fields(spec) {
		name, kind, _ := strings.Cut(field, ":")
		s := schema{"type": "string"}
		switch kind {
		case "int":
			s = schema{"type": "integer"}
		case "bool":
			s = schema{"type": "boolean"}
		case "strings":
			s = array(schema{"type": "string"})
		case "object":
			s = schema{"type": "object", "additionalProperties": true}
		case "":
		default:
			s = ref(kind)
		}
		p[name] = s
	}
	return schema{"type": "object", "properties": p, "additionalProperties": false}
}
func required(s schema, names ...string) schema { s["required"] = names; return s }
func typed(v any) schema                        { return typeSchema(reflect.TypeOf(v)) }
func typeSchema(t reflect.Type) schema {
	if t == reflect.TypeOf(time.Time{}) {
		return schema{"type": "string", "format": "date-time"}
	}
	// Raw JSON (results, forms, payloads) is any JSON value.
	if t == reflect.TypeOf(json.RawMessage{}) {
		return schema{}
	}
	// An Action's inputs are themselves a JSON Schema, which nests.
	// Flow steps nest too.
	if t == reflect.TypeOf(flows.Step{}) {
		return schema{"type": "object", "additionalProperties": true, "description": "An OpenFlow module: id, summary, value (type rawscript, script, flow, forloopflow, whileloopflow, branchone, branchall or identity, with content, language, path, input_transforms, iterator, modules, branches, default, parallel, parallelism, skip_failures and x-wmi-runtime and x-wmi-settings), stop_after_if, skip_if, sleep, cache_ttl, timeout, retry, mock and continue_on_error."}
	}
	if t == reflect.TypeOf(websites.Field{}) {
		return schema{"type": "object", "additionalProperties": true, "description": "A content field: key, label, type (text, longtext, number, boolean, url, image, enum, object, list or json), help, options, title, readOnly, fields (an object's members) and item (a list's item field)."}
	}
	if t == reflect.TypeOf(actions.Schema{}) {
		return schema{"type": "object", "additionalProperties": true, "description": "A JSON Schema of the inputs: type, title, description, default, enum, format, minimum, maximum, minLength, maxLength, pattern, properties, required, items, and x-wmi-order, x-wmi-resource, x-wmi-inferred and x-wmi-main."}
	}
	switch t.Kind() {
	case reflect.Pointer:
		return schema{"anyOf": []any{typeSchema(t.Elem()), schema{"type": "null"}}}
	case reflect.String:
		return schema{"type": "string"}
	case reflect.Bool:
		return schema{"type": "boolean"}
	case reflect.Int, reflect.Int32, reflect.Int64, reflect.Uint, reflect.Uint64:
		return schema{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return schema{"type": "number"}
	case reflect.Slice, reflect.Array:
		return schema{"anyOf": []any{array(typeSchema(t.Elem())), schema{"type": "null"}}}
	case reflect.Map:
		return schema{"anyOf": []any{schema{"type": "object", "additionalProperties": typeSchema(t.Elem())}, schema{"type": "null"}}}
	case reflect.Struct:
		p := schema{}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			if !f.IsExported() {
				continue
			}
			name := strings.Split(f.Tag.Get("json"), ",")[0]
			if name == "-" {
				continue
			}
			// Untagged embedded structs are flattened, as encoding/json
			// does.
			if embedded := f.Type; f.Anonymous && name == "" && (embedded.Kind() == reflect.Struct || embedded.Kind() == reflect.Pointer && embedded.Elem().Kind() == reflect.Struct) {
				if embedded.Kind() == reflect.Pointer {
					embedded = embedded.Elem()
				}
				for k, v := range typeSchema(embedded)["properties"].(schema) {
					if _, own := p[k]; !own {
						p[k] = v
					}
				}
				continue
			}
			if name == "" {
				name = f.Name
			}
			p[name] = typeSchema(f.Type)
		}
		return schema{"type": "object", "properties": p, "additionalProperties": false}
	default:
		return schema{}
	}
}

type route struct {
	method, path, title, input, output, access string
	status                                     int
	note                                       string
}

// Access: public, user (session or key), admin, operator, session, session-admin.
// Keep the catalog explicit: route coverage tests fail when handlers are added
// without a contract. Schemas reuse exported wire types where possible.
var catalog = []route{
	{"GET", "/api/webhooks", "List Git webhook triggers", "", "Webhook[]", "admin", 200, "Secrets are never returned."},
	{"POST", "/api/webhooks", "Create a Git webhook trigger", "WebhookInput", "Webhook", "admin", 200, "Generate a secret separately. action checkout.pull targets a checkout of the repository and pulls the pushed commit; on a Builder with a saved command it runs that command after a fresh clone."},
	{"PUT", "/api/webhooks/{id}", "Update a Git webhook trigger", "WebhookInput", "Webhook", "admin", 200, "Current version required; saving assigns ownership to the current administrator."},
	{"DELETE", "/api/webhooks/{id}", "Delete a Git webhook trigger", "Version", "OK", "admin", 200, "Deletes history; accepted jobs continue."},
	{"POST", "/api/webhooks/{id}/secret", "Rotate webhook secret", "Version", "WebhookSecret", "admin", 200, "Returned once; invalidates the old secret immediately and increments version."},
	{"GET", "/api/webhooks/{id}/deliveries", "Read webhook deliveries", "", "DeliveryPage", "admin", 200, "Newest first, 50 per page; nextCursor=0 ends pagination."},
	{"GET", "/api/gitops/syncs", "List Resource Syncs", "", "ResourceSync[]", "admin", 200, ""},
	{"POST", "/api/gitops/syncs", "Create a Resource Sync", "ResourceSyncInput", "ID", "admin", 200, ""},
	{"PUT", "/api/gitops/syncs/{id}", "Update a Resource Sync", "ResourceSyncInput", "ID", "admin", 200, "Current version required."},
	{"DELETE", "/api/gitops/syncs/{id}", "Delete a Resource Sync", "", "OK", "admin", 200, ""},
	{"GET", "/api/gitops/syncs/{id}/plan", "Read a Resource Sync plan", "", "ResourcePlan", "admin", 200, ""},
	{"POST", "/api/gitops/syncs/{id}/refresh", "Queue a Resource Sync plan", "", "Job", "admin", 202, ""},
	{"POST", "/api/gitops/syncs/{id}/apply", "Apply a reviewed Resource Sync plan", "PlanApproval", "Job", "admin", 202, "Requires the exact reviewed digest; current state is rechecked."},
	{"GET", "/api/gitops/automations", "List GitOps automation", "", "GitOpsAutomation[]", "admin", 200, "Polling, reconciliation, change windows and Git-only locks for Git repositories and Resource Syncs, with each target's latest automatic run."},
	{"PUT", "/api/gitops/automations/{kind}/{id}", "Save GitOps automation", "GitOpsAutomationInput", "GitOpsAutomation", "admin", 200, "kind is repository or sync. version=0 creates; updates require the current version. pollMinutes 1–1440 and reconcileMinutes 5–10080 (0 turns either off). autoApply (syncs only) applies plans without review. Windows use days sun–sat and HH:MM in timezone. Saving makes you the actor for automatic runs."},
	{"DELETE", "/api/gitops/automations/{kind}/{id}", "Delete GitOps automation", "Version", "OK", "admin", 200, "Current version required. Removes polling, reconciliation, windows and Git-only locks for the target."},
	{"POST", "/api/gitops/automations/{kind}/{id}/run", "Run GitOps automation now", "", "Job", "admin", 202, "Queues the automatic action as you: a repository's deploy (or sync), or a sync's reconcile (or plan). Manual runs are not limited by change windows."},
	{"GET", "/api/gitops/export", "Export declarative configuration", "", "ResourceExport", "admin", 200, ""},
	{"GET", "/api/auth/status", "Read sign-in options", "", "AuthStatus", "public", 200, ""},
	{"POST", "/api/auth/setup", "Create the first administrator", "Setup", "User", "public", 200, "Requires the one-time startup setup token. Username 3–64 characters; password 12–72 bytes."},
	{"POST", "/api/auth/login", "Sign in with a password", "Credentials", "User", "public", 200, "May return 202 MFA challenge flags; use the challenge cookie with a second-factor endpoint."},
	{"POST", "/api/auth/logout", "Sign out", "", "OK", "public", 200, "Expires the browser session cookie."},
	{"POST", "/api/auth/register", "Register a local account", "Credentials", "Registration", "public", 201, "Subject to workspace registration and approval policy."},
	{"POST", "/api/auth/directory/{id}/login", "Sign in through a directory", "Credentials", "User", "public", 200, "May return 202 MFA challenge flags."},
	{"GET", "/api/auth/challenge", "Read second-factor options", "", "Challenge", "public", 200, "Requires a pending wmi_challenge cookie from primary sign-in."},
	{"POST", "/api/auth/factor/totp", "Complete TOTP or recovery sign-in", "Code", "User", "public", 200, "Requires a pending challenge cookie."},
	{"POST", "/api/auth/factor/passkey/begin", "Begin passkey sign-in", "", "PasskeyOptions", "public", 200, "Requires a pending challenge cookie."},
	{"POST", "/api/auth/factor/passkey/finish", "Complete passkey sign-in", "PasskeyFinish", "User", "public", 200, "Requires a pending challenge cookie and WebAuthn assertion."},
	{"POST", "/api/auth/providers/{id}/start", "Begin provider sign-in", "", "URL", "public", 200, "Returns a provider authorization URL and sets the flow cookie."},
	{"GET", "/api/me", "Read current identity", "", "Me", "user", 200, "API keys return their effective role, capped by the owner's current role."},
	{"GET", "/api/users", "List users", "", "User[]", "session-admin", 200, ""},
	{"POST", "/api/users", "Create a user", "CreateUser", "User", "session-admin", 201, "Requires a recent browser sign-in."},
	{"POST", "/api/auth/password-reset", "Ask for a password reset link", "PasswordResetRequest", "Message", "public", 202, "account is a username or email. Always the same answer; when it matches an active local account with an email, a single-use link valid for 30 minutes is emailed to it, pointing at the public address. 503 until the mail server and public address are set. 429 after five requests in 15 minutes from one address; at most three links an hour per account."},
	{"POST", "/api/auth/password-reset/confirm", "Set a new password with a reset link", "PasswordResetConfirm", "Message", "public", 200, "token from the link, password 12–72 bytes. Signs out every session of the account. 400 for an invalid, used or expired token; 429 after ten attempts in 15 minutes from one address."},
	{"GET", "/api/me/account", "Read your account", "", "Account", "session", 200, "Username, email, role, and whether the account has a local password a reset email can replace."},
	{"PUT", "/api/me/email", "Set your email address", "EmailInput", "Email", "session", 200, "Needs a sign-in within five minutes and the current password. Empty removes it. 409 when another account uses it. Voids pending reset links."},
	{"PUT", "/api/me/profile", "Set your display name", "ProfileInput", "Me", "session", 200, "displayName up to 80 characters on one line; empty shows the username. The username does not change. 409 for accounts whose directory sets the name."},
	{"POST", "/api/users/{id}/mfa/reset", "Reset a person's second factors", "MFAResetInput", "MFAReset", "admin", 200, "Removes another person's authenticator, passkeys and recovery codes and signs them out everywhere. Needs a sign-in within five minutes and a reason (5–500 characters), recorded in the audit log; 400 for your own account."},
	{"PUT", "/api/users/{id}/email", "Set a person's email address", "EmailInput", "Email", "admin", 200, "Needs a sign-in within five minutes. Empty removes it."},
	{"GET", "/api/authentication/mail", "Read the mail server", "", "MailServer", "admin", 200, "The SMTP server account email is sent through; the password is never returned (hasPassword)."},
	{"PUT", "/api/authentication/mail", "Save the mail server", "MailServerInput", "MailServer", "admin", 200, "Current version required; needs a sign-in within five minutes. security starttls, tls or none; an empty password keeps the stored one, clearPassword removes it; an empty host turns mail off."},
	{"POST", "/api/authentication/mail/test", "Send a test message", "MailTest", "OK", "admin", 200, "502 with the SMTP error when sending fails."},
	{"POST", "/api/me/password", "Change local password", "Password", "OK", "session", 200, "Requires recent sign-in; revokes all sessions."},
	{"GET", "/api/me/security", "Read account security", "", "SecurityInfo", "session", 200, ""},
	{"POST", "/api/me/totp/begin", "Begin TOTP enrollment", "", "TOTPEnrollment", "session", 200, "Recent sign-in required; returns a one-time enrollment secret."},
	{"POST", "/api/me/totp/finish", "Confirm TOTP enrollment", "TOTPFinish", "RecoveryCodes", "session", 200, "Recent sign-in required; recovery codes are returned once."},
	{"DELETE", "/api/me/totp", "Remove TOTP", "", "OK", "session", 200, "Recent sign-in required."},
	{"POST", "/api/me/passkeys/begin", "Begin passkey enrollment", "Name", "PasskeyOptions", "session", 200, "Recent sign-in required."},
	{"POST", "/api/me/passkeys/finish", "Complete passkey enrollment", "PasskeyFinish", "RecoveryCodes", "session", 200, "Recent sign-in required."},
	{"DELETE", "/api/me/passkeys/{id}", "Remove a passkey", "", "OK", "session", 200, "Recent sign-in required."},
	{"POST", "/api/me/recovery", "Rotate recovery codes", "", "RecoveryCodes", "session", 200, "Recent sign-in required; invalidates previous recovery codes."},
	{"GET", "/api/me/api-keys", "List personal API-key metadata", "", "APIKey[]", "session", 200, "Never returns stored key material."},
	{"POST", "/api/me/api-keys", "Create an API key", "NewAPIKey", "NewKey", "session", 201, "Recent sign-in required. Expiry 1–365 days; role cannot exceed the owner's role. Key returned once."},
	{"DELETE", "/api/me/api-keys/{id}", "Revoke an API key", "", "OK", "session", 200, "Recent sign-in required."},
	{"POST", "/api/me/identities/{id}/link", "Link an OIDC identity", "", "URL", "session", 200, "Recent sign-in required. Returns provider authorization URL."},
	{"POST", "/api/me/directory/{id}/link", "Link a directory identity", "Credentials", "OK", "session", 200, "Recent sign-in required."},
	{"DELETE", "/api/me/identities/{id}", "Unlink an identity", "", "OK", "session", 200, "Recent sign-in required; retain a usable sign-in method."},
	{"GET", "/api/authentication/settings", "Read authentication settings", "", "AuthSettings", "session-admin", 200, ""},
	{"PUT", "/api/authentication/settings", "Save authentication settings", "AuthSettings", "AuthSettings", "session-admin", 200, "Recent sign-in required."},
	{"GET", "/api/authentication/providers", "List identity providers", "", "Provider[]", "session-admin", 200, "Stored credentials are omitted."},
	{"POST", "/api/authentication/providers", "Create an identity provider", "ProviderInput", "Provider", "session-admin", 200, "Recent sign-in required."},
	{"PUT", "/api/authentication/providers/{id}", "Update an identity provider", "ProviderInput", "Provider", "session-admin", 200, "Recent sign-in and current version required."},
	{"POST", "/api/authentication/providers/{id}/sync", "Synchronize directory users", "", "DirectorySync", "session-admin", 200, ""},
	{"GET", "/api/authentication/users", "List account access status", "", "AuthUser[]", "session-admin", 200, ""},
	{"PUT", "/api/authentication/users/{id}", "Approve or disable an account", "AccountStatus", "OK", "session-admin", 200, "Recent sign-in required. Disabling revokes sessions and keys; retain an active administrator."},
	{"PUT", "/api/authentication/users/{id}/role", "Set a user's role by hand", "RoleInput", "RoleResult", "session-admin", 200, "Recent sign-in required. The role becomes manual: role mappings never lower it. 409 when it would remove the last active administrator. The user's API keys are capped at the new role."},
	{"GET", "/api/authentication/users/{id}/access", "Explain a user's access", "", "UserAccess", "admin", 200, "Role and where it comes from (manual, default or a provider's role mappings, with the matched groups), linked identities with the groups they last reported, automation workspace memberships (direct or through a group), sessions, API keys (no secrets), second factors, and the operations the role may not call."},
	{"DELETE", "/api/authentication/users/{id}/sessions", "Sign a user out everywhere", "", "Revoked", "session-admin", 200, "Recent sign-in required. Keeps the caller's own session."},
	{"GET", "/api/authentication/mappings", "List role mappings", "", "RoleMapping[]", "admin", 200, "provider filters by provider ID."},
	{"POST", "/api/authentication/mappings", "Map a provider group to a role", "RoleMappingInput", "IDResponse", "session-admin", 200, "Recent sign-in required. group is the group's exact, stable identifier as the provider reports it (an OIDC claim value or a directory attribute value, such as a DN); names that resemble roles confer nothing. Granting admin needs allowAdmin. The provider needs its group claim or attribute set (409). Rules apply at each user's next sign-in or directory sync, or now with reconcile."},
	{"DELETE", "/api/authentication/mappings/{id}", "Remove a role mapping", "", "OK", "session-admin", 200, "Recent sign-in required. Roles it granted are removed at the next sign-in, sync or reconcile; manual roles are never lowered."},
	{"POST", "/api/authentication/mappings/simulate", "Simulate role mappings", "MappingSimulation", "MappingSimulationResult", "admin", 200, "Evaluates the saved rules, or a draft rules list, for a test subject's groups, and lists the users (from their recorded groups) whose role would change and why. Users without recorded groups are counted in unread. Changes nothing."},
	{"POST", "/api/authentication/providers/{id}/reconcile", "Apply role mappings now", "", "MappingChange[]", "session-admin", 200, "Recent sign-in required. Applies the provider's saved rules to every linked user with recorded groups, in one transaction, and returns the changes. The last active administrator is kept."},
	{"GET", "/api/me/sessions", "List your sessions", "", "Session[]", "session", 200, "Signed-in browser sessions with when they began and were last active, browser, address and sign-in method; current marks this one. Tokens are never returned."},
	{"DELETE", "/api/me/sessions/{id}", "Sign out a session", "", "OK", "session", 200, ""},
	{"GET", "/api/environments", "List environments", "", "Environment[]", "user", 200, "Never returns TLS credentials."},
	{"POST", "/api/environments", "Create an environment", "EnvironmentInput", "Environment", "admin", 200, ""},
	{"PUT", "/api/environments/{id}", "Update an environment", "EnvironmentInput", "Environment", "admin", 200, "Omit tls to retain credentials."},
	{"DELETE", "/api/environments/{id}", "Forget an environment", "", "OK", "admin", 200, "Does not remove engine workloads; referenced environments cannot be removed."},
	{"PUT", "/api/environments/{id}/security", "Set security restrictions", "EnvironmentSecurity", "EnvironmentSecurity", "admin", 200, "Docker environments only (404 otherwise). Each deny flag refuses, for everyone including administrators: bind mounts (named volumes stay allowed), privileged containers, host network/PID/IPC/UTS/user namespaces, host devices and GPUs, added capabilities with security options and sysctls, and container and server terminals and commands. Container creates and replacements answer 403; Compose deployments, Git deployments, Resource Syncs, Procedures and moves fail with the reason. Audited."},
	{"GET", "/api/environments/{id}/health", "Read Docker engine health", "", "Health", "user", 200, "engine is Docker or Podman (from the engine's version components) with its apiVersion."},
	{"GET", "/api/environments/{id}/stats", "Read all running containers' statistics", "", "ContainerStats[]", "user", 200, "One sample per running container, like docker stats: CPU (percent of one core), memory without reclaimable cache and its limit, cumulative network and block I/O, and processes. Sampled eight at a time; a container whose sample fails carries error instead of stats."},
	{"GET", "/api/environments/{id}/containers/{container}/stats", "Read a container's statistics", "", "Stats", "user", 200, "One sample: CPU, memory, per-interface network counters (bytes, packets, errors, drops), block I/O and processes. Counters are cumulative since the container started; compare samples for rates."},
	{"POST", "/api/environments/{id}/containers/{container}/duplicate", "Duplicate a container", "DuplicateInput", "Job", "admin", 202, "Queues a container.create execution with a copy of the full configuration, including settings the editor does not show, under name. Named volumes and bind mounts are shared with the original and anonymous volumes start empty; the copy leaves its Compose project and gets its own hostname and addresses. keepPorts keeps the published host ports (which must be free); otherwise none are published. start starts it. Environment restrictions apply (403)."},
	{"GET", "/api/environments/{id}/containers", "List Docker containers", "", "DockerContainer[]", "user", 200, "Engine response fields may vary by API version."},
	{"GET", "/api/environments/{id}/containers/page", "Page Docker containers", "", "ContainerPage", "user", 200, "Filtered, sorted and paged by Core for very large hosts. q matches name, image or ID; state filters (states counts every match by state); sort name, image, state or created; order asc or desc; limit 1–200 (default 50); offset."},
	{"POST", "/api/environments/{id}/containers", "Queue container creation", "ContainerInput", "Job", "admin", 202, "Supports optional image pull and startup. Credentials from a matching container registry are applied to the pull."},
	{"GET", "/api/environments/{id}/containers/{container}/definition", "Read editable container definition", "", "ContainerDefinition", "admin", 200, "May contain secrets. Use returned revision for replacement."},
	{"POST", "/api/environments/{id}/containers/{container}/replace", "Queue container replacement", "ContainerReplacement", "Job", "admin", 202, "Requires current revision and confirm=true. Preserves unsupported settings and existing storage."},
	{"POST", "/api/environments/{id}/containers/{container}/{action}", "Run a container lifecycle action", "", "OK", "operator", 200, "start, stop, restart, pause, unpause, kill or remove. kill sends SIGKILL, or ?signal= a name (SIGHUP, HUP) or number (1–64). remove requires administrator role and workspace removal setting."},
	{"GET", "/api/environments/{id}/containers/{container}/logs", "Read bounded container logs", "", "Logs", "user", 200, "The last tail lines (default 500, at most 10000) in the since–until range, from stdout, stderr or both, optionally filtered by q (a substring, or a regular expression with regex=true; ignoreCase, invert). lines counts the lines read and matched those returned; limited means older lines exist. Readable by the role chosen in Settings (operators and administrators by default)."},
	{"GET", "/api/environments/{id}/containers/{container}/inspect", "Inspect a container", "", "DockerObject", "user", 200, "Raw Docker inspection with environment values masked. reveal=true shows them to administrators unless Settings forbid it, and is audited. Readable by the role chosen in Settings (administrators by default)."},
	{"GET", "/api/environments/{id}/containers/{container}/summary", "Read a container's runtime identity", "", "ContainerSummary", "user", 200, "Image and image ID, state, health, start and exit, restart count and policy, CPU and memory limits, Compose project and service, ports, networks and mounts, with a CPU and memory sample when running (usage is absent when the engine gives none). No environment values, command line or other labels. Bind-mount host paths are for administrators."},
	{"POST", "/api/environments/{id}/containers/{container}/exec", "Run a command in a container", "ExecInput", "Job", "admin", 202, "Runs once without a terminal, like docker exec, as a container.exec execution with streamed output. shell=true runs command with /bin/sh -c; otherwise args, or command split on spaces, run directly. A non-zero exit status fails the execution; cancelling stops following but may leave the command running. 403 when container terminals are disabled; 409 when the container is not running."},
	{"POST", "/api/environments/{id}/images/pull", "Queue a public-image pull", "ImagePull", "Job", "admin", 202, "Despite the historical name, private images work too: credentials from a container registry matching the image host and environment are applied when the pull runs."},
	{"GET", "/api/environments/{id}/images", "List local images", "", "LocalImage[]", "user", 200, "Newest first. containers counts the containers (running or not) using each image; dangling images have no tags."},
	{"GET", "/api/environments/{id}/images/{image}/inspect", "Inspect an image", "", "DockerObject", "admin", 200, "Raw Docker inspection; may contain build arguments or environment values baked into the image."},
	{"GET", "/api/environments/{id}/images/{image}/history", "Read image layers", "", "ImageLayer[]", "admin", 200, "Build history, newest layer first. createdBy may contain build arguments."},
	{"DELETE", "/api/environments/{id}/images/{image}", "Remove an image", "ImageRemoval", "ImageRemovalResult[]", "admin", 200, "Body optional. tag untags one reference of this image instead of removing it. Images used by containers or with several tags return 409 unless force is set."},
	{"POST", "/api/environments/{id}/images/prune", "Queue an image prune", "ImagePrune", "Job", "admin", 202, "Body optional. Removes dangling images, or with all=true every image no container uses. The job reports reclaimed space."},
	{"POST", "/api/environments/{id}/images/updates", "Check images for updates", "", "ImageUpdate[]", "operator", 200, "Compares each tagged image's pulled digest with the digest its registry serves now (at most 100 tags), using matching registry credentials or anonymous access. Nothing is pulled. status is current, available, local or error."},
	{"GET", "/api/environments/{id}/networks", "List Docker networks", "", "DockerNetwork[]", "user", 200, "Every network with its driver, scope, flags, subnets, options, labels and attached containers with their addresses. predefined marks bridge, host and none."},
	{"POST", "/api/environments/{id}/networks", "Create a Docker network", "NetworkInput", "NetworkCreated", "admin", 201, "driver defaults to bridge (macvlan, ipvlan and plugin drivers work where the engine supports them; overlay needs Swarm). subnets take CIDR subnets with an optional gateway and IP range inside them. options are driver options, such as parent for macvlan."},
	{"POST", "/api/environments/{id}/networks/prune", "Remove unused Docker networks", "", "NetworkPrune", "admin", 200, "Removes every network no container uses; predefined networks stay."},
	{"GET", "/api/environments/{id}/networks/{network}", "Inspect a Docker network", "", "DockerObject", "user", 200, "Docker's raw network inspection, by ID or name."},
	{"DELETE", "/api/environments/{id}/networks/{network}", "Remove a Docker network", "", "OK", "admin", 200, "409 while containers are attached; predefined networks cannot be removed."},
	{"GET", "/api/environments/{id}/volumes", "List Docker volumes", "", "DockerVolume[]", "user", 200, "Every volume with its driver, mountpoint, options, labels and the containers mounting it. Query sizes=true also measures disk usage (slow on large hosts); size is -1 when not measured. anonymous marks volumes Docker named itself."},
	{"POST", "/api/environments/{id}/volumes", "Create a Docker volume", "VolumeInput", "DockerVolume", "admin", 201, "driver defaults to local. options are driver options, such as type, device and o for NFS through the local driver. 409 when the name exists."},
	{"POST", "/api/environments/{id}/volumes/prune", "Remove unused Docker volumes", "VolumePruneInput", "VolumePrune", "admin", 200, "Removes unused anonymous volumes, or every unused volume with all=true (Docker API 1.42 and later). Body is optional."},
	{"GET", "/api/environments/{id}/volumes/{volume}", "Inspect a Docker volume", "", "DockerObject", "user", 200, "Docker's raw volume inspection."},
	{"DELETE", "/api/environments/{id}/volumes/{volume}", "Remove a Docker volume", "", "OK", "admin", 200, "409 while a container (running or stopped) uses it. Deletes the volume's data."},
	{"POST", "/api/environments/{id}/volumes/{volume}/attach", "Attach a volume to a container", "VolumeAttachment", "Job", "admin", 202, "Queues a container replacement that adds the mount at target and keeps every other setting. container is a name or ID. 409 when the target is taken, the volume is already mounted or a Git deployment manages the container."},
	{"POST", "/api/environments/{id}/networks/{network}/{action}", "Connect or disconnect a container", "NetworkConnection", "OK", "admin", 200, "action connect (optional aliases and fixed ipv4 or ipv6 addresses) or disconnect (force for containers that are not running cleanly). container is a name or ID."},
	{"GET", "/api/image-updates", "Read image update status", "", "ImageUpdates", "user", 200, "Each image has pinning: digest, version, floating (a tag that moves: latest, a major or minor version, a channel or codename) or untagged, with the risk and the reference pinned to the registry digest; risky counts flagged images. Settings of the scheduled check (the notification address is never returned), the latest result for every image containers use, automatic update policies, the last 50 events and data decisions (pending, then the 20 latest made) left by rollbacks after the new version could write data. state is current, available, local or error; outdated lists containers still running the old digest."},
	{"PUT", "/api/image-updates/settings", "Save image update settings", "ImageUpdateSettingsInput", "ImageUpdateSettings", "admin", 200, "Current version required. intervalMinutes 15–10080. notifyUrl (http or https) receives JSON with a text summary for newly found updates; it is encrypted and never listed. clearNotify removes it. healthSeconds 0–1800 (kept when omitted) is how long updated containers must stay healthy."},
	{"POST", "/api/image-updates/check", "Queue an image update check", "ImageUpdateCheck", "Job", "admin", 202, "Body optional. Checks one environment (environmentId) or all Docker environments. apply also queues automatic updates. Operators can use the on-demand per-environment check instead."},
	{"PUT", "/api/image-updates/policies", "Turn on automatic image updates", "ImageUpdatePolicyInput", "ID", "admin", 200, "kind container (target is the container name, with environmentId) or stack (target is the saved stack ID; excluded lists services never updated automatically). Automatic updates run as you."},
	{"DELETE", "/api/image-updates/policies/{id}", "Turn off automatic image updates", "", "OK", "admin", 200, ""},
	{"POST", "/api/image-updates/apply", "Update with fresh images now", "ImageUpdateApply", "Job", "admin", 202, "Pulls the images again and redeploys one container (with its current configuration) or stack (except excluded services), then watches the containers for the health window and rolls back to the previous images when they stop running or turn unhealthy. 409 when the backup gate blocks it, with why, or while a data decision for it is pending."},
	{"POST", "/api/image-updates/decisions/{id}", "Decide about data after a rollback", "ImageUpdateDecisionInput", "ImageUpdateDecision", "admin", 200, "decision keep (the data as the new version left it) or restore (from the backup before the update, done as a reviewed restore); note optional. Updates of the container or stack resume. 409 once decided."},
	{"GET", "/api/environments/{id}/kubernetes/protection", "List volume protection plans", "", "KubernetesProtectionPlan[]", "admin", 200, "The cluster's plans with their 20 latest snapshot, drill and restore runs (consistency, snapshots, evidence). verified marks a plan whose latest snapshot set passed a restore drill."},
	{"POST", "/api/environments/{id}/kubernetes/protection", "Create a volume protection plan", "KubernetesProtectionPlan", "ID", "admin", 200, "Directly connected clusters only. namespace, pvcs (1–50), mode quiesce (workloads deployment/NAME or statefulset/NAME scaled to 0 while snapshots are taken) or crash, snapshotClass optional, keep 1–100, verify optional (image, command, timeoutSeconds 10–21600)."},
	{"PUT", "/api/kubernetes-protection/{plan}", "Change a volume protection plan", "KubernetesProtectionPlan", "ID", "admin", 200, "Current version required."},
	{"DELETE", "/api/kubernetes-protection/{plan}", "Remove a volume protection plan", "", "OK", "admin", 200, "Its snapshots stay in the cluster."},
	{"POST", "/api/kubernetes-protection/{plan}/snapshot", "Snapshot a plan's claims", "", "Job", "admin", 202, "CSI volume snapshots of every claim, after stopping the writers in quiesce mode (scaled back afterwards); waits until they are ready and prunes sets beyond keep."},
	{"POST", "/api/kubernetes-protection/{plan}/drill", "Run a restore drill", "KubernetesRestoreRequest", "Job", "admin", 202, "Restores a snapshot set (sourceRun, or the latest) into an isolated namespace, runs the plan's check with the claims mounted at /restore/<claim>, keeps its output and removes the namespace. 409 without a snapshot set."},
	{"POST", "/api/kubernetes-protection/{plan}/restore", "Restore a snapshot set", "KubernetesRestoreRequest", "Job", "admin", 202, "Creates the claims, same names, in targetNamespace of the same cluster (created when missing); refuses claims that exist."},
	{"GET", "/api/environments/{id}/kubernetes", "Read a Kubernetes cluster overview", "", "KubernetesOverview", "user", 200, "Kubernetes environments only: version, nodes with capacity and readiness, namespaces and pod phases (first 2000 pods; truncated is set beyond). snapshotAt is set when an asynchronous agent answered from its last check-in."},
	{"GET", "/api/environments/{id}/kubernetes/namespaces/{ns}", "Read a Kubernetes namespace", "", "KubernetesNamespace", "user", 200, "Deployments, StatefulSets and DaemonSets with desired, ready, updated and available replicas, rollout revision, images, selector, the controller managing the manifest (Helm, Argo CD, Flux) and failing conditions; pods with readiness, restarts, node, owner and waiting reason; services, ingresses and persistent volume claims. Read-only; ingresses and claims are left out when the cluster role does not grant them."},
	{"GET", "/api/environments/{id}/kubernetes/namespaces/{ns}/workloads/{kind}/{name}", "Read a Kubernetes workload", "", "KubernetesWorkload", "user", 200, "kind is Deployment, StatefulSet or DaemonSet. The workload with the pods its selector matches and its 50 most recent events."},
	{"GET", "/api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}", "Read a Kubernetes pod", "", "KubernetesPod", "user", 200, "Node, IP, QoS class, conditions, each container's image and image ID, readiness, restarts, current and last state with reasons and exit code, requests and limits, and recent events."},
	{"GET", "/api/environments/{id}/kubernetes/namespaces/{ns}/pods/{pod}/logs", "Read a pod container's logs", "", "Logs", "user", 200, "container is required. The same options as container logs: tail 1–10000 lines (default 500), since, timestamps, and q with regex, ignoreCase and invert; previous=true reads the instance before the last restart. Uses the logs role from Settings."},
	{"POST", "/api/kubeconfig/contexts", "List kubeconfig contexts", "KubeconfigInput", "KubeContext[]", "admin", 200, "Parses a kubeconfig and reports each context's cluster, server and authentication, with the reason a context cannot be imported (exec plugins, file paths, disabled verification)."},
	{"POST", "/api/kubeconfig/import", "Import a kubeconfig context", "KubeconfigImport", "Environment", "admin", 200, "Creates a Kubernetes environment from one context (default: the current context) after the cluster answers with its credentials. Credentials are stored encrypted; the kubeconfig itself is not kept."},
	{"GET", "/api/environments/{id}/host", "Read engine host details", "", "HostDetails", "user", 200, "Hostname, OS/kernel, CPU/RAM, engine version, storage and logging drivers, root directory, plugins and host-management status."},
	{"PUT", "/api/environments/{id}/host/settings", "Enable or disable host management", "HostSettings", "HostSettings", "admin", 200, "Agent-managed servers only; disabled by default. The agent must also run with -host-root."},
	{"GET", "/api/environments/{id}/host/devices", "List host PCI devices", "", "PCIDevice[]", "admin", 200, "Requires enabled host management."},
	{"GET", "/api/pangolin/connections", "List Pangolin connections", "", "PangolinConnection[]", "admin", 200, "Pangolin organizations reached through the Integration API. API keys and CA certificates are never returned: keySaved says a key is saved, keyValue names the shared value holding it instead, privateCa says a CA is pinned. test is the last connection test."},
	{"POST", "/api/pangolin/connections", "Add a Pangolin connection", "PangolinConnectionInput", "IDVersion", "admin", 200, "url is the Integration API's https address (/v1 is added when missing); orgId the organization's ID; apiKey a write-only organization key, or keyValue a shared value holding it. keyKind root needs serverWide, the separate decision to allow server-wide operations; serverWide needs a root key. caPem trusts a private CA. dashboardUrl is used for Open in Pangolin links."},
	{"PUT", "/api/pangolin/connections/{id}", "Update a Pangolin connection", "PangolinConnectionInput", "IDVersion", "admin", 200, "Current version required. An empty apiKey keeps the saved key; choosing keyValue drops it. Clears the last test."},
	{"DELETE", "/api/pangolin/connections/{id}", "Remove a Pangolin connection", "", "OK", "admin", 200, "Removes it from WeManageIt; nothing changes in Pangolin."},
	{"POST", "/api/pangolin/connections/{id}/test", "Test a Pangolin connection", "", "PangolinTest", "admin", 200, "Reads the organization, its sites and its domains, changing nothing. Each check is ok, denied (the key lacks the permission) or failed. warning flags an organization key that can also list every organization. Errors never contain the key."},
	{"POST", "/api/pangolin/connections/{id}/capabilities", "Discover a Pangolin connection's capabilities", "", "PangolinProfile", "admin", 200, "Read-only probes: routes is public-resource or resource (older releases); edition is Cloud, Enterprise, Community or Unknown with the basis; each capability is available, denied (the key lacks the permission), unsupported (no such route in this release), edition (not licensed) or unchecked (changes, checked when used). Reads are retried up to three times on 429, 502, 503 and 504. 502 when the address serves neither resource route family."},
	{"GET", "/api/pangolin/connections/{id}/operations", "List a Pangolin connection's operations", "", "PangolinOperation[]", "admin", 200, "The 50 latest multi-step changes with each recorded step. state is running, done, failed, interrupted (Core stopped mid-way) or undone."},
	{"POST", "/api/pangolin/operations/{id}/undo", "Undo a Pangolin operation", "", "PangolinOperation", "admin", 200, "Removes what a failed or interrupted operation created, newest first; objects already gone count as removed. 409 for other states or when a removal fails."},
	{"POST", "/api/pangolin/connections/{id}/sync", "Import a Pangolin organization's inventory", "", "PangolinInventory", "admin", 200, "Reads sites, public resources with their targets, private resources and domains (every page), keeps them with stable Pangolin IDs, and maps targets to workloads. 502 with why when Pangolin cannot be read; the previous import is kept. Imports also run every 15 minutes."},
	{"GET", "/api/pangolin/connections/{id}/inventory", "Read a Pangolin connection's inventory", "", "PangolinInventory", "admin", 200, "The last import. stale is set when it is older than 30 minutes or missing; error is why the last import failed. Each target and private resource has a mapping: linked (an administrator chose the workload), matched (one workload on the linked server fits: a container or Compose service by name, a container address, or a published host port), ambiguous (candidates lists them) or unmapped (reason says why). Nothing maps across servers or without a site link."},
	{"PUT", "/api/pangolin/connections/{id}/sites/{site}/link", "Link a Pangolin site to a server", "PangolinSiteLink", "PangolinInventory", "admin", 200, "environmentId is the server the site's connector reaches; empty removes the link. Targets through the site are mapped again. 404 for a site not imported; 400 for an unknown server."},
	{"PUT", "/api/pangolin/connections/{id}/targets/{target}/link", "Link a Pangolin target to a workload", "PangolinTargetLink", "PangolinInventory", "admin", 200, "Settles an ambiguous or unmapped target: kind container, service (resource is project/service) or host on environmentId. An empty environmentId removes the link."},
	{"GET", "/api/environments/{id}/pangolin-access", "Read a container's networking and access", "", "PangolinAccess", "user", 200, "container names the container. Every Pangolin public or private resource whose target maps (matched or linked) to the container or its Compose service on this server, across connections with a site linked to it: address, domain, visibility, Pangolin authentication (none for raw TCP/UDP), site and its status, target health, mapping, Open in Pangolin link, and evidence freshness. unmapped counts ambiguous targets that may reach it. Readable by anyone who may read the server's containers."},
	{"POST", "/api/pangolin/connections/{id}/publish/plan", "Plan publishing a workload through Pangolin", "PangolinPublishInput", "PangolinPlan", "admin", 200, "Imports Pangolin's current state, then plans publishing a container or Compose service (project/service) on environmentId: an HTTP resource on domainId and subdomain (method http or https to the target), or a raw tcp/udp proxyPort (no Pangolin authentication), through siteId, which must be linked to that server. address defaults to the container or service name. sso and roleIds set access for HTTP. steps say what changes (nothing for a repeat); conflicts block it (a domain or proxy port in use by an unmanaged resource, an unlinked site, an unverified domain, a stopped workload, a site connector sharing no Docker network with the workload, or a resource owned elsewhere); checks report the workload, port and reachability; hash fingerprints the plan."},
	{"POST", "/api/pangolin/connections/{id}/publish", "Publish a workload through Pangolin", "PangolinPublishRequest", "Job", "admin", 202, "Queues pangolin.publish with the reviewed plan's hash. The execution plans again and fails without changing anything when the hash differs (Pangolin or the server changed since review) or there are conflicts. Each created object is recorded as an operation step and managed for the workload; on failure the output says what was created and the operation can be undone. Repeats change nothing."},
	{"POST", "/api/pangolin/connections/{id}/unpublish", "Unpublish a workload from Pangolin", "PangolinUnpublishInput", "Job", "admin", 202, "Queues pangolin.unpublish: deletes the targets, then the resources WeManageIt created for the container or Compose service; adopted objects are released, not deleted, and objects another owner manages are refused. 404 when WeManageIt manages nothing for it."},
	{"GET", "/api/pangolin/connections/{id}/managed", "List objects WeManageIt manages in Pangolin", "", "PangolinManaged[]", "admin", 200, "Resources and targets with the workload they serve, their configuration owner (wemanageit or blueprint) and whether WeManageIt created or adopted them."},
	{"GET", "/api/pangolin/connections/{id}/connectors", "List Pangolin site connectors", "", "PangolinConnector[]", "admin", 200, "Connectors WeManageIt deployed or adopted, with their state (deploying, running, connecting, failed or adopted), image, container, whether the container runs and whether Pangolin sees the site online. secretValue names the secret shared value holding a deployed connector's secret."},
	{"POST", "/api/pangolin/connections/{id}/sites", "Create a Pangolin site with a connector", "PangolinProvisionInput", "Job", "admin", 202, "Queues pangolin.site: creates a site with fresh credentials (needs the key's create-site permission and the connection's dashboard address), saves the secret as the secret shared value PANGOLIN_SITE_<siteId>_NEWT_SECRET, deploys the Newt connector (image, by default the pinned NewtImage; optional Docker network) on environmentId, links the site to it and waits for it to come online. Nothing is published through it. A failed deployment leaves an operation that can be undone."},
	{"POST", "/api/pangolin/connections/{id}/sites/{site}/adopt", "Adopt an existing Pangolin connector", "PangolinAdoptInput", "PangolinConnector[]", "admin", 200, "Records a running Newt container on environmentId as the site's connector and links the site to that server, changing nothing in its configuration and publishing nothing. Adopted connectors are not rotated or updated by WeManageIt."},
	{"POST", "/api/pangolin/connections/{id}/sites/{site}/rotate", "Rotate a Pangolin connector's credentials", "PangolinRotateInput", "Job", "admin", 202, "Pangolin's Integration API cannot regenerate site credentials: regenerate them in Pangolin, then send the secret (and newtId when it changed). The secret replaces the shared value and pangolin.site redeploys the connector; the previous one is kept stopped until Pangolin sees the site online, then removed. 409 for adopted connectors."},
	{"POST", "/api/pangolin/connections/{id}/sites/{site}/update", "Update a Pangolin connector", "PangolinUpdateInput", "Job", "admin", 202, "Redeploys a deployed connector with image (a version tag or digest), keeping the previous one until the new one runs and restoring it when it does not. 409 for adopted connectors."},
	{"GET", "/api/pangolin/changes", "List Pangolin changes", "", "PangolinChange[]", "admin", 200, "Reviewed target switches and access changes with their approval and the 20 latest runs (state, the recorded prior state, report, rollback)."},
	{"POST", "/api/pangolin/changes", "Save a Pangolin change", "PangolinChangeInput", "PangolinChange", "admin", 200, "kind switch adds a target (add, with a health check) or enables targets, waits up to readySeconds (5–3600, default 120) for every one to report healthy, then disables the disable list; kind access sets sso, roleIds or blockAccess. windows and requireWindow limit when it may run; stateful needs acknowledgeStateful. A new or edited change is pending until another administrator approves it."},
	{"PUT", "/api/pangolin/changes/{id}", "Edit a Pangolin change", "PangolinChangeInput", "PangolinChange", "admin", 200, "Current version required. Editing resets the approval and makes the editor the author."},
	{"DELETE", "/api/pangolin/changes/{id}", "Delete a Pangolin change", "", "OK", "admin", 200, "Removes the change and its run records; nothing changes in Pangolin."},
	{"POST", "/api/pangolin/changes/{id}/decision", "Approve or reject a Pangolin change", "ProxmoxUpdateDecision", "PangolinChange", "admin", 200, "approve true or false, with the change's version. 403 for the change's author: another administrator decides."},
	{"POST", "/api/pangolin/changes/{id}/run", "Run a Pangolin change", "", "Job", "admin", 202, "Queues pangolin.change, as the Procedure action pangolin.change does. Runs refuse unapproved, edited-since-approval and out-of-window changes without changing anything. A switch records which targets were enabled, adds or enables the new ones, and only disables old ones once every new one reports healthy; unknown health is not readiness, and on timeout the previous targets are restored. Access changes are read back to verify them."},
	{"POST", "/api/pangolin/changes/{id}/rollback", "Roll back a Pangolin change", "", "Job", "admin", 202, "Restores the state recorded before the latest successful run: removes added targets and re-enables or disables targets as they were, or restores sign-in, blocking and roles. 409 when the latest run did not succeed or was already rolled back."},
	{"GET", "/api/pangolin/connections/{id}/containments", "List Pangolin containments", "", "PangolinContainment[]", "admin", 200, "Restrictions vulnerability mitigations put on Pangolin resources: their spec, the policy they replaced (prior), state (pending, applied, released or failed), until and why they were released."},
	{"GET", "/api/pangolin/connections/{id}/recoveries", "List Pangolin recoveries", "", "PangolinRecovery[]", "admin", 200, "Application recoveries with their approval, state (ready, running, drilled, switched, failed or rolled-back), report and record: the backup snapshot restored, the targets before and after, and the access policy kept for rollback."},
	{"POST", "/api/pangolin/recoveries", "Plan a Pangolin recovery", "PangolinRecoveryInput", "PangolinRecovery", "admin", 200, "spec.restorePlanId and restoreDigest name a reviewed backup restore plan (Backups → restore) to the recovery server (restoreConfirm for original-location plans); container or service names the restored workload there. A drill (drill true) restores and waits for the workload to report healthy, and never touches Pangolin; a recovery also needs target, a new target through a site linked to the recovery server. readySeconds (10–3600, default 300) bounds the readiness wait. Recoveries that move traffic need another administrator's approval."},
	{"POST", "/api/pangolin/recoveries/{id}/decision", "Approve a Pangolin recovery", "ProxmoxUpdateDecision", "PangolinRecovery", "admin", 200, "approve true or false with the version; 403 for its author."},
	{"POST", "/api/pangolin/recoveries/{id}/run", "Run a Pangolin recovery", "", "Job", "admin", 202, "Queues pangolin.recovery, as the Procedure action pangolin.recovery does. Drills refuse to run when Pangolin already reaches the workload. The restore plan runs (once); every container of the workload must run and report healthy through its Docker health check (no health check means readiness cannot be shown, and nothing switches); then a recovery adds the health-checked target, waits until Pangolin reports it healthy and disables the old targets, restoring them if it never is, and verifies sign-in, blocking and roles are unchanged. ?rollback=true returns traffic to the recorded targets once."},
	{"POST", "/api/pangolin/protection/plan", "Plan protecting a self-hosted Pangolin", "PangolinProtectInput", "PangolinProtection", "admin", 200, "Finds the Pangolin, Gerbil, Traefik and connector containers on environmentId and returns a backup policy to review and save with POST /api/backup-policies: configPath (and extraPaths) as a path source; for SQLite, docker pause/unpause hooks around the backup so the database and its write-ahead log are copied consistently (post hooks always run); for PostgreSQL, a pg_dump command source; and a docker inspect command source recording the exact images in pangolin-versions.txt. docker sets how the Docker CLI runs (sudo docker, podman). warnings flag moving image tags and, with connectionId, WeManageIt being reachable only through this Pangolin."},
	{"GET", "/api/pangolin/connections/{id}/export", "Export Pangolin configuration evidence", "", "PangolinExport", "admin", 200, "The last imported inventory, marked configuration-evidence: it has no database, keys, certificates, users or secrets and cannot restore Pangolin."},
	{"GET", "/api/pangolin/connections/{id}/events", "Read Pangolin events", "", "PangolinEvents", "admin", 200, "The 200 latest events: health changes WeManageIt saw at imports (sites going offline or online, targets turning unhealthy or healthy; unknown health is neither), and Pangolin's access, request, connection and action events, streamed or polled. streaming, polling (available or unavailable in this edition), the last times, stale (nothing for 30 minutes), note (catching up, gaps, edition limits) and retentionDays."},
	{"POST", "/api/pangolin/connections/{id}/events/stream", "Stream Pangolin events to WeManageIt", "PangolinStreamInput", "OK", "admin", 200, "Creates an HTTP event streaming destination in Pangolin (where the edition has streaming) sending action, access and connection logs to url (by default the public origin; https only) + /hooks/pangolin/{id}/events with a new bearer token, kept only as a hash. 502 explains edition or permission limits."},
	{"PUT", "/api/pangolin/connections/{id}/events/retention", "Set Pangolin event retention", "PangolinRetention", "OK", "admin", 200, "Keeps events retentionDays (1–3650, default 90) and prunes older ones."},
	{"GET", "/api/pbs", "List Proxmox Backup Servers", "", "PBSServer[]", "admin", 200, "Servers read with API tokens; token secrets are never returned. datastores counts the last discovery."},
	{"POST", "/api/pbs", "Add a Proxmox Backup Server", "PBSInput", "IDVersion", "admin", 200, "url is the server's HTTPS address (such as https://pbs.example.org:8007); tokenId is user@realm!name and tokenSecret its write-only secret; fingerprint pins a self-signed certificate. Give the token the Audit role: WeManageIt only reads."},
	{"PUT", "/api/pbs/{id}", "Update a Proxmox Backup Server", "PBSInput", "IDVersion", "admin", 200, "Current version required. An empty tokenSecret keeps the saved one."},
	{"DELETE", "/api/pbs/{id}", "Remove a Proxmox Backup Server", "", "OK", "admin", 200, "Removes it from WeManageIt; nothing changes on the server."},
	{"POST", "/api/pbs/{id}/discover", "Discover a Proxmox Backup Server", "", "PBSInventory", "admin", 200, "Reads the version, datastores with capacity and garbage-collection space, namespaces, backup groups with snapshot counts, last backup, verification (ok, failed, never) and protected snapshots, and the verify, prune and sync jobs. Paths the token may not read are listed in missing. Read-only."},
	{"GET", "/api/pbs/{id}/inventory", "Read a Proxmox Backup Server's inventory", "", "PBSInventory", "admin", 200, "The last discovered inventory; 404 before the first discovery."},
	{"GET", "/api/proxmox", "List Proxmox clusters", "", "ProxmoxIntegration[]", "admin", 200, "Clusters read with API tokens; token secrets are never returned. nodes and guests count the last discovery; error is why the last one failed."},
	{"POST", "/api/proxmox", "Add a Proxmox cluster", "ProxmoxInput", "IDVersion", "admin", 200, "url is the cluster's HTTPS address; tokenId is user@realm!name and tokenSecret its write-only secret (a read-only PVEAuditor role is enough); fingerprint pins a self-signed certificate (SHA-256)."},
	{"PUT", "/api/proxmox/{id}", "Update a Proxmox cluster", "ProxmoxInput", "IDVersion", "admin", 200, "Current version required. An empty tokenSecret keeps the saved one."},
	{"DELETE", "/api/proxmox/{id}", "Remove a Proxmox cluster", "", "OK", "admin", 200, "Removes it from WeManageIt; nothing changes on the cluster."},
	{"POST", "/api/proxmox/{id}/discover", "Discover a Proxmox cluster", "", "ProxmoxInventory", "admin", 200, "Reads nodes, virtual machines, LXC containers and storage now, with each guest's storage volumes and each storage's guests, and keeps it. 502 with why when the cluster cannot be read."},
	{"GET", "/api/proxmox/{id}/inventory", "Read a Proxmox cluster's inventory", "", "ProxmoxInventory", "admin", 200, "The last discovered inventory; 404 before the first discovery."},
	{"GET", "/api/proxmox/{id}/backups", "List Proxmox backups", "", "ProxmoxBackups", "admin", 200, "Backups on the cluster's backup storages, newest first, with Proxmox Backup Server's verification and WeManageIt's last successful verification, and WeManageIt's 50 latest backup, restore and verification records. errors lists storages that could not be read."},
	{"POST", "/api/proxmox/{id}/backups", "Back up a Proxmox guest", "ProxmoxBackupInput", "Job", "admin", 202, "vzdump of a discovered guest to a storage that holds backups. mode snapshot (default), suspend or stop. The record's consistency says whether the QEMU guest agent froze the file systems, the guest was stopped, or the copy is crash-consistent."},
	{"POST", "/api/proxmox/{id}/backups/verify", "Verify a Proxmox backup", "ProxmoxVerifyInput", "Job", "admin", 202, "Restores the backup to a temporary guest (next free ID, unique MACs, not started) on storage, checks its configuration and disks, then removes it with its disks."},
	{"POST", "/api/proxmox/{id}/backups/restore", "Restore a Proxmox backup", "ProxmoxRestoreInput", "Job", "admin", 202, "As a new guest (targetVmid, or 0 for the next free ID) on storage, or with overwrite over the original guest, which must be stopped. start starts it afterwards."},
	{"GET", "/api/proxmox/{id}/update-plans", "List guest update plans", "", "ProxmoxUpdatePlan[]", "admin", 200, "The cluster's 50 latest plans with their runs and recovery reports."},
	{"POST", "/api/proxmox/{id}/update-plans", "Plan a guest update", "ProxmoxUpdatePlanInput", "ProxmoxUpdatePlan", "admin", 200, "A discovered guest (not a template). method guest-agent (virtual machines; reads the system through the QEMU guest agent) or agent (environmentId of the WeManageIt agent in the guest; needed for LXC). reboot never, if-required (default) or always; healthUrl optional http(s); rollback defaults to true. commands lists the steps; the plan waits for approval."},
	{"POST", "/api/proxmox-update-plans/{id}/decision", "Approve or reject a guest update plan", "ProxmoxUpdateDecision", "ProxmoxApproval", "admin", 200, "403 when a second approver is required and you made the plan; 409 once decided."},
	{"POST", "/api/proxmox-update-plans/{id}/run", "Update a guest", "ProxmoxUpdateRunInput", "Job", "admin", 202, "Needs the plan's digest and approval; 409 outside required maintenance windows without override (a reason) or while the guest is updating. Takes a Proxmox snapshot, upgrades, restarts when the plan says, checks health within the health window and, on failure with rollback on, rolls back to the snapshot; the run's report records each step."},
	{"GET", "/api/proxmox-updates/settings", "Read guest update rules", "", "ProxmoxUpdateSettings", "admin", 200, ""},
	{"PUT", "/api/proxmox-updates/settings", "Save guest update rules", "ProxmoxUpdateSettings", "ProxmoxUpdateSettings", "admin", 200, "Current version required. secondApprover; windows as in remediation policies; requireWindow needs one; healthSeconds 10–3600; rebootMinutes 2–60."},
	{"POST", "/api/environments/{id}/host/updates/check", "Check pending package updates", "", "HostUpdateCheck", "admin", 200, "Lists the server's pending package updates with its package manager (apt, dnf, apk or zypper, recognized from /etc/os-release) from its cached package lists, read-only, with when they were refreshed (metadataAt), security updates, restart needs and the command's output as evidence; keeps the result. Needs host management on and the agent's -host-root."},
	{"GET", "/api/environments/{id}/host/updates", "Read the last package update check", "", "HostUpdateCheck", "admin", 200, "404 before the first check."},
	{"GET", "/api/environments/{id}/host/update-plans", "List package update plans", "", "HostPackagePlan[]", "admin", 200, "The server's 10 latest reviewed plans, newest first, with their runs and evidence. stale marks plans a newer check replaced."},
	{"POST", "/api/environments/{id}/host/update-plans", "Review a package update plan", "HostPackagePlanInput", "HostPackagePlan", "admin", 200, "From the latest check: packages it lists as pending (empty: all), reboot never, if-required (default) or always, and an optional Procedure that verifies the server afterwards. Returns the exact commands and the digest a run needs. 409 without a successful check."},
	{"POST", "/api/host-update-plans/{id}/run", "Run a package update plan", "HostPackageRunInput", "Job", "admin", 202, "digest of the reviewed plan required. when now (202 Job; 409 outside required maintenance windows unless override gives a reason) or window (200 with the scheduled run, started when the next window opens). 409 when the plan is stale or another run of the server is scheduled or running. The run passes the backup gate, upgrades through the agent (-os-updates), restarts when the plan says and waits for a new boot time, checks again and runs the Procedure; it succeeds only when the packages are no longer pending and the Procedure succeeded."},
	{"POST", "/api/host-update-runs/{id}/cancel", "Cancel a scheduled package update", "", "OK", "admin", 200, "409 unless scheduled."},
	{"GET", "/api/host-updates/settings", "Read package update settings", "", "HostPackageSettings", "admin", 200, "Maintenance windows, whether runs require them, minutes allowed for a restart, and whether a window is open (nextWindow is when the next starts)."},
	{"PUT", "/api/host-updates/settings", "Save package update settings", "HostPackageSettingsInput", "HostPackageSettings", "admin", 200, "Current version required. windows as in remediation policies (at most 32); requireWindow needs one; rebootMinutes 2–120."},
	{"GET", "/api/environments/{id}/host/status", "Read host uptime and restart needs", "", "HostStatus", "admin", 200, "Uptime, boot time, running kernel and whether a restart is needed (the distribution's flag with the packages that asked, or a kernel installed after the running one). Needs host management on and the agent's -host-root."},
	{"GET", "/api/environments/{id}/host/disks", "List physical disks", "", "Disk[]", "admin", 200, "Requires enabled host management. Loop, RAM, device-mapper and software RAID devices are excluded."},
	{"GET", "/api/environments/{id}/host/files", "Browse a host directory", "", "HostListing", "admin", 200, "Requires enabled host management. Read-only; at most 5000 entries."},
	{"GET", "/api/environments/{id}/host/files/content", "Download a host file", "", "HostFile", "admin", 200, "Requires enabled host management. Regular files up to 8 MiB; content is base64. Audited."},
	{"GET", "/api/monitoring", "Read server monitoring status", "", "MonitoredServer[]", "user", 200, "Latest CPU, memory and disk sample, thresholds, active alerts and collection status per environment. Only agent-managed servers report metrics."},
	{"GET", "/api/monitoring/history", "Read historical server metrics", "", "MetricHistory", "user", 200, "Query range: 1h, 6h, 24h (default), 7d or 30d; environment limits it to one server. Percentages are averaged per bucket of about 300 per range."},
	{"GET", "/api/monitoring/alerts", "List threshold alerts", "", "MonitoringAlert[]", "user", 200, "Active alerts first, then the latest resolved alerts; at most 200."},
	{"GET", "/api/monitoring/settings", "Read monitoring settings", "", "MonitoringSettings", "user", 200, ""},
	{"PUT", "/api/monitoring/settings", "Save monitoring settings", "MonitoringSettings", "MonitoringSettings", "admin", 200, "intervalSeconds 15–3600; retentionDays 1–365. Older samples and resolved alerts are pruned hourly."},
	{"PUT", "/api/monitoring/{id}/thresholds", "Save server alert thresholds", "Thresholds", "Thresholds", "admin", 200, "Percentages 1–100; each warning must be below its critical level."},
	{"GET", "/api/agents", "List managed servers", "", "Agent[]", "user", 200, ""},
	{"PUT", "/api/agents/{id}", "Update server name and tags", "AgentInput", "OK", "admin", 200, ""},
	{"POST", "/api/agents/{id}/revoke", "Revoke a server identity", "", "OK", "admin", 200, "Permanent; active requests are canceled."},
	{"POST", "/api/agents/{id}/wake", "Wake an asynchronous server", "", "AgentWake", "operator", 200, "Asks an asynchronous (Edge Async) server to stay connected after its next check-in; next is when that check-in is expected. Executions wake servers automatically."},
	{"GET", "/api/agent-keys", "List onboarding-key metadata", "", "AgentKey[]", "admin", 200, "Never returns stored key material."},
	{"POST", "/api/agent-keys", "Create an onboarding key", "AgentKeyInput", "NewKey", "admin", 201, "days 1–365; maxUses=0 means unlimited. Key is returned once."},
	{"DELETE", "/api/agent-keys/{id}", "Revoke an onboarding key", "", "OK", "admin", 200, "Enrolled servers remain enrolled."},
	{"GET", "/api/stacks", "List saved Compose stacks", "", "Stack[]", "admin", 200, "Definitions and saved environment may contain secrets."},
	{"POST", "/api/stacks", "Create or import a stack", "StackInput", "IDVersion", "admin", 200, "import=true requires an existing project with the exact name. Saving does not deploy."},
	{"PUT", "/api/stacks/{id}", "Update a Compose stack", "StackInput", "IDVersion", "admin", 200, "Include current version when supplying configuration. Name/environment are immutable."},
	{"DELETE", "/api/stacks/{id}", "Forget a Compose stack", "", "OK", "admin", 200, "Preserves running workloads and volumes."},
	{"POST", "/api/stacks/{id}/{action}", "Queue a Compose action", "StackRun", "Job", "admin", 202, "Body is optional for older callers. services selects individual services for deploy/start/stop. down is always whole-project and preserves volumes."},
	{"GET", "/api/stacks/{id}/services", "Read stack services and health", "", "StackServices", "admin", 200, "Observed containers only; ignored services do not affect aggregate health."},
	{"GET", "/api/stacks/{id}/source", "Read where a stack's definition comes from", "", "StackSource", "admin", 200, "mode is editor (edited in WeManageIt) or host (files on the server). owner names the Resource Sync or Git repository deployment that manages the Compose project, with its repository, branch and path, whether a Git-only automation locks manual saves, and for syncs the last applied commit and whether the saved definition has drifted from what the sync applied."},
	{"GET", "/api/stacks/{id}/logs", "Read Compose service logs", "", "Logs", "user", 200, "Merges the logs of the stack's containers, or of one service, in time order like docker compose logs; each line starts with the container name and the newest tail lines are kept. Takes the container log query parameters; readable by the role chosen in Settings."},
	{"GET", "/api/environments/{id}/compose-projects", "Discover Compose projects", "", "ComposeProject[]", "admin", 200, "Uses engine Compose labels; excludes one-off containers."},
	{"GET", "/api/shared-values", "List shared configuration values", "", "StackValue[]", "admin", 200, "Secret values are never returned."},
	{"PUT", "/api/shared-values/{name}", "Save shared configuration value", "StackValueInput", "Version", "admin", 200, "Versioned create/update. Omit value to retain an existing secret."},
	{"DELETE", "/api/shared-values/{name}", "Delete shared configuration value", "Version", "OK", "admin", 200, "Future deployments referencing a deleted value fail."},
	{"GET", "/api/stack-values", "List shared stack values", "", "StackValue[]", "admin", 200, "Secret values are never returned."},
	{"PUT", "/api/stack-values/{name}", "Create or update a shared value", "StackValueInput", "Version", "admin", 200, "version=0 creates; updates require current version. Omit value to retain it; converting secret to plain requires a new value."},
	{"DELETE", "/api/stack-values/{name}", "Delete a shared value", "Version", "OK", "admin", 200, "Accepted jobs retain resolved values; future submissions with unresolved bindings fail."},
	{"GET", "/api/git/accounts", "List Git accounts", "", "GitAccount[]", "admin", 200, "Credentials are omitted."},
	{"POST", "/api/git/accounts", "Create a Git account", "GitAccountInput", "ID", "admin", 200, "HTTPS server address; optional token and custom CA."},
	{"PUT", "/api/git/accounts/{id}", "Update a Git account", "GitAccountInput", "ID", "admin", 200, "Omit token/ca to retain; empty string clears."},
	{"DELETE", "/api/git/accounts/{id}", "Delete a Git account", "", "OK", "admin", 200, "Referenced accounts cannot be deleted."},
	{"GET", "/api/git/repositories", "List Git repositories", "", "Repository[]", "admin", 200, ""},
	{"POST", "/api/git/repositories", "Create a Git repository", "Repository", "ID", "admin", 200, "repositoryFiles deploys with the commit's files in a project directory on the server, so relative bind mounts, env_file, configs, includes and build contexts resolve; it needs a server whose agent runs with -projects, or Core's local engine."},
	{"GET", "/api/aci/connections", "List Azure connections", "", "AzureConnection[]", "user", 200, "Service principals for Azure Container Instances. Client secrets are never returned; hasSecret says one is saved."},
	{"POST", "/api/aci/connections", "Create an Azure connection", "AzureConnection", "IDVersion", "admin", 200, "tenantId, clientId and subscriptionId (GUIDs), clientSecret (stored encrypted), and the default resourceGroup and location for new container groups. The service principal needs Contributor (or a custom role with Microsoft.ContainerInstance/*) on the resource groups used. Audited."},
	{"PUT", "/api/aci/connections/{id}", "Update an Azure connection", "AzureConnection", "IDVersion", "admin", 200, "Current version required. An empty clientSecret keeps the saved one."},
	{"DELETE", "/api/aci/connections/{id}", "Delete an Azure connection", "", "OK", "admin", 200, "Container groups in Azure are left alone."},
	{"POST", "/api/aci/connections/{id}/check", "Check an Azure connection", "", "BuilderCheck", "admin", 200, "Signs in and lists container groups; ok is false with Azure's error otherwise."},
	{"GET", "/api/aci/connections/{id}/groups", "List container groups", "", "AzureGroup[]", "user", 200, "Every container group in the subscription, with state, address, ports and containers (image, CPU, memory, state, restarts)."},
	{"POST", "/api/aci/connections/{id}/groups", "Create a container group", "AzureGroupInput", "AzureGroup", "admin", 201, "name, resourceGroup and location (the connection's defaults when empty), restartPolicy (Always, OnFailure or Never), containers (name, image, cpu 0.1–4, memoryGb 0.1–16, ports, env, secrets as secure variables, command), public with an optional dnsLabel, and registry credentials. Tagged managed-by=wemanageit. 409 when the group exists; it is never replaced. Audited."},
	{"GET", "/api/aci/connections/{id}/groups/{rg}/{name}", "Read a container group", "", "AzureGroup", "user", 200, "With its events."},
	{"DELETE", "/api/aci/connections/{id}/groups/{rg}/{name}", "Delete a container group", "", "OK", "admin", 200, "Audited."},
	{"POST", "/api/aci/connections/{id}/groups/{rg}/{name}/{action}", "Start, stop or restart a container group", "", "OK", "operator", 202, "start, stop or restart. Azure applies it asynchronously; read the group for its state. Audited."},
	{"GET", "/api/aci/connections/{id}/groups/{rg}/{name}/containers/{container}/logs", "Read a container group's logs", "", "AzureLogs", "user", 200, "tail lines (1–10000, default 200). Limited to the roles allowed to read logs in Settings."},
	{"PUT", "/api/git/repositories/{id}", "Update a Git repository", "Repository", "ID", "admin", 200, "Current version required. Saving clears its previous snapshot."},
	{"DELETE", "/api/git/repositories/{id}", "Delete a Git repository", "", "OK", "admin", 200, ""},
	{"GET", "/api/git/repositories/{id}/snapshot", "Read a fetched Compose snapshot", "", "GitSnapshot", "admin", 200, "May contain secrets."},
	{"POST", "/api/git/repositories/{id}/webhook-secret", "Rotate a Git webhook secret", "", "Secret", "admin", 200, "Returned once; invalidates the previous secret."},
	{"POST", "/api/git/repositories/{id}/{action}", "Queue Git sync or deployment", "", "Job", "admin", 202, "Resolves the current repository into an immutable accepted snapshot; no automatic retries."},
	{"GET", "/api/checkouts", "List checkouts", "", "Checkout[]", "admin", 200, "Git repositories checked out on agent-managed servers, with their scripts, variables (secrets included), last commit and sync time."},
	{"POST", "/api/checkouts", "Create a checkout", "CheckoutInput", "IDVersion", "admin", 200, "name is the directory under the agent's -checkouts directory. environmentId must be a server running the agent; or set builderId to run on a Builder whose servers all run the agent. Scripts up to 64 KiB; up to 64 variables (not WMI_*). Saving does not clone."},
	{"PUT", "/api/checkouts/{id}", "Update a checkout", "CheckoutInput", "IDVersion", "admin", 200, "Current version required. Changing the name or server leaves the old copy in place and clones afresh on the next pull."},
	{"DELETE", "/api/checkouts/{id}", "Delete a checkout", "", "OK", "admin", 200, "Files stay on the server; queue remove first to delete them."},
	{"GET", "/api/websites/sites", "List websites", "", "WebsiteSite[]", "user", 200, "Administrators see every site; others see the sites they are members of. role is the caller's: admin, publisher or editor."},
	{"POST", "/api/websites/sites", "Connect a website", "WebsiteSiteInput", "IDVersion", "admin", 200, "repositoryId is a saved Git repository; branch defaults to the repository's. contentDir holds the site's content files (default src/content); assetDirs its images (default public). environmentId, container (a container or Compose service) and image (the repository CI pushes, tagged by commit, without a tag) describe where the site runs. Connecting changes nothing in the repository or the running site."},
	{"GET", "/api/websites/sites/{id}", "Read a website", "", "WebsiteSite", "user", 200, "Members and administrators; others receive 404."},
	{"PUT", "/api/websites/sites/{id}", "Update a website", "WebsiteSiteInput", "IDVersion", "admin", 200, "Current version required; 409 when the site changed."},
	{"DELETE", "/api/websites/sites/{id}", "Disconnect a website", "", "OK", "admin", 200, "Removes the site and its members from WeManageIt. The repository and the running container are left as they are."},
	{"GET", "/api/websites/sites/{id}/members", "List website members", "", "WebsiteMember[]", "user", 200, "Members and administrators. Editors edit content and assets and request review; publishers also approve and publish. Administrators hold every permission on every site."},
	{"GET", "/api/websites/sites/{id}/content", "Read website content", "", "WebsiteContent", "user", 200, "Members and administrators. Reads every JSON file in the site's content directory at the head of its branch, with the commit read and an editor schema inferred from each file (text, longtext, number, boolean, url, image, enum, object, list or json) in document order. wmi.content.json in the content directory can set labels, types, enum options, help, record titles and read-only fields by pointer pattern, where * matches any list item. id and slug fields are read-only unless the schema sets readOnly false. source is the exact text. Files that are not valid JSON carry error. 502 when the repository cannot be read."},
	{"GET", "/api/websites/sites/{id}/draft", "Read the website draft", "", "WebsiteDraft", "user", 200, "Members and administrators. The site's one shared draft: its base commit, the branch head now, the operations in order, the changed files with the draft applied (source is their exact text) and each change with the value it replaces. version 0 means there is no draft. 502 when the repository cannot be read."},
	{"PUT", "/api/websites/sites/{id}/draft", "Save the website draft", "WebsiteDraftInput", "WebsiteDraft", "user", 200, "Editors, publishers and administrators. Replaces the operations; version is the draft's current version (0 to start one) and baseCommit the commit they apply to. Each operation is set (replace a value or add an object member), insert (add a list item at an index or - to append) or remove, on a content file by JSON pointer, with an optional base: the value the editor saw (filled from the base commit when missing). Only the changed values' bytes are rewritten. At most 1000 operations. 400 for operations that do not apply; 409 when someone else saved first. Saving withdraws a review request or approval."},
	{"DELETE", "/api/websites/sites/{id}/draft", "Discard the website draft", "", "OK", "user", 200, "Editors, publishers and administrators. Nothing was published, so nothing else changes."},
	{"POST", "/api/websites/sites/{id}/draft/rebase", "Move the draft to the branch head", "WebsiteRebaseInput", "WebsiteDraft", "user", 200, "Reapplies the draft's operations to the current head of the site's branch. 409 when a changed value was also changed upstream, naming the change to discard or redo, or when someone else saved the draft first."},
	{"POST", "/api/websites/sites/{id}/draft/review", "Review the website draft", "WebsiteReviewInput", "WebsiteDraft", "user", 200, "action request (members, with an optional note), approve or reject (publishers and administrators; reject needs a note saying what to change) or withdraw. version is the draft version reviewed; 409 when the draft changed since, when nobody asked for a review, or when it is already waiting, approved or being published. Editing the draft afterwards withdraws a request or approval."},
	{"POST", "/api/websites/sites/{id}/publish", "Publish the website draft", "WebsitePublishInput", "WebsitePublished", "user", 202, "Publishers and administrators. Starts publishing in the background: the draft at version is applied to the current head of the site's branch and the changed content files are committed as one commit with message, authored by the caller; follow it on the release. A draft nobody approved is published as approved by the caller. The commit is refused, never forced, when an edited value changed upstream; the release then records the failure and the draft can be edited again. The draft cannot be edited while publishing; it is removed once committed. Returns the release ID. A publish interrupted by a restart fails with a note to check the branch history."},
	{"GET", "/api/websites/sites/{id}/releases", "List website releases", "", "WebsiteRelease[]", "user", 200, "Members and administrators. The 100 latest releases, newest first: state, commit, message, author, approver, the changes published, any error and the log of what publishing and deploying did. States: publishing, committed (no deployment target), waiting (for CI's image tagged with the commit: its 8- or 7-character short SHA or the full SHA), deploying, live (image and digest running, since deployedAt), replaced (by a later live release) and failed."},
	{"POST", "/api/websites/sites/{id}/releases/{release}/deploy", "Deploy a website release", "", "WebsitePublished", "user", 202, "Publishers and administrators. Deploys a committed release again: to retry a failed deployment or to go back to an earlier release. Waits up to 45 minutes for the image tagged with the release's commit, replaces the site's container with its configuration and that image (the previous one is kept until the new one runs), waits up to 90 seconds for it to run and pass its health check, and otherwise goes back to the image that ran before. 409 without a server, container and image, or while another release of the site is publishing or deploying."},
	{"GET", "/api/websites/sites/{id}/assets", "List website images", "", "WebsiteAssets", "user", 200, "Members and administrators. Images (PNG, JPEG, GIF, WebP, AVIF, ICO, SVG) in the site's asset directories at the head of its branch, with their size, the URL the site serves them at (the asset directory is not part of it: public/images/a.png is /images/a.png), whether the draft replaces or adds them, and the content values that name them."},
	{"GET", "/api/websites/sites/{id}/assets/file", "Read a website image", "", "WebsiteImageFile", "user", 200, "Members and administrators. path is the image's repository path; draft=1 serves the draft's replacement when there is one. Images are served inert (a sandboxing Content-Security-Policy and nosniff), so an SVG opened directly runs nothing."},
	{"PUT", "/api/websites/sites/{id}/assets/file", "Add or replace a website image", "WebsiteImage", "WebsiteDraft", "user", 200, "Editors, publishers and administrators. The body is the image, up to 8 MiB, at path in one of the site's asset directories; its bytes must match its extension. The image joins the draft (starting one at the branch head when needed) and is committed when the draft is published, refused when the file changed on the branch since. At most 50 images per draft. Withdraws a review request or approval."},
	{"DELETE", "/api/websites/sites/{id}/assets/file", "Keep a website image as it is", "", "WebsiteDraft", "user", 200, "Editors, publishers and administrators. Removes path's replacement from the draft. 404 when the draft does not change it."},
	{"GET", "/api/websites/sites/{id}/report", "Read the website onboarding report", "", "WebsiteReport", "user", 200, "Members and administrators. Describes the head of the site's branch: framework, build command and package manager, Dockerfile base images, CI and whether it tags images with the commit, content files, schema, images and the deployment target, with findings (warn or info) such as images not tagged by commit, missing content files, placeholder text, overrides in use, duplicate record IDs and images that do not exist; content findings carry file and pointer. Stored per commit; refresh=1 rebuilds it."},
	{"GET", "/api/websites/sites/{id}/code", "List website repository files", "", "WebsiteCodeTree", "admin", 200, "Administrators. Every file of the site's repository at the head of its branch (at most 5000) except the images in its asset directories, which are managed as assets, with its size and whether the draft changes it."},
	{"GET", "/api/websites/sites/{id}/code/file", "Read a website repository file", "", "WebsiteCodeSource", "admin", 200, "Administrators. path is a repository file; live is its text at the branch head and draft the draft's text when the draft changes it. content marks files in the content directory. 415 for binary files."},
	{"PUT", "/api/websites/sites/{id}/code/file", "Change a website repository file", "WebsiteCodeInput", "WebsiteDraft", "admin", 200, "Administrators. content is the file's new text, up to 1 MiB; a new path adds a file. The change joins the draft and is committed when it is published, refused when the file changed on the branch since. Saving the original text removes the change. A content file changed in Content's forms cannot also be changed here (409), and images are replaced in Assets. Withdraws a review request or approval."},
	{"DELETE", "/api/websites/sites/{id}/code/file", "Discard a website file change", "", "WebsiteDraft", "admin", 200, "Administrators. Removes path's change from the draft. 404 when the draft does not change it."},
	{"GET", "/api/websites/sites/{id}/extractions", "List content extraction proposals", "", "WebsiteExtraction[]", "admin", 200, "Administrators. The 20 latest proposals, newest first. state is running, ready, failed or applied. files are the proposed files with their complete new text, the reason for each and whether it is new; sent lists the files Claude read, omitted those left out to stay within the request's size, and rejected the proposed files that were not kept and why."},
	{"POST", "/api/websites/sites/{id}/extractions", "Propose content files with AI", "", "WebsiteExtractionStarted", "admin", 202, "Administrators. Starts a proposal in the background: the site's source files at the head of its branch (pages and components first, at most 120 files and 700 KiB; images, dependencies and build output are never sent) go to the Claude API with instructions to move hardcoded text, prices, links and image references into JSON files in the content directory without changing what the site shows, keeping discrepancies as fields ending in Override. Only files that were sent can change and new files are only created in the content directory; package.json never changes. Nothing changes until the proposal is added to the draft. 400 when extraction is off or has no API key; 409 while a proposal for the site is being written. A proposal interrupted by a restart fails."},
	{"POST", "/api/websites/sites/{id}/extractions/{extraction}/apply", "Add a proposal to the website draft", "", "WebsiteDraft", "admin", 200, "Administrators. Adds a ready proposal's files to the draft as code changes, to be reviewed and published like any other change. The draft must start from the commit the proposal read (409 otherwise: publish or discard the draft, or propose again), and content files the draft changes in Content's forms cannot be replaced (409). A proposal is added once."},
	{"GET", "/api/websites/settings", "Read Websites settings", "", "WebsiteAISettings", "admin", 200, "Content extraction through the Claude API: whether it is on, the model, the API address and whether an API key is set. The key is never returned."},
	{"PUT", "/api/websites/settings", "Update Websites settings", "WebsiteAISettings", "WebsiteAISettings", "admin", 200, "enabled, model (default claude-opus-5-5) and baseUrl (default https://api.anthropic.com, http or https). apiKey sets the key, which is stored encrypted and never returned; clearKey removes it; hasKey is ignored."},
	{"PUT", "/api/websites/sites/{id}/members", "Replace website members", "WebsiteMembersInput", "OK", "admin", 200, "members is the full list of userId and role (editor or publisher); username is ignored."},
	{"POST", "/api/checkouts/{id}/{action}", "Queue a checkout operation", "CheckoutRun", "Job", "admin", 202, "pull fetches the repository's branch or pinned commit in Core, sends it to the server and runs the on-clone script the first time or the on-pull script after. run runs command (or the saved command) in the checkout. remove deletes the checkout from the server. On a Builder, each pull or run takes a server, clones afresh (on-clone script), runs the command for run, then removes the directory; remove is refused. Scripts run as the agent's user."},
	{"GET", "/api/builders", "List Builders", "", "Builder[]", "admin", 200, "Server pools with each server's running work and connection, and AWS Builders with their instances from the last 7 days. The AWS secret access key is never returned; hasSecret says whether one is saved."},
	{"POST", "/api/builders", "Create a Builder", "BuilderInput", "IDVersion", "admin", 200, "kind servers: environmentIds (1–50 Docker servers or engines) and slots (runs per server at once, 1–16); each run takes the least busy online server with a free slot and waits while all are busy. kind aws: aws.region, accessKeyId, secretAccessKey (write-only), imageId (an AMI; Docker is installed on first boot when missing), instanceType, optional subnetId, securityGroupIds, keyName and instanceProfile; spot with optional spotMaxPrice and onDemandFallback; maxInstances (1–50, default 2); coreUrl (https, default the public URL from Settings) and coreCa; agentImage; setup (a root shell script run before the agent, such as docker login); bootMinutes (2–60) and maxMinutes (10–1440, after which an instance shuts itself down). Each run launches one instance with a one-time onboarding key, waits for its agent, and terminates and forgets it afterwards. Audited."},
	{"PUT", "/api/builders/{id}", "Update a Builder", "BuilderInput", "IDVersion", "admin", 200, "Current version required. An empty secretAccessKey keeps the saved one."},
	{"DELETE", "/api/builders/{id}", "Delete a Builder", "", "OK", "admin", 200, "409 while builds or checkouts use it, or its instances are not yet terminated."},
	{"POST", "/api/builders/{id}/check", "Check a Builder", "", "BuilderCheck", "admin", 200, "For AWS, a dry-run launch with the saved settings, which AWS answers without starting anything; for server pools, how many servers can take work."},
	{"GET", "/api/builds", "List image builds", "", "ImageBuild[]", "admin", 200, "Builds with their source, settings, last commit, images and build number. Secret values are never returned; secretNames lists them."},
	{"POST", "/api/builds", "Create an image build", "ImageBuildInput", "IDVersion", "admin", 200, "source git (repositoryId, optional branch and full commit overrides, context and dockerfile in the repository), inline (dockerfileContent) or host (an absolute context on a server running the agent, or on Core with the local socket). builder buildx or docker. Set environmentId, or builderId to build on a Builder (Git or inline sources, with push). tags may use {number}, {commit}, {branch} and {date}. push uses matching registry credentials. Saving does not build."},
	{"PUT", "/api/builds/{id}", "Update an image build", "ImageBuildInput", "IDVersion", "admin", 200, "Current version required. An empty secret value keeps the saved one; omit a secret to remove it."},
	{"DELETE", "/api/builds/{id}", "Delete an image build", "", "OK", "admin", 200, "Built images are left alone."},
	{"POST", "/api/builds/{id}/run", "Queue an image build", "", "Job", "admin", 202, "409 while the build is running. Cancel a running build by cancelling its execution. Builds on agent-managed servers need the agent started with -builds."},
	{"GET", "/api/actions", "List Actions", "", "ActionSummary[]", "admin", 200, "Scripts are omitted; includes each Action's latest run. workspace filters by workspace ID."},
	{"GET", "/api/actions/isolation", "Read script isolation", "", "ScriptIsolation", "admin", 200, "The sandbox Actions get when they choose none, whether every run must be sandboxed, and process: whether Core can run process sandboxes (available, or why not)."},
	{"PUT", "/api/actions/isolation", "Set script isolation", "ScriptIsolation", "ScriptIsolation", "admin", 200, "default is a sandbox profile: mode process (bubblewrap namespaces around Deno on Core or a native run on a Linux worker, with Deno's permissions) or container (a container with no capabilities, no privilege escalation and the limits below, on a Docker server; Deno Actions then run in denoland/deno); network full, none or allowlist (hosts; Deno only); readPaths and writePaths on the host; memoryMb, cpus, pids; and for containers readOnlyRoot, runtime (such as runsc) and user. An Action's own settings.sandbox replaces the default. required refuses runs without a sandbox. SQL and SSH Actions are never sandboxed. Workers that predate sandboxes refuse sandboxed runs."},
	{"GET", "/api/actions/runtime", "Read the Actions runtime", "", "ActionRuntime", "admin", 200, "TypeScript declarations for the authenticated wmi client and the Deno version on Core (empty when unavailable)."},
	{"GET", "/api/actions/languages", "Read the supported-language matrix", "", "ActionLanguage[]", "admin", 200, "For each runtime: where it runs, the pinned image or Deno version, whether anything can run it now (Deno on Core, a Docker server, or a live worker with the interpreter), input inference, the package ecosystem, shared modules, durable workflows, live workers reporting the interpreter, and the automated tests behind it. Conditional evidence runs only where the interpreter is configured for the test suite."},
	{"POST", "/api/actions", "Create an Action", "ActionInput", "Action", "admin", 200, "TypeScript run with Deno. Script up to 256 KiB; default arguments up to 16 KiB. workspaceId places it (the default workspace when empty); names are unique per workspace."},
	{"GET", "/api/actions/{id}", "Read an Action", "", "Action", "admin", 200, "Scripts are encrypted at rest and may contain secrets."},
	{"PUT", "/api/actions/{id}", "Update an Action", "ActionInput", "Action", "admin", 200, "Current version required. The runtime cannot change (409); create a copy in another language."},
	{"DELETE", "/api/actions/{id}", "Delete an Action", "Version", "OK", "admin", 200, "Current version required. Moves it to its workspace's trash; run history remains in Executions."},
	{"POST", "/api/actions/{id}/run", "Run an Action", "ActionRun", "Job", "admin", 202, "Current version required. Supplied arguments override defaults and are checked against the inputs schema (400 lists what is wrong); secret inputs name Shared configuration values, resolved when the run starts. The script is snapshotted; one run per Action at a time. Cancel with POST /api/jobs/{id}/cancel."},
	{"GET", "/api/actions/{id}/runs", "List Action runs", "", "ActionRunSummary[]", "admin", 200, "Latest 50 runs, with whether each was a test run of the draft, the deployed version it used and whether it has a result; read output through GET /api/jobs/{id}."},
	{"GET", "/api/actions/{id}/runs/{job}/result", "Read an Action run's result", "", "ActionRunResult", "admin", 200, "What the script's main function returned, or wrote to WMI_RESULT, as JSON (up to 1 MiB); SQL returns its last result as {\"table-row\": [[columns], rows...]}. result is null when there is none."},
	{"POST", "/api/actions/infer", "Read an Action's inputs from its script", "ActionInfer", "ActionInferred", "admin", 200, "Reads main's parameters (TypeScript, Python, PHP, Ruby), a PowerShell param() block, Nushell def main, Bash \"${1:-default}\" variables or SQL -- $1 name (type) = default comments, and merges them into schema, keeping titles, descriptions, formats, pickers, defaults and required set by hand."},
	{"POST", "/api/actions/import/windmill", "Read Windmill scripts for importing", "ActionWindmillImportInput", "ActionWindmillImport", "admin", 200, "files are the contents of a wmill sync pull folder (paths relative to it) or single scripts. Each script's code is paired with its .script.yaml, its language mapped to a runtime and its schema to inputs; warnings list what to change, such as Windmill client calls. Nothing is saved: create each script with POST /api/actions. Flows, resources, variables and other files are listed as skipped with the reason."},
	{"PUT", "/api/actions/{id}/draft", "Save the draft", "ActionInput", "Action", "admin", 200, "The shared draft; runs keep using the deployed version. version is the deployed version the draft starts from."},
	{"DELETE", "/api/actions/{id}/draft", "Discard the draft", "", "OK", "admin", 200, ""},
	{"POST", "/api/actions/{id}/deploy", "Deploy the draft", "ActionDeploy", "Action", "admin", 200, "Makes the draft the next version with a message and keeps it in the history. 409 when the deployed version is not version or not the one the draft started from."},
	{"POST", "/api/actions/{id}/test", "Test the draft", "ActionRun", "Job", "admin", 202, "Runs the draft (or the deployed version when there is no draft) as a test run, with arguments checked against its inputs."},
	{"GET", "/api/actions/{id}/versions", "List deployed versions", "", "ActionVersion[]", "admin", 200, "Newest first, with messages; scripts are omitted."},
	{"GET", "/api/actions/{id}/versions/{version}", "Read a deployed version", "", "ActionVersion", "admin", 200, "With its script, arguments and inputs, for comparison."},
	{"POST", "/api/actions/{id}/call", "Run an Action and wait for its result", "ActionCall", "ActionCallResult", "admin", 200, "Runs the deployed version and waits up to timeoutSeconds (default 60, at most 300). 200 with the result and output when it finished; 202 with the job while it still runs. For a durable workflow it waits for the whole run and returns workflowRunId."},
	{"GET", "/api/apps", "List apps", "", "App[]", "admin", 200, "Full-code apps, without their files; workspace filters."},
	{"POST", "/api/apps", "Create an app", "AppInput", "App", "admin", 200, "framework react, svelte or vanilla; path is where it is served (/apps/<path>), unique. Without files, it starts from the framework's template."},
	{"GET", "/api/apps/settings", "Read app settings", "", "AppSettings", "admin", 200, ""},
	{"PUT", "/api/apps/settings", "Save app settings", "AppSettings", "AppSettings", "admin", 200, "anonymous lets apps with access anonymous be used without signing in."},
	{"GET", "/api/apps/templates", "Read app templates", "", "AppTemplates", "admin", 200, "The starting files of each framework."},
	{"POST", "/api/apps/types", "Generate an app's types", "AppTypesInput", "AppTypes", "admin", 200, "wmi.d.ts for source files and table names: the wmi module's backend functions, typed from each backend's main, and its tables."},
	{"GET", "/api/apps/{id}", "Read an app", "", "App", "admin", 200, "With its files, backends (and their inputs) and deployed build."},
	{"PUT", "/api/apps/{id}", "Update an app", "AppInput", "App", "admin", 200, "Current version required. Without files, the files stay. access members or anonymous; runAs publisher (whoever deployed it) or viewer (administrators only); tables are what the app may select, insert, update and delete, through connections in shared secrets."},
	{"DELETE", "/api/apps/{id}", "Delete an app", "Version", "OK", "admin", 200, "Current version required. Moves it to its workspace's trash."},
	{"POST", "/api/apps/{id}/deploy", "Deploy an app", "Version", "Job", "admin", 202, "Builds the saved version (installing its npm packages, compiling Svelte, bundling with esbuild and snapshotting its backends); once it succeeds, /apps/<path> serves it and its backends run as you. The build ID is in X-WMI-Build."},
	{"POST", "/api/apps/{id}/preview", "Preview an app", "AppPreview", "Job", "admin", 202, "Builds the given files (or the saved ones) without deploying; administrators open /apps/<path>?preview=<build>. The build ID is in X-WMI-Build."},
	{"GET", "/api/apps/{id}/builds", "List an app's builds", "", "AppBuild[]", "admin", 200, "The latest 30, deployed and previews."},
	{"POST", "/api/apps/{id}/backends/{name}/test", "Run a backend from source", "AppBackendTest", "AppCallResult", "admin", 200, "Runs a backend's local source as you, for wmi apps dev. 400 for bad inputs, 500 with error when it fails."},
	{"GET", "/api/approvals", "List approvals", "", "Approval[]", "user", 200, "Approvals in your workspaces that durable workflows and Flows wait for, newest first: waiting ones, or all recent ones with state=all. workspace and run (a workflow run, or a Flow run's first execution) filter. canRespond and why say whether you may answer."},
	{"GET", "/api/approvals/{id}", "Read an approval", "", "Approval", "user", 200, "With its links: the approval page, and the resume and cancel endpoints (POST /hooks/approvals/{kind}/{run}/{key}/resume or /cancel with the token, a JSON body as the response)."},
	{"POST", "/api/approvals/{id}/approve", "Approve", "ApproveInput", "Approval", "user", 200, "payload is checked against the approval's form and passed to the run. 403 when you may not respond (not a member, the run's starter when self-approval is off, or outside its groups); 409 when already answered or expired."},
	{"POST", "/api/approvals/{id}/reject", "Reject", "RejectInput", "Approval", "user", 200, "The waiting call or step fails with the message; a workflow can catch it."},
	{"GET", "/api/workspaces/{id}/groups", "List groups", "", "WorkspaceGroup[]", "user", 200, "Members and administrators."},
	{"POST", "/api/workspaces/{id}/groups", "Create a group", "WorkspaceGroupInput", "WorkspaceGroup", "user", 200, "Workspace administrators and administrators. members are member user IDs. Approvals can be limited to a group's members."},
	{"PUT", "/api/workspaces/{id}/groups/{group}", "Update a group", "WorkspaceGroupInput", "WorkspaceGroup", "user", 200, "Current version required."},
	{"DELETE", "/api/workspaces/{id}/groups/{group}", "Delete a group", "Version", "OK", "user", 200, "Current version required."},
	{"POST", "/api/flow-runs/{job}/cancel", "Cancel a flow run", "", "FlowRun", "admin", 200, "A run waiting for an approval stops waiting; a running one's current execution is cancelled. 409 when it already ended."},
	{"GET", "/api/flow-runs/{job}/events", "Stream a flow run", "", "EventStream", "admin", 200, "Server-sent events until the run ends: output (the coordinator's new output), event (WMI_EVENT lines), step (a step record whenever it changes) and result ({state, result, error})."},
	{"GET", "/api/jobs/{id}/events", "Stream an execution", "", "EventStream", "admin", 200, "Server-sent events until it ends: output ({text}), event (structured events a script prints as WMI_EVENT {json}, such as tokens or tool calls) and result ({state, result, error})."},
	{"GET", "/api/schedules/timeline", "Read the schedule timeline", "", "TimelineEntry[]", "admin", 200, "Past occurrences and upcoming ones together, in time order, for hours before and after now (24 by default, at most 168). workspace filters."},
	{"GET", "/api/http-routes", "List HTTP routes", "", "HTTPRoute[]", "admin", 200, "Routes answer under /r on Core's address. workspace filters."},
	{"POST", "/api/http-routes", "Create an HTTP route", "HTTPRouteInput", "HTTPRoute", "admin", 200, "kind run (an Action or Flow, mode async, sync or stream) or static (files). auth none, token (a webhook token scoped to the route or *), signature (HMAC-SHA256 of the body in X-WMI-Signature or X-Hub-Signature-256) or user. Paths take :parameters; a method and path belong to one route. Runs go as the route's owner."},
	{"GET", "/api/http-routes/{id}", "Read an HTTP route", "", "HTTPRoute", "admin", 200, ""},
	{"PUT", "/api/http-routes/{id}", "Update an HTTP route", "HTTPRouteInput", "HTTPRoute", "admin", 200, "Current version required; saving makes you its owner."},
	{"DELETE", "/api/http-routes/{id}", "Delete an HTTP route", "Version", "OK", "admin", 200, "Current version required."},
	{"POST", "/api/http-routes/{id}/secret", "Rotate a route's signing secret", "", "RouteSecret", "admin", 200, "Returned once."},
	{"GET", "/api/http-routes/{id}/files", "List a static route's files", "", "RouteFile[]", "admin", 200, ""},
	{"PUT", "/api/http-routes/{id}/files", "Replace a static route's files", "RouteFileUpload", "RouteFile[]", "admin", 200, "Up to 500 files and 10 MiB, base64 encoded. A folder serves its index.html; files are served sandboxed."},
	{"GET", "/api/webhook-tokens", "List webhook tokens", "", "WebhookToken[]", "admin", 200, "workspace filters. Token values are never returned."},
	{"POST", "/api/webhook-tokens", "Create a webhook token", "WebhookTokenInput", "WebhookToken", "admin", 201, "scopes are route:<id>, action:<id>, flow:<id> or * (every route and endpoint of the workspace). The token is returned once. Send it as Authorization: Bearer or ?token=. Action and Flow endpoints (POST /hooks/actions/{id}, /hooks/flows/{id}, and /wait for the result) run as the token's creator."},
	{"DELETE", "/api/webhook-tokens/{id}", "Revoke a webhook token", "", "OK", "admin", 200, ""},
	{"GET", "/api/actions/{id}/workflow-runs", "List workflow runs", "", "WorkflowRun[]", "admin", 200, "Runs of a durable workflow Action (one whose script imports ./workflow.ts or wmi_workflow), newest first. Starting one (run, test or call) answers with its first replay's job and the run's ID in the X-WMI-Workflow-Run header."},
	{"GET", "/api/workflow-runs/{id}", "Read a workflow run", "", "WorkflowRun", "admin", 200, "Its state (replaying, waiting, succeeded, failed or cancelled), result or error, and every call in order: tasks, Actions, Flows, sleeps and steps, with their execution, result or error. Calls with the same replay ran in parallel."},
	{"POST", "/api/workflow-runs/{id}/cancel", "Cancel a workflow run", "", "WorkflowRun", "admin", 200, "Cancels its replay and running calls; it does not resume. 409 when it already ended."},
	{"POST", "/api/action-dependencies", "Read an Action's dependencies", "ActionDependencyInput", "ActionDependencies", "admin", 200, "What a script needs installed: its requirements block, or the workspace's default set plus the packages its imports name; the shared modules it imports; and the lock, when resolved. resolve queues resolving (jobId) when there is no lock; refresh replaces the lock to pick up newer versions. Container runtimes resolve on settings.environmentId, Deno on Core."},
	{"GET", "/api/action-dependencies/locks/{key}", "Read a dependency lock", "", "ActionLock", "admin", 200, "The lockfiles and pinned packages for a manifest key. 404 until resolved."},
	{"GET", "/api/action-dependencies/settings", "Read dependency settings", "", "ActionDependencySettings", "admin", 200, "Private registries by ecosystem, the cache retention and the S3 cache bucket. Credentials are Shared configuration secret names."},
	{"PUT", "/api/action-dependencies/settings", "Update dependency settings", "ActionDependencySettingsInput", "ActionDependencySettings", "admin", 200, "Registry URLs carry no credentials; credential names a shared secret holding user:password or a token. npm registries need a scope unless exclusive; Cargo and RubyGems registries replace the public one."},
	{"GET", "/api/action-dependency-sets", "List dependency sets", "", "ActionDependencySet[]", "admin", 200, "A workspace's shared requirement lists (?workspace=, the default workspace otherwise)."},
	{"POST", "/api/action-dependency-sets", "Create a dependency set", "ActionDependencySetInput", "ActionDependencySet", "admin", 200, "content holds one requirement per line in the ecosystem's syntax. A default set applies to every Action of its ecosystem in the workspace without a requirements block; others are named with @name lines. 409 for a duplicate name or a second default."},
	{"PUT", "/api/action-dependency-sets/{id}", "Update a dependency set", "ActionDependencySetInput", "ActionDependencySet", "admin", 200, ""},
	{"DELETE", "/api/action-dependency-sets/{id}", "Delete a dependency set", "", "OK", "admin", 200, ""},
	{"GET", "/api/action-dependencies/caches", "List dependency caches", "", "ActionDependencyCache[]", "admin", 200, "Cache volumes with installed packages, by server; fromS3 marks ones copied from the S3 cache."},
	{"DELETE", "/api/action-dependencies/caches/{environment}/{key}", "Remove a dependency cache", "", "OK", "admin", 200, "Removes the volume from the server; the next run installs again. 409 while a container uses it."},
	{"POST", "/api/action-codebases", "Upload a codebase", "CodebaseArchive", "ActionCodebase", "admin", 200, "The request body is a .tar.gz of files and directories (no links), up to 50 MiB, unpacking to at most 200 MiB and 10,000 files. Set codebase on an Action or draft to the returned hash; runs unpack it next to the script. Unused uploads are removed after a day."},
	{"GET", "/api/action-codebases/{hash}", "Read a codebase", "", "ActionCodebase", "admin", 200, "Its size, top-level names and first 500 files."},
	{"GET", "/api/terminals", "List terminals", "", "TerminalSession[]", "admin", 200, "Open and recently ended sessions from every administrator. Sessions live in Core's memory: they survive browser disconnects but end when Core restarts."},
	{"POST", "/api/terminals", "Open a terminal", "TerminalInput", "TerminalSession", "admin", 201, "target server opens a host shell on an agent-managed server started with -terminal; target container opens an exec session on any engine. Omit shell for the default. At most 32 open terminals, 8 per environment."},
	{"GET", "/api/terminals/settings", "Read terminal settings", "", "TerminalSettings", "admin", 200, ""},
	{"PUT", "/api/terminals/settings", "Save terminal settings", "TerminalSettings", "TerminalSettings", "admin", 200, "Disabling server or container terminals also closes the open ones. idleMinutes 5–10080 applies to sessions nobody is attached to."},
	{"GET", "/api/terminals/{id}", "Read a terminal", "", "TerminalSession", "admin", 200, ""},
	{"DELETE", "/api/terminals/{id}", "Close a terminal", "", "OK", "admin", 200, "Hangs up the shell and disconnects attached viewers."},
	{"GET", "/api/terminals/{id}/attach", "Attach to a terminal", "", "", "admin", 101, "Requires the wmi.terminal.v1 subprotocol. Sends the scrollback, then live output, as binary frames. Send keystrokes as binary frames and {\"type\":\"resize\",\"cols\":n,\"rows\":n} as text. A {\"type\":\"exit\",\"code\":n} text frame reports the end of the session. Closing the connection detaches; several viewers may attach at once."},
	{"POST", "/api/terminals/{id}/execute", "Run a command in a terminal", "TerminalCommand", "TerminalResult", "admin", 200, "Runs one command line in the session's shell (POSIX sh syntax) and returns its output and exit status, waiting up to timeoutSeconds (1–600, default 60). On timeout the command keeps running. One command at a time per terminal."},
	{"GET", "/api/fleets/groups", "List environment groups", "", "FleetGroup[]", "user", 200, "Administrators see every group; others see the groups they were granted access to, without variables or access lists. members are the environments the group holds now: those chosen explicitly plus those whose tags match (any or all of matchTags). Edge groups only hold agent-managed servers. role is the caller's: admin, operator or viewer."},
	{"POST", "/api/fleets/groups", "Create an environment group", "FleetGroupInput", "FleetGroup", "admin", 200, "kind environment or edge; purpose stage, customer, site, business-unit or other. environmentIds and matchTags (matchMode any or all) choose the members. variables are per-group configuration, stored encrypted, substituted into fleet deployments for the group's environments. Tags remain separate from groups."},
	{"PUT", "/api/fleets/groups/{id}", "Update an environment group", "FleetGroupInput", "FleetGroup", "admin", 200, "Current version required; 409 when the group changed."},
	{"DELETE", "/api/fleets/groups/{id}", "Delete an environment group", "", "OK", "admin", 200, "409 while a fleet deployment, policy or Edge job targets it. Environments are unaffected."},
	{"PUT", "/api/fleets/groups/{id}/access", "Set group-wide access", "FleetAccessInput", "OK", "admin", 200, "Replaces who may use every environment in the group: viewer sees its fleet deployments and Edge jobs, operator also deploys them, runs Edge jobs and deploys catalog applications to the group. Platform viewers never operate, whatever the grant."},
	{"POST", "/api/fleets/preview", "Preview group members", "FleetGroupInput", "FleetMember[]", "admin", 200, "The environments a draft group would hold. Changes nothing."},
	{"GET", "/api/fleets/devices/{id}/variables", "Read device variables", "", "FleetVariables", "admin", 200, "An environment's own variables, layered over its groups' in fleet deployments."},
	{"PUT", "/api/fleets/devices/{id}/variables", "Set device variables", "FleetVariables", "OK", "admin", 200, "Replaces the environment's variables (up to 200), stored encrypted."},
	{"GET", "/api/fleets/deployments", "List fleet deployments", "", "FleetDeployment[]", "user", 200, "Administrators see every deployment; others see those on environments they can access, without the definition or variables. targets are the environments deployed to, with their last execution's state."},
	{"POST", "/api/fleets/deployments", "Create a fleet deployment", "FleetDeployment", "FleetDeployment", "admin", 200, "One Compose project on every Docker environment of groupIds plus environmentIds. source inline (compose) or git (repositoryId and file; configDir holds groups/<group>.env and devices/<environment>.env). Variables layer: the deployment's, WMI_ENVIRONMENT, WMI_ENVIRONMENT_ID, WMI_DEPLOYMENT and WMI_GROUPS, each targeted group's variables then its Git file, then the environment's device variables then its Git file. autoReconcile redeploys when the branch moves or a target drifts. Saving does not deploy."},
	{"PUT", "/api/fleets/deployments/{id}", "Update a fleet deployment", "FleetDeployment", "FleetDeployment", "admin", 200, "Current version required."},
	{"DELETE", "/api/fleets/deployments/{id}", "Delete a fleet deployment", "", "OK", "admin", 200, "Forgets the deployment. Saved stacks and running services on its environments are left as they are."},
	{"GET", "/api/fleets/deployments/{id}/plan", "Plan a fleet deployment", "", "FleetPlan", "user", 200, "Administrators, or operators of every targeted environment. Renders the definition for each environment and compares it with the saved stack: create, update (with a diff), unchanged or blocked (a Kubernetes cluster, another fleet deployment of the same project, a substitution error or an enforced governance policy). missing lists variables left for Compose. Changes nothing."},
	{"POST", "/api/fleets/deployments/{id}/deploy", "Deploy a fleet deployment", "FleetDeployInput", "FleetStarted", "user", 202, "Administrators, or operators of every targeted environment. Saves each environment's rendered definition as its Compose stack and queues a deploy there, one execution per environment. environmentIds limits it to some targets; redeploy includes unchanged ones; commit pins a Git commit. Blocked targets are skipped with their reason."},
	{"GET", "/api/fleets/policies", "List governance policies", "", "FleetPolicy[]", "admin", 200, "Each with its last report: findings per environment, fleet deployment drift and problems."},
	{"POST", "/api/fleets/policies", "Create a governance policy", "FleetPolicy", "FleetPolicy", "admin", 200, "Rules for every environment in groupIds: registries (allowed hosts, digests, no latest), docker setup (privileged, host namespaces, bind mounts outside allowed paths, devices, capabilities, sysctls, restart policy, memory limit, labels), kubernetes setup (namespaces, privileged, host namespaces, hostPath, resource limits, non-root, service types, labels) and selfService guardrails for the application catalog. enforce blocks Compose deployments, container pulls and catalog deployments that break it; otherwise it only reports. autoRemediate redeploys drifted fleet deployment targets when checked. Several policies combine, the strictest winning."},
	{"PUT", "/api/fleets/policies/{id}", "Update a governance policy", "FleetPolicy", "FleetPolicy", "admin", 200, "Current version required. Clears the last report."},
	{"DELETE", "/api/fleets/policies/{id}", "Delete a governance policy", "", "OK", "admin", 200, "Nothing deployed changes."},
	{"POST", "/api/fleets/policies/{id}/check", "Check a governance policy", "", "FleetReport", "admin", 200, "Checks the saved stacks of the groups' Docker environments and the workloads and Services of their Kubernetes clusters (outside kube-* namespaces) against the rules, and compares fleet deployments with what is saved on their targets: changed, missing or pending. Policies are also checked every 5 minutes."},
	{"POST", "/api/fleets/policies/{id}/remediate", "Remediate drift", "", "FleetRemediation", "admin", 202, "Deploys the expected definitions again on the groups' environments that drifted from their fleet deployments. Rule findings need a change to the definition and are not remediated."},
	{"POST", "/api/fleets/policies/test", "Test policy rules", "FleetRulesTest", "FleetFinding[]", "admin", 200, "Checks a Compose file (kind compose) or Kubernetes manifest (kind kubernetes) against draft rules. Changes nothing."},
	{"GET", "/api/fleets/edge-jobs", "List Edge jobs", "", "FleetEdgeJob[]", "user", 200, "Administrators see every job; others the jobs on servers they can access. lastRun is the latest run with each server's execution state."},
	{"POST", "/api/fleets/edge-jobs", "Create an Edge job", "FleetEdgeJob", "FleetEdgeJob", "admin", 200, "A shell script (up to 64 KiB) run with sh -c on every Docker server of groupIds plus environmentIds, in a short-lived container of image (default alpine:3.22). hostAccess runs it privileged with the host's PID and network namespaces, chrooted into the host's root filesystem. schedule is an optional five-field cron expression in timezone; enabled pauses it. timeoutSeconds 10–86400."},
	{"PUT", "/api/fleets/edge-jobs/{id}", "Update an Edge job", "FleetEdgeJob", "FleetEdgeJob", "admin", 200, "Current version required. Saving recalculates the next run."},
	{"DELETE", "/api/fleets/edge-jobs/{id}", "Delete an Edge job", "", "OK", "admin", 200, "Deletes its run history; executions already queued continue."},
	{"POST", "/api/fleets/edge-jobs/{id}/run", "Run an Edge job", "", "FleetEdgeRun", "user", 202, "Administrators, or operators of every targeted server. Queues one execution per server; asynchronous agents run it at their next check-in. A server still running the job from an earlier run, or a Kubernetes cluster, is recorded as skipped with the reason."},
	{"GET", "/api/fleets/edge-jobs/{id}/runs", "List Edge job runs", "", "FleetEdgeRun[]", "user", 200, "The 50 latest runs, newest first, each with its servers' execution states; output is in Jobs & Executions."},
	{"POST", "/api/fleets/edge-runs/{id}/cancel", "Cancel an Edge job run", "", "FleetCancelled", "user", 200, "Cancels the run's executions that have not finished."},
	{"GET", "/api/templates", "List application templates", "", "AppTemplate[]", "admin", 200, "Built-in templates (IDs builtin:<name>, read-only), community templates imported from template lists, and custom templates, by title. kind compose or kubernetes. Parameters have a type (text, number, boolean, select or password), a default, options and preset: a predefined value people deploying cannot change or see."},
	{"POST", "/api/templates", "Create an application template", "AppTemplate", "AppTemplate", "admin", 200, "name is a unique slug that no built-in template uses. The definition is a Compose file or Kubernetes manifest; ${PARAMETER} references are substituted inside YAML values after parsing, so a value never changes the file's structure, and references to other names stay for Compose. The definition must render and parse with the defaults."},
	{"PUT", "/api/templates/{id}", "Update an application template", "AppTemplate", "AppTemplate", "admin", 200, "Current version required. Built-in templates cannot be changed."},
	{"DELETE", "/api/templates/{id}", "Delete an application template", "", "OK", "admin", 200, "Deployments made from it are unaffected. Built-in templates cannot be deleted."},
	{"POST", "/api/templates/{id}/preview", "Preview a rendered template", "AppTemplateValues", "AppTemplateRendered", "admin", 200, "Renders the definition with the values over the defaults. Changes nothing."},
	{"POST", "/api/templates/import", "Import community templates", "AppTemplateImport", "AppTemplateImported", "admin", 200, "Reads a Portainer-format template list (versions 2 and 3) from an https url or pasted json. Container templates become Compose templates named community-<title>, with their environment variables as parameters; importing again replaces them. Stack templates that read their Compose file from Git are skipped with the reason."},
	{"GET", "/api/templates/catalogs", "List catalogs", "", "AppCatalog[]", "user", 200, "Administrators see every catalog with its templates and predefined values; others see published catalogs, with the templates' definitions and predefined values hidden."},
	{"POST", "/api/templates/catalogs", "Create a catalog", "AppCatalog", "AppCatalog", "admin", 200, "entries are templates with presets: predefined parameter values people deploying cannot change or see. groupIds limits where the catalog deploys (empty: any environment the person operates through a group). Published catalogs are visible to everyone; self-service deployments from them run as the administrator who last saved the catalog."},
	{"PUT", "/api/templates/catalogs/{id}", "Update a catalog", "AppCatalog", "AppCatalog", "admin", 200, "Current version required."},
	{"DELETE", "/api/templates/catalogs/{id}", "Delete a catalog", "", "OK", "admin", 200, "Deployments made from it are kept."},
	{"POST", "/api/templates/deploy", "Deploy an application", "AppDeployInput", "AppDeployment", "user", 202, "Administrators deploy any template anywhere. Operators deploy from a published catalog (catalogId) to environments they operate through group access, within the catalog's groups and the guardrails of the environment's policies: disabled, allowed catalogs, a name prefix, a per-person limit and approval (the deployment is then pending until an administrator approves it). Values are checked against the parameters; presets cannot be changed. Enforced policies check the rendered definition. Compose templates become a stack named name; Kubernetes templates are applied with server-side apply in namespace (default: name), created when missing, on clusters connected with credentials."},
	{"GET", "/api/templates/deployments", "List application deployments", "", "AppDeployment[]", "user", 200, "Your own deployments; administrators see everyone's. Removed deployments are kept for 7 days. execution is the state of the latest execution."},
	{"DELETE", "/api/templates/deployments/{id}", "Remove an application", "", "AppDeployment", "user", 200, "The requester or an administrator. Withdraws a pending request, or takes the application down: Compose down (volumes are kept) and the stack forgotten, or the Kubernetes objects deleted."},
	{"POST", "/api/templates/deployments/{id}/approve", "Approve an application deployment", "", "AppDeployment", "admin", 202, "Deploys a pending self-service request as the approving administrator."},
	{"POST", "/api/templates/deployments/{id}/reject", "Reject an application deployment", "AppReject", "AppDeployment", "admin", 200, "note tells the requester why."},
	{"GET", "/api/registries", "List container registries", "", "ContainerRegistry[]", "admin", 200, "Passwords, tokens and CA certificates are never returned; secretFile shows only the path on Core."},
	{"POST", "/api/registries", "Create a container registry", "ContainerRegistryInput", "ContainerRegistry", "admin", 200, "provider dockerhub, ghcr, quay, gitlab, google, azure, ecr or custom. Give secret (stored encrypted) or secretFile (read on Core when used). environmentIds and groupIds (environment groups) limit the registry to those environments; both empty applies everywhere. An environment's own registry wins over a group's, which wins over a global one. One registry per address and scope."},
	{"PUT", "/api/registries/{id}", "Update a container registry", "ContainerRegistryInput", "ContainerRegistry", "admin", 200, "Current version required. Omit secret or ca to keep them; an empty ca removes it. Send secretFile again to keep a file-based secret."},
	{"DELETE", "/api/registries/{id}", "Delete a container registry", "Version", "OK", "admin", 200, "Current version required. Later pulls of matching images go without credentials."},
	{"POST", "/api/registries/{id}/test", "Test a container registry", "", "RegistryMessage", "admin", 200, "Signs in to the registry API from Core with the stored credentials; returns 502 with the reason when sign-in fails."},
	{"GET", "/api/registries/{id}/repositories", "List registry repositories", "", "RegistryRepositories", "admin", 200, "Uses the registry catalog, the Docker Hub account or Amazon ECR. Registries that do not list repositories return browsable=false; read tags for a known repository instead."},
	{"GET", "/api/registries/{id}/tags", "List repository tags", "", "RegistryTags", "admin", 200, "Query repository=team/app. image is the reference to pull. At most 10 pages of 1000 tags."},
	{"GET", "/api/procedures", "List Procedures", "", "Procedure[]", "admin", 200, "workspace filters by workspace ID."},
	{"GET", "/api/procedures/targets", "List Procedure targets", "", "ProcedureTarget[]", "admin", 200, ""},
	{"POST", "/api/procedures", "Create a Procedure", "Procedure", "Procedure", "admin", 200, "Stages run sequentially; steps in a stage run in parallel. workspaceId places it (the default workspace when empty); names are unique per workspace."},
	{"PUT", "/api/procedures/{id}", "Update a Procedure", "Procedure", "Procedure", "admin", 200, "Current version required."},
	{"DELETE", "/api/procedures/{id}", "Delete a Procedure", "Version", "OK", "admin", 200, "Current version required. Moves it to its workspace's trash; 409 while Schedules run it."},
	{"POST", "/api/procedures/{id}/run", "Queue a Procedure", "Version", "Job", "admin", 202, "Current version required. Resolves immutable target snapshots at submission."},
	{"POST", "/api/procedures/{id}/webhook-secret", "Rotate a Procedure webhook secret", "", "Secret", "admin", 200, "Returned once."},
	{"GET", "/api/procedures/runs/{id}/children", "Read Procedure child executions", "", "Job[]", "admin", 200, "id is the parent job ID."},
	{"GET", "/api/flows", "List Flows", "", "Flow[]", "admin", 200, "workspace filters by workspace ID. Definitions are omitted; each Flow has its latest run."},
	{"POST", "/api/flows", "Create a Flow", "FlowInput", "Flow", "admin", 200, "definition is an OpenFlow document. Saving checks it and resolves its Actions, subflows and inline scripts' runtime settings; 400 lists every problem. workspaceId places it; names are unique per workspace."},
	{"GET", "/api/flows/languages", "List Flow step languages", "", "FlowLanguage[]", "admin", 200, "OpenFlow languages and the Action runtimes they run on."},
	{"POST", "/api/flows/check", "Check a Flow definition", "FlowCheck", "FlowProblems", "admin", 200, "Problems that would stop it saving or running; empty when there are none."},
	{"POST", "/api/flows/test", "Test a Flow definition", "FlowTest", "Job", "admin", 202, "Runs a definition without saving it, as a test run: mocked steps return their pinned results. flowId names the saved Flow it belongs to, if any."},
	{"POST", "/api/flows/openflow", "Read an OpenFlow document", "FlowText", "FlowParsed", "admin", 200, "Parses OpenFlow JSON or YAML for importing, with the problems found."},
	{"GET", "/api/flows/{id}", "Read a Flow", "", "Flow", "admin", 200, "With its definition; inline scripts are encrypted at rest."},
	{"PUT", "/api/flows/{id}", "Update a Flow", "FlowInput", "Flow", "admin", 200, "Current version required."},
	{"DELETE", "/api/flows/{id}", "Delete a Flow", "Version", "OK", "admin", 200, "Current version required. Moves it to its workspace's trash; 409 while Schedules run it."},
	{"GET", "/api/flows/{id}/openflow", "Export a Flow", "", "OpenFlow", "admin", 200, "The OpenFlow document; ?format=yaml returns YAML."},
	{"POST", "/api/flows/{id}/run", "Run a Flow", "FlowRunInput", "Job", "admin", 202, "Current version required. input is checked against the Flow's schema (400 lists what is wrong). Script and Action steps run as child executions; one run per Flow at a time."},
	{"POST", "/api/flows/{id}/call", "Run a Flow and wait for its result", "FlowCall", "FlowCallResult", "admin", 200, "Waits up to timeoutSeconds (default 60, at most 300): 200 with the result when the run finished, or with the early result (early true) when its early-return step finished; 202 with the job otherwise."},
	{"GET", "/api/flows/{id}/runs", "List Flow runs", "", "FlowRunInfo[]", "admin", 200, "Latest 50 runs and test runs."},
	{"GET", "/api/flow-runs/{job}", "Read a Flow run", "", "FlowRun", "admin", 200, "Its steps (loop iterations as id[n]/step, subflow steps as sub>step) with states, attempts, child executions and results, the result and early result, and the definition it ran."},
	{"GET", "/api/schedules", "List schedules", "", "Schedule[]", "admin", 200, "workspace filters by workspace ID; target=action:<id>, flow:<id> or procedure:<id> lists one item's Schedules, the primary one first."},
	{"POST", "/api/schedules", "Create a schedule", "ScheduleInput", "IDVersion", "admin", 200, "kind cron (five-field expression in an IANA timezone) or once (at runAt); missedPolicy skip or once. Give procedureId, flowId or actionId; Flows and Actions take args. primary makes it the item's primary Schedule. checkActionId runs first: false skips, a list (or {items, state}) starts one run per item with the item's fields as arguments, and its state comes back next time. errorHandlerId runs after a failed occurrence, recoveryHandlerId after the next success. A schedule lives in its target's workspace; names are unique per workspace."},
	{"PUT", "/api/schedules/{id}", "Update a schedule", "ScheduleInput", "IDVersion", "admin", 200, "Current version required. Saving resets the next-run cursor."},
	{"DELETE", "/api/schedules/{id}", "Delete a schedule", "Version", "OK", "admin", 200, "Current version required. Moves it to its workspace's trash."},
	{"GET", "/api/workspaces", "List workspaces", "", "Workspace[]", "user", 200, "Administrators see every workspace (role owner); others see the workspaces they are members of, with their role."},
	{"POST", "/api/workspaces", "Create a workspace", "WorkspaceInput", "Workspace", "admin", 200, "Names are unique, 1–80 characters, without a slash. color is one of cyan, magenta, green, amber, blue, violet, red or gray. trashDays 1–365 (default 30)."},
	{"GET", "/api/workspaces/search", "Search workspace content", "", "WorkspaceSearchResult[]", "user", 200, "q (2–200 characters) matches names, descriptions, tags, folders, Action scripts and arguments, Procedure definitions and Schedule timing in the workspaces you can see. workspace narrows it to one ID; kind to action, procedure or schedule. Up to 200 items, five matches each, with line numbers in scripts."},
	{"GET", "/api/workspaces/{id}", "Read a workspace", "", "Workspace", "user", 200, "Members and administrators; others get 404."},
	{"PUT", "/api/workspaces/{id}", "Update a workspace", "WorkspaceInput", "Workspace", "user", 200, "Workspace administrators and administrators. Current version required."},
	{"DELETE", "/api/workspaces/{id}", "Delete a workspace", "Version", "OK", "admin", 200, "Only empty workspaces; their folders, members, invitations and trash go with them. The default workspace stays."},
	{"GET", "/api/workspaces/{id}/members", "List workspace members", "", "WorkspaceMembers", "user", 200, "Members and administrators. Pending invitations are listed for those who manage the workspace."},
	{"PUT", "/api/workspaces/{id}/members/{user}", "Change a member's role", "WorkspaceRole", "OK", "user", 200, "Workspace administrators and administrators. role is admin (manages members, invitations, settings and folders) or viewer."},
	{"DELETE", "/api/workspaces/{id}/members/{user}", "Remove a workspace member", "", "OK", "user", 200, "Workspace administrators and administrators; members can remove themselves to leave."},
	{"POST", "/api/workspaces/{id}/invitations", "Invite an account to a workspace", "WorkspaceInvitationInput", "WorkspaceInvitation", "user", 200, "Workspace administrators and administrators. username is an existing active account's exact user name; administrators already have every workspace. Expires after 14 days; inviting again renews it."},
	{"DELETE", "/api/workspaces/{id}/invitations/{invitation}", "Revoke a workspace invitation", "", "OK", "user", 200, "Workspace administrators and administrators."},
	{"GET", "/api/invitations", "List your workspace invitations", "", "WorkspaceInvitation[]", "user", 200, "Pending, unexpired invitations for the signed-in account."},
	{"POST", "/api/invitations/{invitation}/accept", "Accept a workspace invitation", "", "WorkspaceJoined", "user", 200, "Makes you a member with the invited role."},
	{"POST", "/api/invitations/{invitation}/decline", "Decline a workspace invitation", "", "WorkspaceJoined", "user", 200, ""},
	{"GET", "/api/workspaces/{id}/folders", "List folders", "", "WorkspaceFolder[]", "user", 200, "Members and administrators. canManage reports whether you may change each folder."},
	{"POST", "/api/workspaces/{id}/folders", "Create a folder", "WorkspaceFolderInput", "WorkspaceFolder", "user", 200, "Workspace administrators and administrators. owners are member user IDs who manage the folder with the workspace administrators."},
	{"PUT", "/api/workspaces/{id}/folders/{folder}", "Update a folder", "WorkspaceFolderInput", "WorkspaceFolder", "user", 200, "Workspace administrators, administrators and the folder's owners. Current version required."},
	{"DELETE", "/api/workspaces/{id}/folders/{folder}", "Delete a folder", "Version", "OK", "user", 200, "Workspace administrators, administrators and the folder's owners; only empty folders."},
	{"GET", "/api/workspaces/{id}/items", "List workspace items", "", "WorkspaceItem[]", "user", 200, "Members and administrators. Actions, Procedures and Schedules with folder, tags, modification time and last run. Filters: kind, folder (an ID or none), tag, q (names and descriptions)."},
	{"GET", "/api/workspaces/{id}/items/{kind}/{item}", "Read a workspace item", "", "WorkspaceItemDetail", "user", 200, "Members and administrators: the definition (an Action's script and default arguments, a Flow's OpenFlow document, a Procedure's stages, a Schedule's timing) and its latest 20 runs. Webhook secrets are never included."},
	{"PUT", "/api/workspaces/{id}/items/{kind}/{item}/folder", "Put an item in a folder", "WorkspaceFolderAssignment", "OK", "user", 200, "Workspace administrators and administrators. folderId null takes it out of its folder."},
	{"POST", "/api/workspaces/{id}/items/{kind}/{item}/move", "Move an item to another workspace", "WorkspaceMove", "WorkspaceMoveResult", "admin", 200, "Leaves its folder behind. A Procedure takes its Schedules along; a Schedule moves with its Procedure (409). 409 when a name is taken in the destination."},
	{"GET", "/api/workspaces/{id}/runs/{job}", "Read a workspace run", "", "Job", "user", 200, "Members and administrators: an execution of one of the workspace's Actions or Procedures, with its output."},
	{"GET", "/api/workspaces/{id}/trash", "List the trash", "", "WorkspaceTrashEntry[]", "user", 200, "Members and administrators. Deleted items, newest first, with when each is removed for good."},
	{"POST", "/api/workspaces/{id}/trash/{entry}/restore", "Restore a deleted item", "", "WorkspaceItem", "admin", 200, "Restores it with its ID, tags and run history. A folder that no longer exists is dropped; Schedules come back disabled and need their Procedure (409). 409 when its name is taken."},
	{"DELETE", "/api/workspaces/{id}/trash/{entry}", "Delete an item for good", "", "OK", "admin", 200, "Also removes its tags."},
	{"GET", "/api/actions/{id}/collaborate", "Co-edit an Action", "", "", "admin", 101, "Requires the wmi.collab.v1 subprotocol. Binary frames are a one-byte tag and a Yjs payload: 0 document update, 1 awareness update, 2 snapshot (when asked to compact). Text frames: hello (you, seed, peers), synced, join, leave, seed, compact, saved (version, by) and deleted from Core; {\"type\":\"client\",\"clientId\":n} from the browser. The first editor of an empty room seeds the saved script. Rooms end with their last editor; unsaved changes go with them. Save through PUT /api/actions/{id}."},
	{"POST", "/api/schedules/preview", "Preview schedule occurrences", "SchedulePreview", "Timestamp[]", "admin", 200, "Returns the next five occurrences."},
	{"GET", "/api/schedules/{id}/history", "Read schedule history", "", "Occurrence[]", "admin", 200, "Latest 100 recorded occurrences."},
	{"GET", "/api/jobs", "List executions", "", "JobPage", "admin", 200, "Newest first, 50 per page; nextCursor=0 ends pagination."},
	{"GET", "/api/jobs/{id}", "Read an execution and output", "", "Job", "admin", 200, "Output is bounded and may contain workload secrets."},
	{"POST", "/api/jobs/{id}/cancel", "Cancel an execution", "", "Job", "admin", 200, "Running work receives a cancellation request; terminal jobs return 409."},
	{"GET", "/api/telemetry", "Read telemetry settings", "", "Telemetry", "admin", 200, "Whether anonymous telemetry is on (off by default), the collector, when it last sent and the last report."},
	{"PUT", "/api/telemetry", "Turn telemetry on or off", "TelemetryInput", "Telemetry", "admin", 200, "collector must be https. Turning it on makes a random installation ID; turning it off forgets it. Current version required."},
	{"GET", "/api/telemetry/preview", "Preview the telemetry report", "", "TelemetryReport", "admin", 200, "Exactly what would be sent: the installation ID, version, OS, architecture, database major version, bucketed counts, agent platforms and features in use."},
	{"POST", "/api/telemetry/send", "Send a telemetry report now", "", "Telemetry", "admin", 200, "Does nothing while telemetry is off; 502 with why when the collector refuses it."},
	{"GET", "/api/versions", "Read versions", "", "Versions", "admin", 200, "Core's version, the newest release from the release feed (update available, current or unknown for development builds and before a check), and each agent's reported version and platform (current, behind, ahead or unknown)."},
	{"PUT", "/api/versions/settings", "Save the release feed", "VersionSettings", "Versions", "admin", 200, "feed is an https latest-release API in GitLab's or GitHub's format; autoCheck checks it daily. Current version required."},
	{"POST", "/api/versions/check", "Check for a new release", "", "Versions", "admin", 200, "Asks the release feed once, sending nothing about this installation; 502 with why when it fails."},
	{"GET", "/api/jobs/settings", "Read execution settings", "", "JobSettings", "admin", 200, ""},
	{"POST", "/api/jobs/prune", "Prune run history now", "", "PruneCount", "admin", 200, "Deletes finished runs past their retention periods, as the hourly pruning does, and returns how many."},
	{"PUT", "/api/jobs/settings", "Save execution settings", "JobSettings", "JobSettings", "admin", 200, "concurrency 1–32; timeoutMinutes 1–1440; retentionDays keeps runs that succeeded without interruption and problemRetentionDays keeps failed, cancelled and interrupted runs, 0–3650 days each (0 keeps them forever; problemRetentionDays unset follows retentionDays); coreTags are the worker tags Core itself runs. Pausing prevents new dispatch."},
	{"GET", "/api/jobs/{id}/details", "Read execution details", "", "JobDetails", "admin", 200, "Inputs with secret arguments shown as [secret], and the structured result, of Action runs."},
	{"POST", "/api/jobs/{id}/resolve", "Mark a failed run resolved", "JobResolve", "Job", "admin", 200, "Only failed or cancelled runs; resolved=false reopens it. The run's outcome is unchanged."},
	{"GET", "/api/jobs/{id}/links", "List a run's public links", "", "RunLink[]", "admin", 200, "Active links only; the tokens are never shown again."},
	{"POST", "/api/jobs/{id}/links", "Share a run with a public link", "RunLinkInput", "RunLink", "admin", 200, "hours 1–720 (24 by default). Refused when the run's workspace restricts public links, unless you bypass its rules."},
	{"DELETE", "/api/jobs/{id}/links", "Revoke a run's public links", "", "Revoked", "admin", 200, ""},
	{"POST", "/api/flow-runs/{job}/restart", "Restart a Flow run from a step", "FlowRestart", "Job", "admin", 202, "from is a top-level step; the steps before it keep their results. latest runs the Flow's saved version."},
	{"GET", "/api/service-logs", "Read service logs", "", "ServiceLogLine[]", "admin", 200, "Core's and workers' log lines, newest first, 200 per page. Filter by source, level, q (text), from and to (RFC 3339); before pages by id."},
	{"GET", "/api/service-logs/sources", "List service log sources", "", "Names", "admin", 200, "core and one per worker."},
	{"GET", "/api/service-logs/settings", "Read service log settings", "", "ServiceLogSettings", "admin", 200, ""},
	{"PUT", "/api/service-logs/settings", "Save service log settings", "ServiceLogSettings", "ServiceLogSettings", "admin", 200, "retentionDays 1–365."},
	{"GET", "/api/worker-groups", "List worker groups", "", "WorkerGroup[]", "admin", 200, "With their workers, and the pending and running work for their tags."},
	{"POST", "/api/worker-groups", "Create a worker group", "WorkerGroup", "WorkerGroup", "admin", 200, "Tags route Actions and Flow steps to its workers; dedicated limits it to one Action."},
	{"PUT", "/api/worker-groups/{name}", "Update a worker group", "WorkerGroup", "WorkerGroup", "admin", 200, "Current version required."},
	{"DELETE", "/api/worker-groups/{name}", "Delete a worker group", "Version", "OK", "admin", 200, "Its workers stop being able to claim work."},
	{"POST", "/api/worker-groups/{name}/token", "Issue a worker group token", "", "WorkerToken", "admin", 200, "Shown once; replaces the previous token."},
	{"GET", "/api/worker-groups/{name}/events", "Read a worker group's events", "", "WorkerEvent[]", "admin", 200, "Starts, losses, scaling and script results, newest first."},
	{"GET", "/api/triggers", "List event triggers", "", "Trigger[]", "admin", 200, "workspace limits the list. Each shows its status, last error and event count."},
	{"POST", "/api/triggers", "Create an event trigger", "TriggerInput", "Trigger", "admin", 200, "Kinds: email (smtp or imap), websocket, postgres, mqtt, kafka, nats, amqp, sqs, pubsub, eventgrid, nextcloud, gdrive, gcalendar. See docs/TRIGGERS.md for each kind's config."},
	{"GET", "/api/triggers/{id}", "Read an event trigger", "", "Trigger", "admin", 200, "SMTP triggers show their address and Event Grid triggers their endpoint, each with its token."},
	{"PUT", "/api/triggers/{id}", "Update an event trigger", "TriggerInput", "Trigger", "admin", 200, "Current version required. A changed source starts over from its newest events."},
	{"DELETE", "/api/triggers/{id}", "Delete an event trigger", "Version", "OK", "admin", 200, "PostgreSQL triggers also drop their replication slot."},
	{"GET", "/api/item-versions", "List item versions", "", "ItemVersion[]", "admin", 200, "Filter by workspace, kind (action, flow, app, route, schedule, trigger, variable), id or name. Newest first."},
	{"GET", "/api/item-versions/{id}", "Read an item version", "", "ItemVersion", "admin", 200, "With its definition; secret variable values are never shown."},
	{"GET", "/api/item-versions/{id}/diff", "Compare an item version", "", "ItemDiff", "admin", 200, "against=previous (default), current, or another version's ID of the same item."},
	{"POST", "/api/item-versions/{id}/redeploy", "Redeploy an item version", "Message", "OK", "admin", 200, "Deploys it as a new version, under the workspace's protection rules."},
	{"GET", "/api/workspaces/{id}/delivery", "Read a workspace's delivery settings", "", "DeliveryRules", "admin", 200, "Pairing, protection rules, path prefix and Git sync (with its webhook)."},
	{"PUT", "/api/workspaces/{id}/delivery", "Save a workspace's delivery settings", "DeliveryRules", "DeliveryRules", "admin", 200, "Current version required. When protected, only its bypass users and groups change it."},
	{"GET", "/api/workspaces/{id}/definitions", "Export a workspace's definitions", "", "DefinitionBundle", "admin", 200, "format=files returns the file format ({path: content}); kinds limits it."},
	{"POST", "/api/workspaces/{id}/definitions", "Import definitions into a workspace", "DefinitionImport", "DefinitionChanges", "admin", 200, "A bundle or files. dryRun only plans; prune deletes what they lack. Protected workspaces take it only from bypass users."},
	{"POST", "/api/workspaces/{id}/git/push", "Commit a workspace to Git now", "", "SyncResult", "admin", 200, "Needs Git push on."},
	{"POST", "/api/workspaces/{id}/git/pull", "Deploy a workspace from Git now", "", "SyncResult", "admin", 200, "Even when the commit is unchanged. 207 when some items failed."},
	{"GET", "/api/workspaces/{id}/git/plan", "Preview a Git pull", "", "SyncResult", "admin", 200, ""},
	{"POST", "/api/workspaces/{id}/fork", "Fork a workspace", "ForkInput", "ForkCreated", "admin", 200, "Copies its items; Routes, Schedules and Triggers start disabled and paths carry the fork's prefix. Refused when the workspace restricts forks."},
	{"GET", "/api/workspaces/{id}/fork", "Compare a fork with its parent", "", "Fork", "admin", 200, "How each item changed in the fork and in the parent since forking, with conflicts."},
	{"POST", "/api/workspaces/{id}/fork/update", "Update a fork from its parent", "", "ForkUpdate", "admin", 200, "Takes the parent's changes the fork did not make; conflicts are listed for you to resolve."},
	{"GET", "/api/remote-instances", "List remote instances", "", "RemoteInstance[]", "admin", 200, ""},
	{"POST", "/api/remote-instances", "Add a remote instance", "RemoteInstance", "RemoteInstance", "admin", 200, "With an administrator's API key there, checked before saving."},
	{"DELETE", "/api/remote-instances/{id}", "Remove a remote instance", "", "OK", "admin", 200, ""},
	{"GET", "/api/remote-instances/{id}/workspaces", "List a remote instance's workspaces", "", "WorkspaceList", "admin", 200, ""},
	{"POST", "/api/promotions/preview", "Preview a promotion", "PromotionInput", "Promotion", "admin", 200, "What would change in the target, with the items' dependencies, tests and gates."},
	{"GET", "/api/promotions", "List promotions", "", "Promotion[]", "admin", 200, "workspace (source or target) and status filter it."},
	{"POST", "/api/promotions", "Request a promotion", "PromotionInput", "Promotion", "admin", 200, "Snapshots the items and the target's state for review."},
	{"GET", "/api/promotions/{id}", "Read a promotion", "", "Promotion", "admin", 200, "Changes against the target now, drift since the request, tests and what still blocks it."},
	{"POST", "/api/promotions/{id}/review", "Review a promotion", "PromotionReview", "Promotion", "admin", 200, "Someone other than the requester."},
	{"POST", "/api/promotions/{id}/refresh", "Refresh a promotion", "", "Promotion", "admin", 200, "Takes the current source and target; reviews start over."},
	{"POST", "/api/promotions/{id}/apply", "Apply a promotion", "", "Promotion", "admin", 200, "Once approved, tested and without drift (bypass users skip approvals and tests). Runs as the chosen identity."},
	{"POST", "/api/promotions/{id}/close", "Close a promotion", "", "Promotion", "admin", 200, ""},
	{"GET", "/api/ci-tests", "List CI tests", "", "CITest[]", "admin", 200, "Test Actions and the items they test; a // wmi:test kind/name comment in a test Action adds it."},
	{"PUT", "/api/ci-tests", "Associate a CI test", "CITest", "OK", "admin", 200, ""},
	{"DELETE", "/api/ci-tests", "Remove a CI test", "CITest", "OK", "admin", 200, ""},
	{"GET", "/api/ci-results", "Read CI results", "", "CIRun[]", "admin", 200, "The latest run of each test, by workspace, kind and name."},
	{"POST", "/api/mcp", "Model Context Protocol", "MCPMessage", "MCPMessage", "admin", 200, "JSON-RPC 2.0 (MCP 2025-06-18): run deployed Actions and Flows as tools, and list, read, validate, save and delete items. workspace limits the tools."},
	{"GET", "/api/mcp", "MCP server stream", "", "OK", "admin", 405, "Not offered: the server answers each POST."},
	{"GET", "/api/settings", "Read workspace settings", "", "Settings", "user", 200, ""},
	{"GET", "/api/tls", "Read Core's HTTPS certificate", "", "TLSStatus", "admin", 200, "Whether Core serves HTTPS (started with TLS=on or TLS_CERT_FILE), where its certificate comes from (files, custom, generated or none), the certificate and the local certificate authority, with warnings such as expiry within 14 days or hostnames it does not cover. Private keys are never returned."},
	{"PUT", "/api/tls/certificate", "Upload a certificate", "TLSUpload", "TLSStatus", "admin", 200, "PEM certificate (server certificate first, then intermediates in order) and its unencrypted PEM key: RSA of at least 2048 bits, ECDSA or Ed25519. Expired or not yet valid certificates are refused. Served to new connections at once. 409 when the version is stale or Core reads certificate files. Audited."},
	{"POST", "/api/tls/generate", "Generate a certificate", "TLSGenerate", "TLSStatus", "admin", 200, "Issues a certificate for hostnames (1–20 DNS names, wildcards or IP addresses) valid for days (1–825, default 365) from the local certificate authority, created on first use and kept, so devices that trust it keep trusting new certificates. Generated certificates renew themselves 30 days before expiry. 409 when the version is stale or Core reads certificate files. Audited."},
	{"GET", "/api/tls/authority", "Download the local certificate authority", "", "PEMFile", "user", 200, "The CA certificate (application/x-pem-file) to trust on devices. 404 before one exists."},
	{"PUT", "/api/settings", "Save workspace settings", "Settings", "Settings", "admin", 200, "refreshSeconds 5–300. logsRole and inspectRole (viewer, operator or admin) choose who reads logs and inspections; maskEnvironment stops administrators from revealing environment values."},
	{"GET", "/api/backups", "List database backups", "", "BackupOverview", "admin", 200, "Snapshots in Core's backup directory, newest first, with their size, contents and how they were taken; the retention setting; and the Schedules whose Procedure includes a database backup step."},
	{"POST", "/api/backups", "Back up the database now", "", "Job", "admin", 202, "Queues a database.backup execution: a gzip-compressed SQL snapshot of Core's database is written to the backup directory, then snapshots beyond the retention count are removed. One backup runs at a time."},
	{"PUT", "/api/backups/settings", "Save backup settings", "BackupSettings", "BackupSettings", "admin", 200, "retention keeps 1–365 snapshots. Current version required."},
	{"GET", "/api/backups/{name}/download", "Download a database backup", "", "File", "admin", 200, "The gzip-compressed SQL snapshot. It holds every resource, setting and encrypted secret; reading the secrets on another installation also needs master.key from Core's data directory. Audited."},
	{"DELETE", "/api/backups/{name}", "Delete a database backup", "", "OK", "admin", 200, "Removes the snapshot from Core. Audited."},
	{"GET", "/api/backup-repositories", "List backup repositories", "", "BackupRepository[]", "admin", 200, "restic repositories backup policies save to, with the number of policies using each. Passwords and variable values are never returned; envKeys lists the variables that are set."},
	{"POST", "/api/backup-repositories", "Add a backup repository", "BackupRepositoryInput", "BackupRepositorySaved", "admin", 200, "kind is local (config.path), s3 (config provider aws, minio, b2, r2 or other, endpoint, bucket, prefix and region, with AWS_ACCESS_KEY_ID and AWS_SECRET_ACCESS_KEY in env), sftp (config host, port, user, path, hostKey as ssh-keyscan prints it, and auth key or password, with SFTP_PRIVATE_KEY or SFTP_PASSWORD in env), rest (config url, ca in PEM and appendOnly, with RESTIC_REST_USERNAME and RESTIC_REST_PASSWORD in env), rclone (config backend, path and options as key = value lines; secret options as lowercase variables in env) or restic (url as restic takes it: an absolute path on the policy's server, or s3:, sftp:, rest:, rclone:, b2:, azure:, gs: or swift: followed by its address). password encrypts the repository and is required; restic needs it to restore. env holds backend credentials such as AWS_ACCESS_KEY_ID, given only to restic. passwordSecret and sharedEnv (variable → name) take the password and variables from shared values instead. A repository that does not exist yet is created by the first backup. 409 when another repository is the same location."},
	{"PUT", "/api/backup-repositories/{id}", "Update a backup repository", "BackupRepositoryInput", "BackupRepositorySaved", "admin", 200, "Current version required. An empty password keeps the saved one; a variable sent with an empty value keeps its saved value, and variables left out are removed."},
	{"GET", "/api/backup-repositories/settings", "Get the backup repository queue settings", "", "BackupQueueSettings", "admin", 200, "deadlineSeconds bounds how long a backup, retention, check, measurement or restore waits for a repository other work holds. syncHours synchronizes every enabled repository's catalog that often (0: never); syncError says why it could not."},
	{"PUT", "/api/backup-repositories/settings", "Update the backup repository queue settings", "BackupQueueSettings", "BackupQueueSettings", "admin", 200, "deadlineSeconds between 5 seconds and 7 days; syncHours 0–168, run as the administrator saving it. Current version required."},
	{"POST", "/api/backup-repositories/test", "Test a backup repository", "BackupRepositoryTest", "BackupRepositoryCheck", "admin", 200, "Opens a repository from a server's agent without changing it: ready, uninitialized (the first backup creates it), wrong-password or unreachable (after at most 30 seconds). id tests a saved repository and keeps the result; repository tests one being edited, with the saved secrets of id where it leaves them empty."},
	{"POST", "/api/backup-repositories/{id}/import", "Import a repository's snapshots", "BackupRepositoryImport", "BackupImportResult", "admin", 200, "Lists the repository's snapshots from any agent-managed server that can reach it and adds them to the snapshot catalog as imported, with who imported them; nothing in the repository changes. Importing again adds only new snapshots."},
	{"POST", "/api/backup-repositories/{id}/measure", "Measure a backup repository", "BackupMaintenance", "Job", "admin", 202, "Queues backup.maintenance measuring what the repository stores (after deduplication and compression, and before compression) and its snapshot count from a server's agent, without locking it. Maintenance of one repository runs one at a time; the repository shows the last measurement and maintenance running or waiting."},
	{"POST", "/api/backup-repositories/{id}/verify", "Check a backup repository's integrity", "BackupMaintenance", "Job", "admin", 202, "Queues backup.maintenance running restic check from a server's agent: mode metadata (default), sampled (reading sample percent of the data, 1–100) or full (reading all data). The repository records the result (verify), with the packs restic named and repair guidance; the execution fails when it is damaged."},
	{"PUT", "/api/backup-repositories/{id}/verify-schedule", "Set a backup repository's check schedule", "BackupVerifySchedule", "OK", "admin", 200, "Checks the repository on a cron schedule (schedule, timezone) in mode and sample from environmentId, through a managed Procedure (Repository check: name, one backup.verify step) and Schedule. An empty schedule removes them."},
	{"POST", "/api/backup-repositories/{id}/sync", "Synchronize a backup repository's catalog", "BackupMaintenance", "Job", "admin", 202, "Queues backup.maintenance listing the repository's snapshots from a server: snapshots not in the catalog are added as imported, records of snapshots no longer there are removed. The repository does not change."},
	{"POST", "/api/backup-repositories/sync", "Synchronize every catalog", "", "BackupSyncResult", "admin", 202, "Queues synchronizing the catalog of every enabled repository, from the server of a policy using it or of its last test; skipped lists those it could not, with why."},
	{"POST", "/api/backup-repositories/{id}/restore", "Restore from a backup repository", "BackupRestore", "Job", "admin", 202, "Queues backup.restore: restores a snapshot (an ID or latest), or only a directory of it (path), into target, an empty or new absolute directory on the server, through its agent and backup mounts. Read-only, missing and non-empty targets fail before restic writes. Audited."},
	{"DELETE", "/api/backup-repositories/{id}", "Delete a backup repository", "", "OK", "admin", 200, "Removes the repository from WeManageIt, not its data. 409 while a policy saves to it. The catalog keeps its snapshots (snapshotsKept); adding a repository at the same location attaches them again."},
	{"GET", "/api/backup-dashboard", "Read the backup dashboard", "", "BackupDashboard", "admin", 200, "Totals (policies, servers, repositories, catalog snapshots, measured stored size), runs per UTC day over the last 30 days by outcome with bytes added, the 10 most recent runs with their executions, and enabled policies needing attention: last run not succeeded, no success for 2 days, or never run."},
	{"GET", "/api/backup-recovery-points", "Read each policy's recovery points", "", "BackupRecoveryPoints", "admin", 200, "Per policy: server, schedule and next run, the last run's status and error, the last restore test, and for each destination repository in order the newest snapshot, the snapshot count, the repository's immutability and its last integrity check. Each copy has its own freshness; integrity checks do not prove an application restores."},
	{"GET", "/api/backup-repositories/{id}/replication", "Read a repository's replication", "", "BackupReplication", "admin", 200, "The repository this one copies from, the server that runs the copy, and the last copy's status, message and time."},
	{"PUT", "/api/backup-repositories/{id}/replication", "Set a repository's replication", "BackupReplication", "BackupReplication", "admin", 200, "from is the repository to copy from (empty stops replicating) and environmentId the agent-managed server that reaches both. Both must be enabled and distinct. Copies add what this repository lacks and never delete. Audited. Schedule copies with the Procedure step backup.replicate."},
	{"POST", "/api/backup-repositories/{id}/copy", "Copy snapshots into a repository now", "BackupReplication", "Job", "admin", 202, "Copies with restic copy from the configured source, or from in the body, through environmentId; then synchronizes this repository's catalog. Refused when the two repositories need different values of the same backend variable. A canceled copy keeps what it copied; the next continues."},
	{"GET", "/api/backup-holds", "List held snapshots", "", "BackupHolds", "admin", 200, "Snapshots held through retention, with the reason, who held them and when the hold expires. Expired holds are left out."},
	{"PUT", "/api/backup-snapshots/{id}/hold", "Hold a snapshot", "BackupHoldInput", "Held", "admin", 200, "Keeps a catalog snapshot through its policy's retention until released or until expiresAt. reason (up to 300 characters) is required. A hold is WeManageIt's protection, not storage immutability. Audited."},
	{"DELETE", "/api/backup-snapshots/{id}/hold", "Release a held snapshot", "", "Held", "admin", 200, "Its policy's retention may forget it on the next run. Audited."},
	{"POST", "/api/backup-policies/{id}/retention-preview", "Preview a policy's retention", "BackupRetentionPreviewInput", "BackupRetentionPreview", "admin", 200, "Asks the server's agent what retention would keep and forget in each destination now (restic forget --dry-run), changing nothing. A retention in the body previews a change before saving it. Held snapshots are kept; immutable repositories forget nothing."},
	{"GET", "/api/backup-repositories/{id}/keys", "Read a repository's keys", "", "BackupRepositoryKeys", "admin", 200, "Password versions (never the passwords) and the last 20 reveals. With environmentId, the restic keys the repository holds, read through that server's agent (error says why they could not be read). shared marks a password that is a shared value."},
	{"POST", "/api/backup-repositories/{id}/keys/rotate", "Rotate a repository's key", "BackupKeyRotation", "BackupKeyRotated", "admin", 200, "Through environmentId's agent: adds a restic key for newPassword (12–1024 characters; empty generates one), checks it opens the repository, removes the old key and makes the new password the one in use. 409 for shared-value passwords or a rotation in progress; 502 with why when the agent could not finish (the new password is kept as a failed version)."},
	{"POST", "/api/backup-repositories/{id}/keys/{key}/remove", "Revoke a repository key", "BackupKeyServer", "BackupKeysResult", "admin", 200, "Removes the restic key whose ID starts with key, through environmentId's agent. 409 for the key in use or one the repository does not hold."},
	{"POST", "/api/backup-repositories/{id}/keys/reveal", "Reveal a repository's password", "BackupKeyReveal", "BackupKeyRevealed", "admin", 200, "For recovery without Core: the repository and the password in use. Needs a browser session signed in within five minutes and a reason (5–500 characters); each reveal is recorded and audited."},
	{"PUT", "/api/backup-policies/{id}/healthcheck", "Set a policy's health check", "BackupHealthcheckInput", "BackupHealthcheck", "admin", 200, "url is a Healthchecks.io-compatible ping URL (http or https, without /start, /fail, /log or a query); empty removes it. Stored encrypted, never returned. Runs ping /start, /log for interruptions tried again, then success or /fail (failed, partial, cancelled), with rid set to the execution ID and a summary body."},
	{"POST", "/api/backup-policies/{id}/healthcheck/test", "Send a test ping", "", "BackupHealthcheck", "admin", 200, "Sends a /log ping, which does not change the check's state; 502 with the host when it fails."},
	{"GET", "/api/backup-limits", "Read bandwidth limits", "", "BackupLimits", "admin", 200, "limits set for servers, policies and repositories (KiB/s; 0 is none). With environmentId, effective lists each repository's lowest upload and download limit for that server (and policyId's backups, limited to its repositories) with where each comes from."},
	{"PUT", "/api/backup-limits", "Set a bandwidth limit", "BackupLimit", "BackupLimit", "admin", 200, "scope server, policy or repository; target its ID; uploadKiB and downloadKiB 0–10000000. Both 0 removes the limit. Agents apply them as restic's --limit-upload and --limit-download."},
	{"GET", "/api/backup-gate", "Read the backup gate", "", "BackupGate", "admin", 200, "mode off, warn or block; maxAgeHours, copies (repositories) and verifyDays updates require of the data they change."},
	{"PUT", "/api/backup-gate", "Update the backup gate", "BackupGate", "BackupGate", "admin", 200, "Current version required. Image updates (on request and automatic) and vulnerability fixes check it."},
	{"POST", "/api/backup-gate/check", "Check the backup gate", "BackupGateInput", "BackupGateResult", "admin", 200, "The gate's verdict for updating a container (target: its name), a saved stack (its ID) or the server's packages (kind host): each piece of data it changes, with its latest copy, copies within the limit, latest passed restore test, and why it fails. An unverified or unknown backup fails."},
	{"GET", "/api/backup-coverage", "Read backup coverage", "", "BackupCoverage", "admin", 200, "For each agent server: the server, its Docker volumes and containers (through their volume and bind mounts), the enabled policies covering each, the latest successful copy and passed restore test, and a status: protected, unverified (no passed restore test within verifyDays, default 30), stale (no copy within staleHours, default 48), unprotected, or stateless. totals counts them."},
	{"GET", "/api/backup-snapshots", "List backup snapshots", "", "BackupSnapshotPage", "admin", 200, "The snapshot catalog of every repository, newest first. Filters: policy, repository (IDs), host, from and to (RFC 3339; from inclusive), provenance (backup or imported). limit 1–200 (default 50); nextCursor continues the list as cursor, empty at the end. hosts lists every host in the catalog."},
	{"DELETE", "/api/backup-snapshots/{id}", "Remove a snapshot's catalog record", "BackupRemoveRecord", "OK", "admin", 200, "Removes the record from WeManageIt's catalog when confirm is the snapshot's short ID (first 8 characters); audited. The snapshot stays in its repository, and synchronizing the catalog records it again while it is there. Snapshots leave repositories through retention."},
	{"GET", "/api/backup-snapshots/{id}/browse", "Browse a backup snapshot", "", "BackupListing", "admin", 200, "Lists the directory path (default /, as restic names snapshot paths) of a catalog snapshot through environmentId's agent, or by default the server that made it while online, else another online agent server (origin false). Entries carry type, size, mode, modification time, owner and link target; at most 5000 (truncated). 404 when the snapshot has no such directory; 409 when its repository was removed or no agent is online. The repository is not locked or changed."},
	{"POST", "/api/backup-snapshots/{id}/download", "Issue a backup download ticket", "BackupDownloadInput", "BackupDownloadTicket", "admin", 200, "Issues a ticket for path (absolute, without .. parts) in the snapshot: a file, or with archive a directory as ZIP, through environmentId's agent or the one browsing would choose. url works once, for the same user, until expiresAt (one minute)."},
	{"GET", "/api/backup-downloads/{token}", "Download from a backup snapshot", "", "File", "admin", 200, "Streams a ticket's file (application/octet-stream) or ZIP archive (application/zip) from the snapshot through the server's agent (restic dump), without staging it. 410 when the ticket was used or expired; 502 when restic fails before any data. Audited."},
	{"POST", "/api/backup-snapshots/{id}/restore-test", "Test restoring a backup snapshot", "BackupRestoreTestInput", "Job", "admin", 202, "Queues backup.restoretest: restores the snapshot (or paths of it) into a temporary directory on the server (environmentId, or as browsing chooses), has restic verify it, reads every file back against the snapshot's listing, removes the directory, and records the outcome. Fails unless the data came back intact."},
	{"GET", "/api/backup-restore-tests", "List backup restore tests", "", "BackupRestoreTest[]", "admin", 200, "Newest first, by snapshot or policy (IDs); limit 1–200 (default 50). Each has its recovery checks (the policy's check hooks, run on the restored data) and evidence: manifest digest of every file read back and the measured recovery time."},
	{"GET", "/api/backup-restore-tests/{id}/evidence", "Download restore test evidence", "", "BackupRestoreTest", "admin", 200, "The restore test as a JSON attachment named after the snapshot and time: the exact snapshot, files read back, problems, checks with their output, manifest digest and recovery time."},
	{"POST", "/api/backup-restores/plan", "Plan a backup restore", "BackupRestorePlanInput", "BackupRestorePlan", "admin", 200, "Plans restoring a catalog snapshot, or paths of it, to the original location (destination original, overwrite never, if-changed, if-newer or always) or into an empty or new directory (destination directory, target) with a dry run on the server (environmentId, or as browsing chooses). Nothing is written. The plan lists what is new, overwritten and unchanged; it expires after an hour."},
	{"GET", "/api/backup-restores/{id}", "Read a backup restore plan", "", "BackupRestorePlan", "admin", 200, "status is planned, queued, restored, incomplete, partial (some paths skipped or failed), failed or changed (the destination changed after review, nothing written). sources lists each path: planned, restored, incomplete, failed or skipped, such as in use by running containers, with why."},
	{"POST", "/api/backup-restores/{id}/run", "Run a reviewed backup restore", "BackupRunPlan", "Job", "admin", 202, "Queues backup.restore for the reviewed plan, once: digest must match; an original-location restore needs confirm, the snapshot's short ID. The execution plans again and restores only if nothing changed since the review. Audited."},
	{"GET", "/api/backup-policies", "List backup policies", "", "BackupPolicy[]", "admin", 200, "Policies with their server, sources, hooks, repositories in priority order, schedule, next run (from its Schedule) and last run. Variable values are never returned."},
	{"POST", "/api/backup-policies", "Create a backup policy", "BackupPolicyInput", "IDVersion", "admin", 200, "environmentId must be a server running the agent with -backups; hooks and command sources also need -backup-commands. Sources: path (absolute paths), volume, volumes (every Docker volume when it runs, except skip) and command (its output saved as filename). excludes are restic patterns. destinations are 1–8 repositories, saved to in order, each independently. env holds variables for hooks and commands, redacted from output. schedule is a five-field cron expression in timezone; it creates a Procedure and Schedule named after the policy."},
	{"POST", "/api/backup-policies/preview", "Preview a backup policy's sources", "BackupPreviewInput", "BackupItem[]", "admin", 200, "Asks the server which sources it can back up now: each path, volume (the volumes source expanded to every volume) and command, protected or skipped with the reason. Runs nothing. 400 with the server's error when it cannot answer."},
	{"GET", "/api/backup-policies/{id}", "Read a backup policy", "", "BackupPolicyDetail", "admin", 200, "The policy and its last 50 runs with their per-destination and per-source results, hooks, and the volumes added or removed since the run before."},
	{"PUT", "/api/backup-policies/{id}", "Update a backup policy", "BackupPolicyInput", "IDVersion", "admin", 200, "Current version required. Variables follow the repositories' write-only rules. Changing or clearing schedule updates or removes its Procedure and Schedule; disabling the policy disables its Schedule."},
	{"DELETE", "/api/backup-policies/{id}", "Delete a backup policy", "", "OK", "admin", 200, "Removes the policy, its run history, Procedure and Schedule. Snapshots stay in the repositories."},
	{"POST", "/api/backup-policies/{id}/run", "Back up now", "", "Job", "admin", 202, "Queues a backup.run execution, also for a disabled policy: pre hooks, each source to each repository in order, post hooks. It fails when any source or repository failed, and records the run."},
	{"GET", "/api/imports", "List imports", "", "ImportSummary[]", "admin", 200, "The last 100 scans of Komodo or Portainer, newest first; items counts applied items."},
	{"POST", "/api/imports", "Scan Komodo or Portainer", "ImportSource", "Import", "admin", 200, "Reads the source once and saves what it found, encrypted, with a plan. Komodo: address with an API key and secret (an administrator's, so secrets and accounts are included), or resource TOML files. Portainer: address with an access token. Credentials are not stored. 400 reports why the source could not be read."},
	{"GET", "/api/imports/{id}", "Read an import plan", "", "Import", "admin", 200, "Servers with their environment mapping (saved, or by matching name), and every item with its status: new, exists (skipped), unmapped (its server is not mapped) or unsupported, notes and the result of earlier applies. Secrets are never returned."},
	{"PUT", "/api/imports/{id}/mapping", "Map source servers to environments", "ImportMapping", "Import", "admin", 200, "servers maps source server names to Docker environment IDs; an empty ID leaves a server unmapped. Current version required."},
	{"POST", "/api/imports/{id}/apply", "Apply an import", "ImportApply", "Job", "admin", 202, "Creates the selected items in dependency order through the API as you, and records each result. Existing resources are never changed. deploy starts containers and deploys stacks that ran at the source. Importing users needs a recent browser sign-in. Current version required."},
	{"DELETE", "/api/imports/{id}", "Delete an import", "", "OK", "admin", 200, "Removes the saved scan and its secrets; imported resources stay."},
	{"POST", "/api/moves/plan", "Plan moving a workload", "MoveRequest", "MovePlan", "admin", 200, "Checks moving a saved Compose stack (kind stack, id), a Git deployment (kind git, the repository id) or a standalone container (kind container, environmentId and container name) to the destination environment, against both engines now: its containers, the volumes and directory bind mounts whose data is copied (and those that are not, with reasons), the networks created, published ports, warnings and blockers. Changes nothing."},
	{"POST", "/api/moves", "Move a workload", "MoveRequest", "Job", "admin", 202, "Queues a workload.move execution: stop on the source, create on the destination without starting, copy volume and directory bind mount data with owners and permissions, start, and check it runs and is healthy, then remove the source's containers (removeSource) or keep them stopped without restarting. Source volumes are kept. Saved stacks and deployments keep their IDs. A failure rolls back. 409 when the plan has blockers."},
	{"GET", "/api/vulnerabilities", "Vulnerability overview", "", "VulnerabilityOverview", "user", 200, "Open findings by severity (not resolved or disputed), uncertain and disputed counts, the scanner and its advisory database (version, update time, next update, source, stale against maxAgeHours), the settings, and every SBOM with its last scan, open findings and where it is used."},
	{"PUT", "/api/vulnerabilities/settings", "Save vulnerability settings", "VulnerabilitySettings", "VulnerabilitySettings", "admin", 200, "autoScan scans servers whose images changed (checked every five minutes and after pulls, deployments and builds). scope is containers (images used by containers) or images (every image). maxAgeHours (1–8760) marks results stale when the database is older. autoRefresh downloads the database when it is due; turn it off for offline installations. dbRepository is an optional registry mirror. Current version required."},
	{"POST", "/api/vulnerabilities/scan", "Scan a server", "VulnerabilityScanRequest", "Job", "admin", 202, "Queues a vulnerability.scan execution: an SBOM is made once per image ID and platform (docker save, then Trivy), agent servers with -host-root also send their package databases for a host SBOM, and every SBOM is matched against the advisory database. host=true reports servers without an agent as failures."},
	{"POST", "/api/vulnerabilities/refresh", "Refresh the advisory database", "", "Job", "admin", 202, "Queues a vulnerability.refresh execution: downloads the database (from dbRepository when set), then matches every stored SBOM again, so new advisories show without scanning servers."},
	{"POST", "/api/vulnerabilities/database", "Upload an advisory database", "DatabaseArchive", "Job", "admin", 202, "For offline installations: the request body is Trivy's db.tar.gz (trivy.db and metadata.json, from the ghcr.io/aquasecurity/trivy-db:2 artifact), up to 4 GiB. It replaces the database, then queues a rescan of every SBOM. 400 when the archive is not a Trivy database."},
	{"GET", "/api/vulnerabilities/findings", "List findings", "", "FindingPage", "user", 200, "Most severe first. Query: state open (default; not resolved or disputed), uncertain, disputed, resolved or all; severity (comma-separated); environment; artifact; fixable=true; ingress public (unauthenticated or authenticated), unauthenticated, authenticated or private, from Pangolin evidence for the workloads using it; q (advisory, alias, package or SBOM name); limit (1–500, default 100) and offset. Each finding lists the resources using its SBOM. image (repeatable) keeps findings in those image references."},
	{"GET", "/api/vulnerabilities/findings/{id}", "Read a finding", "", "FindingDetail", "user", 200, "Adds each scanner's evidence (scanner and adapter version, advisory database, status, fixed version, severity, data source) and the history: detected, changed, resolved, reopened, disputed."},
	{"PUT", "/api/vulnerabilities/findings/{id}/dispute", "Dispute a finding", "Dispute", "OK", "admin", 200, "disputed=true with a note marks it disputed (such as a false positive); it keeps its evidence and leaves the open counts. disputed=false withdraws the dispute. Recorded in its history and audited."},
	{"POST", "/api/vulnerabilities/sboms", "Import an SBOM", "SBOMImport", "Job", "admin", 202, "content is a CycloneDX or SPDX JSON SBOM (up to 32 MiB), kept by its content hash, then scanned in a queued vulnerability.rescan execution."},
	{"GET", "/api/vulnerabilities/artifacts/{id}", "Read an SBOM", "", "ArtifactDetail", "user", 200, "The SBOM's identity (image ID and platform, server, or content hash), digests, components, operating system, coverage and notes, where it is used, and its last 50 scans."},
	{"GET", "/api/vulnerabilities/artifacts/{id}/sbom", "Download an SBOM", "", "SBOMDocument", "user", 200, "format cyclonedx (default for generated SBOMs) or spdx (converted by Trivy); imported SBOMs download in their own format."},
	{"DELETE", "/api/vulnerabilities/artifacts/{id}", "Delete an SBOM", "", "OK", "admin", 200, "Deletes the SBOM with its findings and history. An image or server still in use gets a new SBOM at its next scan."},
	{"GET", "/api/vulnerabilities/policy", "Read the vulnerability policy", "", "VulnerabilityPolicy", "user", 200, "Server criticality, remediation targets in days per priority, threat intelligence feeds, whether exceptions need a second approver, and the build and deployment gates."},
	{"PUT", "/api/vulnerabilities/policy", "Save the vulnerability policy", "VulnerabilityPolicy", "VulnerabilityPolicy", "admin", 200, "criticality maps environment IDs to low, medium, high or critical (medium when unset). sla gives days to remediate for P1–P4 (1–3650). gate.deployments and gate.builds are off, warn or block; gate.priority blocks findings at or above P1–P4; gate.kev blocks known exploited ones; gate.stale, gate.unsupported and gate.failed (allow, warn or block) handle images whose scan is stale, unsupported or impossible. Recomputes priorities and due dates. Shares the settings version."},
	{"POST", "/api/vulnerabilities/intel/refresh", "Refresh exploitation data", "", "Job", "admin", 202, "Queues a vulnerability.intel execution: downloads the CISA Known Exploited Vulnerabilities catalog and FIRST EPSS scores from the policy's feeds, then recomputes priorities and re-evaluates exceptions. Also runs daily when automatic downloads are on."},
	{"POST", "/api/vulnerabilities/intel", "Upload exploitation data", "IntelFile", "IntelLoaded", "admin", 200, "For offline installations: query feed=kev with CISA's JSON catalog as the body, or feed=epss with the EPSS CSV (gzip compressed or not), up to 128 MiB. Replaces that feed, then recomputes priorities."},
	{"PUT", "/api/vulnerabilities/findings/{id}/workflow", "Update a finding's workflow", "WorkflowUpdate", "OK", "operator", 200, "state is new, investigating, fix_pending, mitigated (needs a note describing the mitigation) or verified (only once a scan no longer reports it); accepted comes from an approved risk acceptance. ownerId assigns an active user ('' clears it). dueAt sets a due date; resetDue returns it to the priority's remediation target. Recorded in the finding's history."},
	{"GET", "/api/vulnerabilities/exceptions", "List exceptions", "", "VulnerabilityException[]", "user", 200, "Risk acceptances, suppressions and gate exceptions, pending first, with their scope, justification, requester, decision, expiry, the findings they cover now, what they were approved for (snapshot) and why they need review when covered findings changed."},
	{"POST", "/api/vulnerabilities/exceptions", "Request an exception", "ExceptionRequest", "IDResponse", "operator", 200, "kind accept (risk accepted) or suppress (not applicable) needs an advisory, optionally a package, scoped to all, an environment or an artifact (scopeId). kind gate lets deployments to an environment or of an image (artifact) through the gate. justification up to 2000 characters; expiresAt within a year. Takes effect once an administrator approves it. A restrict-network mitigation may add containment {connectionId, resourceId, restriction block or sign-in, roleIds}: that Pangolin resource is restricted from approval until the mitigation ends or, with restoreWhen fixed, until rescans resolve its findings, and WeManageIt's publishing, blueprints and changes leave it alone meanwhile. Resources configured by Compose labels cannot be contained."},
	{"PUT", "/api/vulnerabilities/exceptions/{id}/decision", "Approve or reject an exception", "ExceptionDecision", "ExceptionStatus", "admin", 200, "Approving records the matching findings' versions, fixed versions, highest severity and exploitation as the exception's snapshot; findings that later differ are no longer covered. With secondApprover in the policy, nobody approves their own request. 400 when no finding matches. Approving a mitigation with a Pangolin containment applies it first (recording the policy it replaces); 502 leaves the mitigation pending when Pangolin refuses."},
	{"DELETE", "/api/vulnerabilities/exceptions/{id}", "Revoke an exception", "", "OK", "operator", 200, "Administrators revoke approved or pending exceptions; operators withdraw their own pending requests. Covered findings become open again."},
	{"GET", "/api/vulnerabilities/gate", "List gate decisions", "", "GateDecision[]", "user", 200, "The last decisions (limit 1–500, default 100), newest first: build or deployment, server, subject, execution, passed, warned or blocked, the reasons and the exceptions used. Every decision is also audited."},
	{"GET", "/api/vulnerabilities/plans", "List remediation plans", "", "RemediationPlan[]", "user", 200, "Newest first, with their items and review."},
	{"POST", "/api/vulnerabilities/plans", "Generate a remediation plan", "PlanRequest", "RemediationPlan", "operator", 200, "Groups the open findings matching filter (environment, artifact, priority, severity) into steps: upgrade-packages on servers with a suggested command, use-fixed-image when a newer scanned image of the repository no longer has them, rebuild with a saved build of the repository, rebuild-image, mitigated (recorded mitigations) and no-fix (no fixed version exists). Saved as a draft."},
	{"GET", "/api/vulnerabilities/plans/{id}", "Read a remediation plan", "", "RemediationPlan", "user", 200, ""},
	{"PUT", "/api/vulnerabilities/plans/{id}/review", "Review a remediation plan", "PlanReview", "OK", "admin", 200, "Marks a draft reviewed, with an optional note."},
	{"DELETE", "/api/vulnerabilities/plans/{id}", "Delete a remediation plan", "", "OK", "admin", 200, ""},
	{"POST", "/api/vulnerabilities/plans/{id}/runs", "Run a remediation plan", "RunRequest", "Job", "admin", 202, "Runs a reviewed plan: when now (202 Job; 409 outside the maintenance windows when they are required, unless override gives a reason) or window (200 with the scheduled run, started when the next window opens). Each step needs a recent backup of its servers (backup gate), runs package upgrades through the agent (-os-updates), builds and redeploys, or a Procedure mapped to its step number, then checks the workloads are healthy, rolls images back when they are not, rescans and marks the findings that are gone verified. The first step is a canary; the rest run in batches and stop after the failure limit."},
	{"GET", "/api/vulnerabilities/runs", "List remediation runs", "", "RemediationRun[]", "user", 200, "Newest first; plan filters by plan. Each run lists its steps with before and after evidence, backups, rollback conditions and results."},
	{"GET", "/api/vulnerabilities/runs/{id}", "Read a remediation run", "", "RemediationRun", "user", 200, ""},
	{"DELETE", "/api/vulnerabilities/runs/{id}", "Cancel a scheduled remediation run", "", "OK", "admin", 200, "Only runs still waiting for their window; cancel a running one from its execution."},
	{"GET", "/api/vulnerabilities/reports", "List sent reports", "", "ReportDelivery[]", "user", 200, "Reports sent to the Alerters, newest first."},
	{"GET", "/api/vulnerabilities/reports/{kind}", "Read a report", "", "VulnerabilityReport", "user", 200, "kind is summary, vulnerabilities, sboms, backups (operators and administrators) or remediation. format json (default), csv (the table) or md. Every report has evidence freshness (advisory database, KEV, EPSS, last scan per server), unresolved risk (open by priority, exploited, overdue, accepted, mitigated with residual risk, suppressed, exceptions expiring) and recovery readiness per server. Limited to the servers the user may see; audited."},
	{"POST", "/api/vulnerabilities/reports/{kind}/send", "Send a report to the Alerters", "", "ReportSent", "admin", 200, "Delivers the report in Markdown as a vulnerability_report alert to the Alerters that select that type. The weekly summary is sent the same way when scheduled."},
	{"GET", "/api/vulnerabilities/drafts", "List AI drafts", "", "AIDraft[]", "operator", 200, "AI-written drafts, newest first (subject filters), with the evidence each was grounded in and its review."},
	{"POST", "/api/vulnerabilities/drafts", "Ask for an AI draft", "DraftRequest", "Job", "operator", 202, "kind weekly, triage (subject is a finding), update-risk or runbook (subject is a plan). Needs AI turned on with an API key in the policy, and access to every server. The evidence is built from findings, plans, coverage and readiness only, with credentials removed, and sent to the Claude API in a vulnerability.ai execution. Drafts are advice to review; nothing runs from them."},
	{"PUT", "/api/vulnerabilities/drafts/{id}/review", "Review an AI draft", "DraftReview", "ExceptionStatus", "admin", 200, "approve marks it reviewed; otherwise rejected. Audited."},
	{"GET", "/api/alert-deliveries", "List alert deliveries", "", "AlertDeliveries", "admin", 200, "state unsent (default: pending, failed and exhausted), pending, failed (retrying with exponential backoff from 30 seconds, doubling up to an hour), exhausted (all 8 attempts failed) or sent; newest 200, with the count of each unsent state."},
	{"POST", "/api/alert-deliveries/{id}/retry", "Retry an alert delivery", "", "OK", "admin", 200, "A failed or exhausted delivery is sent again now with a fresh set of attempts; 409 otherwise."},
	{"GET", "/api/notifications", "Read your notification inbox", "", "Inbox", "user", 200, "Your notifications of alerts opened or resolved, newest first, with the unread count. unread=true lists only unread ones; limit 0–200 (default 30)."},
	{"POST", "/api/notifications/{id}/read", "Mark a notification read", "", "OK", "user", 200, "Yours only; 404 otherwise."},
	{"POST", "/api/notifications/read", "Mark all your notifications read", "", "ReadCount", "user", 200, ""},
	{"GET", "/api/notifications/settings", "Read your notification settings", "", "InboxSettings", "user", 200, "minLevel (default warning) and types (empty: every type) of the alerts that reach your inbox."},
	{"PUT", "/api/notifications/settings", "Save your notification settings", "InboxSettings", "InboxSettings", "user", 200, "minLevel info, warning or critical; types from the alert types."},
	{"GET", "/api/alerts", "List alerts", "", "Alert[]", "user", 200, "Open alerts first, then the most recent, with their deliveries. state=open returns only open alerts; limit 1–1000 (default 200). Image updates are one-time events recorded as already resolved."},
	{"POST", "/api/alerts/{id}/resolve", "Resolve an alert", "", "OK", "operator", 200, "Closes an open alert and notifies Alerters that send resolutions. A condition that persists opens a new alert at the next check."},
	{"GET", "/api/alerters", "List Alerters", "", "Alerter[]", "admin", 200, "Secret destination fields are never returned; configured lists those that are set."},
	{"POST", "/api/alerters", "Create an Alerter", "AlerterInput", "Alerter", "admin", 200, "kind is slack (also Mattermost), discord, telegram, ntfy, gotify, apprise, email or webhook. Empty types selects every alert type; minLevel is info, warning or critical; allow and block list environments and stacks by ID, and containers as <environment ID>/<name>."},
	{"PUT", "/api/alerters/{id}", "Update an Alerter", "AlerterInput", "Alerter", "admin", 200, "Current version required. Empty secret fields keep their saved values while the kind is unchanged."},
	{"DELETE", "/api/alerters/{id}", "Delete an Alerter", "", "OK", "admin", 200, "Also removes its delivery history."},
	{"POST", "/api/alerters/{id}/test", "Send a test notification", "", "OK", "admin", 200, "Sends immediately; 502 reports the destination's error."},
	{"GET", "/api/audit", "Read activity history", "", "AuditEvent[]", "admin", 200, "Newest first, 200 per page. before=<id> continues after the last entry shown."},
	{"GET", "/api/resources", "List resources", "", "ResourcePage", "user", 200, "The catalog of environments, stacks, repositories, resource syncs, GitOps automations, procedures, Actions, schedules, registries and Git webhooks with their tags, descriptions and quick links. Viewers and operators see environments only. Filter with kind, tag and q (name, context, description, tags, links); sort name, kind or context; order asc or desc; limit 1–500 (default 50); offset. kinds counts matches per kind; tags lists every tag in use."},
	{"PUT", "/api/resources/{kind}/{id}", "Update resource details", "ResourceDetails", "ResourceDetails", "admin", 200, "Replaces the description (500 characters), tags (20 of 40 characters) and quick links (10 http or https addresses). Environment tags are the same tags servers and onboarding keys use."},
	{"GET", "/api/search", "Search the workspace", "", "SearchResults", "user", 200, "q of 2–100 characters. Matches resources by name, context, description, tags and links, Compose services by name or image (administrators), websites the caller can open by name, domain or repository (kind website), and containers by name or image across Docker environments (4 second deadline; slow engines are listed in unreachable). Up to 20 matches per group."},
	{"GET", "/api/summary", "Read the dashboard summary", "", "Summary", "user", 200, "Environment, server and open alert counts for everyone. Administrators also get backups (enabled policies, those needing attention, those failing), executions (running, queued; failed and succeeded in the last 24 hours), GitOps automations failing or waiting, enabled schedules with failed or blocked runs in the last 24 hours, and servers whose certificates expire within 14 days."},
	{"GET", "/api/attention", "Read what needs attention", "", "Attention", "user", 200, "The dashboard's attention queue: open warning and critical alerts, approvals the caller may answer, and the caller's actionable vulnerabilities (P1 and P2, known exploited, overdue); administrators also get failed executions in the last 24 hours and server certificates expiring within 14 days. Critical items first, then newest. Each item names the page and resource where it is handled. unavailable lists sources that could not be read."},
	{"GET", "/api/openapi.json", "Download the OpenAPI specification", "", "OpenAPI", "user", 200, "OpenAPI 3.1.0 contract for this checkout's management HTTP API. Agent transport and signed provider webhooks are separate protocols documented in AGENT-SETUP.md, GIT.md and PROCEDURES.md."},
	{"GET", "/api/ws", "Open the WebSocket API", "", "", "user", 101, "Requires wmi.v1 subprotocol. JSON request/response and job snapshot subscriptions; same role checks as HTTP. Cookie clients must send matching Origin. Machine clients use Authorization: Bearer. Query-string credentials are rejected. One subscription per connection; four connections per user, 64 per server; 15-minute lifetime, 2 MiB frames. Reconnect and read current state; never automatically retry mutations."},
}

func Specification() schema {
	s := schemas()
	paths := schema{}
	for _, r := range catalog {
		item, ok := paths[r.path].(schema)
		if !ok {
			item = schema{}
			paths[r.path] = item
		}
		parts := strings.Split(strings.TrimPrefix(r.path, "/api/"), "/")
		op := schema{"summary": r.title, "operationId": operationID(r.method, r.path), "tags": []string{parts[0]}, "description": r.note, "x-access": r.access}
		security := []schema{{"session": []string{}}, {"apiKey": []string{}}}
		if r.access == "public" {
			security = []schema{}
		} else if strings.HasPrefix(r.access, "session") {
			security = []schema{{"session": []string{}}}
		}
		op["security"] = security
		params := []schema{}
		for _, p := range strings.Split(r.path, "/") {
			if strings.HasPrefix(p, "{") {
				name := strings.Trim(p, "{}")
				ps := schema{"type": "string", "minLength": 1}
				if name == "kind" {
					ps["enum"] = []string{"repository", "sync"}
					if strings.HasPrefix(r.path, "/api/resources/") {
						ps["enum"] = resources.Kinds
					}
				}
				if name == "action" {
					switch {
					case strings.Contains(r.path, "/containers/"):
						ps["enum"] = []string{"start", "stop", "restart", "pause", "unpause", "remove"}
					case strings.Contains(r.path, "/networks/"):
						ps["enum"] = []string{"connect", "disconnect"}
					case strings.Contains(r.path, "/checkouts/"):
						ps["enum"] = []string{"pull", "run", "remove"}
					case strings.Contains(r.path, "/stacks/"):
						ps["enum"] = []string{"validate", "deploy", "create", "start", "stop", "down"}
					default:
						ps["enum"] = []string{"sync", "deploy"}
					}
				}
				params = append(params, schema{"name": name, "in": "path", "required": true, "schema": ps})
			}
		}
		if r.method != "GET" {
			params = append(params, schema{"name": "X-WMI-Request", "in": "header", "required": true, "schema": schema{"type": "string", "const": "1"}, "description": "Request protection header required for all API mutations."})
		}
		if r.path == "/api/monitoring/history" {
			params = append(params, schema{"name": "range", "in": "query", "schema": schema{"type": "string", "enum": []string{"1h", "6h", "24h", "7d", "30d"}, "default": "24h"}})
			params = append(params, schema{"name": "environment", "in": "query", "schema": schema{"type": "string", "format": "uuid"}, "description": "Only this server's series."})
		}
		if r.path == "/api/registries/{id}/tags" {
			params = append(params, schema{"name": "repository", "in": "query", "required": true, "schema": schema{"type": "string", "maxLength": 255}, "description": "Repository path, such as team/app."})
		}
		if r.path == "/api/websites/sites/{id}/report" {
			params = append(params, schema{"name": "refresh", "in": "query", "schema": schema{"type": "string", "enum": []string{"1"}}, "description": "1 rebuilds the report for the branch head."})
		}
		if r.path == "/api/websites/sites/{id}/code/file" {
			params = append(params, schema{"name": "path", "in": "query", "required": true, "schema": schema{"type": "string", "maxLength": 1024}, "description": "The file's repository path, such as src/app/components/Home.tsx."})
		}
		if r.path == "/api/websites/sites/{id}/assets/file" {
			params = append(params, schema{"name": "path", "in": "query", "required": true, "schema": schema{"type": "string", "maxLength": 1024}, "description": "The image's repository path, such as public/images/games/arkevolved.png."})
			if r.method == "GET" {
				params = append(params, schema{"name": "draft", "in": "query", "schema": schema{"type": "string", "enum": []string{"1"}}, "description": "1 serves the draft's replacement when there is one."})
			}
		}
		if r.path == "/api/audit" {
			params = append(params, schema{"name": "before", "in": "query", "schema": schema{"type": "integer", "minimum": 1}})
		}
		if r.path == "/api/search" {
			params = append(params, schema{"name": "q", "in": "query", "required": true, "schema": schema{"type": "string", "minLength": 2, "maxLength": 100}})
		}
		if sorts := map[string][]string{"/api/resources": {"name", "kind", "context"}, "/api/environments/{id}/containers/page": {"name", "image", "state", "created"}}[r.path]; sorts != nil {
			maximum := 200
			if r.path == "/api/resources" {
				maximum = 500
				params = append(params, schema{"name": "kind", "in": "query", "schema": schema{"type": "string", "enum": resources.Kinds}}, schema{"name": "tag", "in": "query", "schema": schema{"type": "string", "maxLength": 40}})
			} else {
				params = append(params, schema{"name": "state", "in": "query", "schema": schema{"type": "string", "description": "A Docker container state, such as running or exited."}})
			}
			params = append(params, schema{"name": "q", "in": "query", "schema": schema{"type": "string", "maxLength": 100}}, schema{"name": "sort", "in": "query", "schema": schema{"type": "string", "enum": sorts, "default": sorts[0]}},
				schema{"name": "order", "in": "query", "schema": schema{"type": "string", "enum": []string{"asc", "desc"}, "default": "asc"}},
				schema{"name": "limit", "in": "query", "schema": schema{"type": "integer", "minimum": 1, "maximum": maximum, "default": 50}}, schema{"name": "offset", "in": "query", "schema": schema{"type": "integer", "minimum": 0, "default": 0}})
		}
		if r.path == "/api/jobs" {
			params = append(params, schema{"name": "before", "in": "query", "schema": schema{"type": "integer", "minimum": 1}}, schema{"name": "state", "in": "query", "schema": schema{"type": "string", "enum": []string{"pending", "running", "succeeded", "failed", "cancelled"}}})
			for _, p := range []string{"kind", "resource", "tag", "actor", "resolved", "from", "to", "q"} {
				params = append(params, schema{"name": p, "in": "query", "schema": schema{"type": "string"}})
			}
		}
		if strings.HasSuffix(r.path, "/host/files") || strings.HasSuffix(r.path, "/host/files/content") {
			params = append(params, schema{"name": "path", "in": "query", "required": strings.HasSuffix(r.path, "/content"), "description": "Absolute host path; listings default to /.", "schema": schema{"type": "string", "pattern": "^/", "maxLength": 4096}})
		}
		if strings.HasSuffix(r.path, "/logs") {
			params = append(params, schema{"name": "tail", "in": "query", "schema": schema{"type": "integer", "minimum": 1, "maximum": 10000, "default": 500}},
				schema{"name": "since", "in": "query", "description": "A duration before now (15m, 2h, 7d) or an RFC 3339 time.", "schema": schema{"type": "string"}},
				schema{"name": "until", "in": "query", "description": "A duration before now or an RFC 3339 time.", "schema": schema{"type": "string"}},
				schema{"name": "stream", "in": "query", "schema": schema{"type": "string", "enum": []string{"both", "stdout", "stderr"}, "default": "both"}},
				schema{"name": "timestamps", "in": "query", "schema": schema{"type": "boolean", "default": true}},
				schema{"name": "q", "in": "query", "description": "Keep lines containing this text.", "schema": schema{"type": "string", "maxLength": 500}},
				schema{"name": "regex", "in": "query", "description": "Treat q as a regular expression (RE2 syntax).", "schema": schema{"type": "boolean"}},
				schema{"name": "ignoreCase", "in": "query", "schema": schema{"type": "boolean"}},
				schema{"name": "invert", "in": "query", "description": "Keep the lines that do not match.", "schema": schema{"type": "boolean"}})
			if strings.HasPrefix(r.path, "/api/stacks/") {
				params = append(params, schema{"name": "service", "in": "query", "description": "One service; all by default.", "schema": schema{"type": "string"}})
			}
		}
		if strings.HasSuffix(r.path, "/containers/{container}/inspect") {
			params = append(params, schema{"name": "reveal", "in": "query", "description": "Show environment values (administrators; audited).", "schema": schema{"type": "boolean"}})
		}
		if r.path == "/api/alerts" {
			params = append(params, schema{"name": "state", "in": "query", "schema": schema{"type": "string", "enum": []string{"all", "open"}, "default": "all"}}, schema{"name": "limit", "in": "query", "schema": schema{"type": "integer", "minimum": 1, "maximum": 1000, "default": 200}})
		}
		if r.input == "PasskeyFinish" {
			params = append(params, schema{"name": "X-WMI-Challenge", "in": "header", "required": true, "schema": schema{"type": "string"}})
		}
		if r.status == 101 {
			protocol := "wmi.v1"
			if strings.HasSuffix(r.path, "/attach") {
				protocol = "wmi.terminal.v1"
			}
			params = append(params, schema{"name": "Sec-WebSocket-Protocol", "in": "header", "required": true, "schema": schema{"type": "string", "const": protocol}})
		}
		if r.path == "/api/ws" {
			op["x-websocket"] = schema{"request": ref("WebSocketMessage"), "response": ref("WebSocketReply"), "documentation": "docs/API-INTEGRATION.md"}
		}
		op["parameters"] = params
		if r.input != "" {
			op["requestBody"] = schema{"required": !(r.input == "StackRun" || r.input == "CheckoutRun" || r.input == "ImageUpdateCheck"), "content": schema{"application/json": schema{"schema": ref(r.input)}}}
			if r.input == "DatabaseArchive" || r.input == "CodebaseArchive" {
				op["requestBody"] = schema{"required": true, "content": schema{"application/gzip": schema{"schema": ref(r.input)}}}
			}
			if r.input == "WebsiteImage" {
				op["requestBody"] = schema{"required": true, "content": schema{"image/*": schema{"schema": ref(r.input)}}}
			}
			if r.input == "IntelFile" {
				op["requestBody"] = schema{"required": true, "content": schema{"application/octet-stream": schema{"schema": ref(r.input)}}}
			}
		}
		responses := schema{}
		if r.status == 101 {
			responses["101"] = schema{"description": "WebSocket upgrade; subsequent JSON frames follow WebSocketMessage and WebSocketReply."}
		} else {
			out := ref(r.output)
			if strings.HasSuffix(r.output, "[]") {
				out = array(ref(strings.TrimSuffix(r.output, "[]")))
			}
			success := schema{"description": "Success", "content": schema{"application/json": schema{"schema": out}}}
			if r.output == "EventStream" {
				success["content"] = schema{"text/event-stream": schema{"schema": schema{"type": "string"}}}
			}
			if r.output == "WebsiteImageFile" {
				success["content"] = schema{"image/*": schema{"schema": ref(r.output)}}
			}
			if r.output == "File" {
				success["content"] = schema{"application/gzip": schema{"schema": schema{"type": "string", "contentMediaType": "application/gzip"}}}
			}
			if r.status == 202 {
				success["description"] = "Accepted, not completed. Poll Location or subscribe to the job; never blindly retry."
				success["headers"] = schema{"Location": schema{"description": "Job status URL", "schema": schema{"type": "string"}}}
			}
			responses[fmtStatus(r.status)] = success
		}
		if r.path == "/api/auth/login" || strings.HasSuffix(r.path, "/login") {
			responses["202"] = schema{"description": "Primary proof accepted; second factor required", "content": schema{"application/json": schema{"schema": ref("Challenge")}}}
		}
		for _, status := range []string{"400", "401", "403", "404", "409", "429", "500", "502", "503"} {
			responses[status] = schema{"description": errorDescription(status), "content": schema{"application/json": schema{"schema": ref("Error")}}}
		}
		op["responses"] = responses
		item[strings.ToLower(r.method)] = op
	}
	return schema{"openapi": "3.1.0", "info": schema{"title": "WeManageIt management API", "version": "1.0.0", "description": "Management API for implemented modules. Cookies and role-capped bearer API keys are supported. Identity/security requires browser sessions; sensitive changes require recent sign-in. All mutations require X-WMI-Request: 1. Browser Origin must match Host. 202 means queued; inspect the job before retrying after network failure. Resource versions and container revisions guard stale edits. This contract describes WeManageIt, not upstream Komodo or Portainer wire compatibility. The existing /api prefix is retained; additive fields may be introduced."}, "servers": []schema{{"url": "/"}}, "paths": paths, "components": schema{"securitySchemes": schema{"session": schema{"type": "apiKey", "in": "cookie", "name": "wmi_session"}, "apiKey": schema{"type": "http", "scheme": "bearer", "bearerFormat": "wmi_ API key"}}, "schemas": s}}
}
func operationID(method, path string) string {
	return strings.ToLower(method) + regexp.MustCompile(`[^a-zA-Z0-9]+`).ReplaceAllString(path, "_")
}
func fmtStatus(n int) string {
	switch n {
	case 201:
		return "201"
	case 202:
		return "202"
	default:
		return "200"
	}
}
func errorDescription(s string) string {
	return map[string]string{"400": "Invalid input", "401": "Authentication required or expired", "403": "Role, recent sign-in or request protection denied", "404": "Resource unavailable", "409": "Stale version, resource busy or state conflict", "429": "Rate or connection limit exceeded", "500": "Internal operation failed", "502": "Upstream engine or provider failed", "503": "Storage or service unavailable"}[s]
}

func schemas() schema {
	s := schema{
		"Error": required(fields("error"), "error"), "OK": fields("ok:bool"), "ID": fields("id"), "Version": required(fields("version:int"), "version"), "IDVersion": fields("id version:int"), "Secret": fields("secret path"), "NewKey": fields("id key"), "URL": fields("url"), "Name": required(fields("name"), "name"),
		"Timestamp": schema{"type": "string", "format": "date-time"},
		"User":      typed(platform.User{}), "Credentials": required(fields("username password"), "username", "password"), "Setup": required(fields("username password setupToken"), "username", "password", "setupToken"), "CreateUser": required(fields("username password role"), "username", "password", "role"), "Password": required(fields("current password"), "password"),
		"AuthStatus": fields("setupRequired:bool registration:bool approval:bool providers:object"), "Registration": fields("pending:bool message"), "Challenge": fields("mfaRequired:bool totp:bool passkey:bool"), "Code": required(fields("code"), "code"), "TOTPFinish": required(fields("challenge code"), "challenge", "code"), "TOTPEnrollment": fields("challenge secret uri"), "RecoveryCodes": fields("recoveryCodes:strings"), "PasskeyOptions": fields("challenge options:object"), "PasskeyFinish": schema{"type": "object", "description": "WebAuthn PublicKeyCredential JSON. Supply the ceremony challenge in X-WMI-Challenge.", "properties": schema{"id": schema{"type": "string"}, "rawId": schema{"type": "string"}, "type": schema{"type": "string", "const": "public-key"}, "response": schema{"type": "object", "additionalProperties": true}, "clientExtensionResults": schema{"type": "object", "additionalProperties": true}}, "required": []string{"id", "rawId", "type", "response"}, "additionalProperties": true},
		"SecurityInfo": fields("localPassword:bool totp:bool passkey:bool recoveryRemaining:int passkeys:object identities:object providers:object"), "APIKey": fields("id name role expiresAt lastUsed"), "NewAPIKey": required(fields("name role days:int"), "name", "role", "days"), "AccountStatus": required(fields("status"), "status"), "AuthUser": fields("id username role status"), "AuthSettings": typed(auth.AuthSettings{}), "Provider": typed(auth.Provider{}), "DirectorySync": fields("accounts:int"),
		"Environment": typed(environments.Environment{}), "KubernetesOverview": typed(kubernetes.Overview{}), "KubeContext": typed(kubernetes.Context{}), "KubeconfigInput": required(fields("kubeconfig"), "kubeconfig"), "KubeconfigImport": required(fields("name kubeconfig context tags:strings"), "kubeconfig"), "EnvironmentInput": typed(environments.Input{}), "Health": fields("name version os cpus:int memory:int containers:int running:int"), "ContainerInput": typed(containers.CreateInput{}), "ContainerDefinition": fields("input:ContainerInput revision"), "ContainerReplacement": required(fields("input:ContainerInput revision confirm:bool"), "input", "revision", "confirm"), "ImagePull": required(fields("image"), "image"), "Logs": typed(containers.Logs{}), "ExecInput": typed(containers.ExecInput{}),
		"BackupOverview": typed(backups.Overview{}), "BackupSettings": required(typed(backups.Settings{}), "retention", "version"), "File": schema{"type": "string", "contentMediaType": "application/gzip"}, "PEMFile": schema{"type": "string", "contentMediaType": "application/x-pem-file"},
		"TLSStatus": typed(certificates.Status{}), "TLSUpload": required(typed(certificates.Upload{}), "certificate", "key", "version"), "TLSGenerate": required(typed(certificates.Generate{}), "hostnames", "version"), "EnvironmentSecurity": typed(environments.Security{}),
		"BackupRepository": typed(backuppolicies.Repository{}), "BackupRecoveryPoints": typed(backuppolicies.RecoveryPoints{}), "BackupHolds": array(typed(backuppolicies.Hold{})), "BackupReplication": typed(backuppolicies.Replication{}), "BackupHoldInput": required(fields("reason expiresAt"), "reason"), "Held": fields("held:bool"), "BackupRetentionPreviewInput": fields("retention:object"), "BackupRetentionPreview": typed(backuppolicies.RetentionPreview{}), "BackupRepositoryInput": required(typed(backuppolicies.RepositoryInput{}), "name"), "BackupRepositoryTest": required(typed(backuppolicies.TestInput{}), "environmentId"), "BackupRepositoryCheck": typed(backuppolicies.RepositoryCheck{}), "BackupRepositoryImport": required(typed(backuppolicies.ImportInput{}), "environmentId"), "BackupImportResult": typed(backuppolicies.ImportResult{}), "BackupMaintenance": required(typed(backuppolicies.MaintenanceInput{}), "environmentId"), "BackupRestore": required(typed(backuppolicies.RestoreInput{}), "environmentId", "target"), "BackupQueueSettings": required(typed(backuppolicies.QueueSettings{}), "deadlineSeconds", "version"), "BackupSyncResult": typed(backuppolicies.SyncResult{}), "BackupSnapshotPage": typed(backuppolicies.SnapshotPage{}), "BackupRepositorySaved": fields("id version:int reattached:int"), "BackupDashboard": typed(backuppolicies.Dashboard{}), "BackupCoverage": typed(backuppolicies.Coverage{}), "BackupGate": required(typed(backuppolicies.GateSettings{}), "mode", "maxAgeHours", "copies", "verifyDays", "version"), "BackupGateInput": required(typed(backuppolicies.GateInput{}), "environmentId", "kind"), "BackupGateResult": typed(backuppolicies.GateResult{}), "BackupRepositoryKeys": typed(backuppolicies.RepositoryKeys{}), "BackupKeyRotation": required(typed(backuppolicies.KeyRotation{}), "environmentId"), "BackupKeyRotated": typed(backuppolicies.KeyRotated{}), "BackupKeyServer": required(fields("environmentId"), "environmentId"), "BackupKeysResult": typed(agentprotocol.BackupKeysResult{}), "BackupKeyReveal": required(fields("reason"), "reason"), "BackupKeyRevealed": fields("repository password version:int"), "Inbox": typed(alerts.Inbox{}), "AlertDeliveries": typed(alerts.DeliveryList{}), "InboxSettings": required(typed(alerts.InboxSettings{}), "minLevel"), "ReadCount": fields("read:int"), "BackupHealthcheck": typed(backuppolicies.Healthcheck{}), "BackupHealthcheckInput": required(typed(backuppolicies.HealthcheckInput{}), "url"), "PasswordResetRequest": required(fields("account"), "account"), "PasswordResetConfirm": required(fields("token password"), "token", "password"), "Message": fields("message"), "Account": typed(auth.Account{}), "EmailInput": fields("email current"), "Email": fields("email"), "MailServer": typed(auth.MailServer{}), "MailServerInput": required(fields("host port:int security username password from clearPassword:bool version:int"), "version"), "MailTest": required(fields("to"), "to"), "PruneCount": fields("pruned:int"), "ProfileInput": fields("displayName"), "Me": typed(auth.Me{}), "MFAResetInput": required(fields("reason"), "reason"), "MFAReset": fields("username removed:int"), "Versions": typed(versions.Overview{}), "Telemetry": typed(versions.TelemetrySettings{}), "TelemetryReport": typed(versions.Report{}), "TelemetryInput": required(fields("enabled:bool collector version:int"), "collector", "version"), "VersionSettings": required(fields("feed autoCheck:bool version:int"), "version"), "BackupLimit": required(typed(backuppolicies.Limit{}), "scope", "target"), "BackupLimits": typed(backuppolicies.LimitList{}), "BackupVerifySchedule": required(typed(backuppolicies.VerifySchedule{}), "schedule"), "BackupListing": typed(backuppolicies.Listing{}), "BackupDownloadInput": required(typed(backuppolicies.DownloadInput{}), "path"), "BackupDownloadTicket": typed(backuppolicies.DownloadTicket{}), "BackupRestorePlanInput": required(typed(backuppolicies.RestorePlanInput{}), "snapshotId", "destination"), "BackupRestorePlan": typed(backuppolicies.RestorePlan{}), "BackupRunPlan": required(typed(backuppolicies.RunPlanInput{}), "digest"), "BackupRestoreTestInput": typed(backuppolicies.RestoreTestInput{}), "BackupRestoreTest": typed(backuppolicies.RestoreTest{}), "BackupRemoveRecord": required(typed(backuppolicies.RemoveRecord{}), "confirm"), "BackupPolicy": typed(backuppolicies.Policy{}), "BackupPolicyDetail": typed(backuppolicies.PolicyDetail{}), "BackupPolicyInput": required(typed(backuppolicies.PolicyInput{}), "name", "environmentId", "sources", "destinations"), "BackupPreviewInput": required(typed(backuppolicies.PreviewInput{}), "environmentId", "sources"), "BackupItem": typed(agentprotocol.BackupItem{}),
		"VulnerabilityOverview": typed(vulnerabilities.Overview{}), "VulnerabilitySettings": required(typed(vulnerabilities.Settings{}), "scope", "maxAgeHours", "version"), "VulnerabilityScanRequest": required(typed(vulnerabilities.ScanRequest{}), "environmentId"),
		"FindingPage": typed(vulnerabilities.FindingPage{}), "FindingDetail": typed(vulnerabilities.FindingDetail{}), "Dispute": required(typed(vulnerabilities.Dispute{}), "disputed"), "SBOMImport": required(typed(vulnerabilities.SBOMImport{}), "name", "content"),
		"VulnerabilityPolicy": required(typed(vulnerabilities.Governance{}), "version"), "IntelFile": schema{"type": "string", "description": "CISA KEV JSON or EPSS CSV."}, "IntelLoaded": fields("loaded"),
		"WorkflowUpdate": typed(vulnerabilities.WorkflowUpdate{}), "VulnerabilityException": typed(vulnerabilities.Exception{}), "ExceptionRequest": required(typed(vulnerabilities.ExceptionRequest{}), "kind", "scope", "justification", "expiresAt"),
		"ExceptionDecision": required(typed(vulnerabilities.Decision{}), "approve"), "ExceptionStatus": fields("status"), "IDResponse": fields("id"), "GateDecision": typed(vulnerabilities.GateDecision{}),
		"RemediationPlan": typed(vulnerabilities.Plan{}), "PlanRequest": required(typed(vulnerabilities.PlanRequest{}), "name"), "PlanReview": typed(vulnerabilities.PlanReview{}),
		"RunRequest": required(typed(vulnerabilities.RunRequest{}), "when"), "RemediationRun": typed(vulnerabilities.Run{}), "ReportDelivery": typed(vulnerabilities.ReportDelivery{}),
		"VulnerabilityReport": typed(vulnerabilities.Report{}), "ReportSent": fields("sent"), "AIDraft": typed(vulnerabilities.Draft{}), "DraftRequest": required(typed(vulnerabilities.DraftRequest{}), "kind"), "DraftReview": required(typed(vulnerabilities.DraftReview{}), "approve"),
		"ArtifactDetail": typed(vulnerabilities.ArtifactDetail{}), "SBOMDocument": schema{"type": "object", "additionalProperties": true, "description": "A CycloneDX or SPDX JSON document."}, "DatabaseArchive": schema{"type": "string", "contentMediaType": "application/gzip", "description": "Trivy's db.tar.gz."},
		"ImportSummary": typed(imports.Summary{}), "Import": typed(imports.Import{}), "ImportSource": required(typed(imports.Source{}), "source"), "ImportMapping": required(typed(imports.Mapping{}), "servers", "version"), "ImportApply": required(typed(imports.Apply{}), "items", "version"),
		"MoveRequest": required(typed(moves.Request{}), "kind", "destination"), "MovePlan": typed(moves.Plan{}),
		"Alert": typed(alerts.Alert{}), "Alerter": typed(alerts.Alerter{}), "AlerterInput": required(typed(alerts.Alerter{}), "name", "kind", "destination"),
		"DockerObject": schema{"type": "object", "additionalProperties": true, "description": "Docker Engine JSON object; extension fields vary by engine version."}, "DockerContainer": schema{"type": "object", "properties": schema{"Id": schema{"type": "string"}, "Names": array(schema{"type": "string"}), "Image": schema{"type": "string"}, "State": schema{"type": "string"}, "Status": schema{"type": "string"}}, "additionalProperties": true},
		"MonitoredServer": typed(monitoring.Server{}), "MetricHistory": typed(monitoring.History{}), "MonitoringAlert": typed(monitoring.Alert{}), "MonitoringSettings": required(typed(monitoring.Settings{}), "intervalSeconds", "retentionDays"), "Thresholds": required(typed(monitoring.Thresholds{}), "cpuWarning", "cpuCritical", "memoryWarning", "memoryCritical", "diskWarning", "diskCritical"),
		"HostDetails": typed(hosts.Details{}), "HostStatus": typed(hostinfo.Status{}), "HostUpdateCheck": typed(agentprotocol.OSUpdateCheck{}), "HostPackagePlan": typed(hosts.PackagePlan{}), "HostPackagePlanInput": typed(hosts.PlanInput{}), "HostPackageRunInput": required(typed(hosts.PackageRunInput{}), "digest"), "HostPackageSettings": typed(hosts.PackageSettings{}), "HostPackageSettingsInput": required(typed(hosts.PackageSettings{}), "rebootMinutes", "version"), "PangolinConnection": typed(pangolin.Connection{}), "PangolinConnectionInput": required(typed(pangolin.ConnectionInput{}), "name", "url", "orgId"), "PangolinTest": typed(pangolin.TestResult{}), "PangolinProfile": typed(pangolin.Profile{}), "PangolinInventory": typed(pangolin.Inventory{}), "PangolinAccess": typed(pangolin.Access{}), "PangolinPublishInput": required(typed(pangolin.PublishInput{}), "environmentId", "port", "siteId"), "PangolinPublishRequest": required(typed(pangolin.PublishRequest{}), "environmentId", "port", "siteId", "hash"), "PangolinUnpublishInput": required(fields("environmentId container service"), "environmentId"), "PangolinPlan": typed(pangolin.Plan{}), "PangolinManaged": typed(pangolin.Managed{}), "PangolinConnector": typed(pangolin.Connector{}), "PangolinChange": typed(pangolin.Change{}), "PangolinContainment": typed(pangolin.Containment{}), "PangolinRecovery": typed(pangolin.Recovery{}), "PangolinProtectInput": required(typed(pangolin.ProtectInput{}), "environmentId", "configPath", "repositoryId"), "PangolinProtection": typed(pangolin.Protection{}), "PangolinExport": typed(pangolin.Export{}), "PangolinEvents": typed(pangolin.EventStatus{}), "PangolinStreamInput": fields("url"), "PangolinRetention": required(fields("retentionDays:int"), "retentionDays"), "PangolinRecoveryInput": required(typed(pangolin.Recovery{}), "connectionId", "name", "resourceId", "spec"), "PangolinChangeInput": required(typed(pangolin.Change{}), "connectionId", "name", "kind", "resourceId", "spec"), "PangolinProvisionInput": required(typed(pangolin.ProvisionInput{}), "name", "environmentId"), "PangolinAdoptInput": required(fields("environmentId container"), "environmentId", "container"), "PangolinRotateInput": required(fields("newtId secret"), "secret"), "PangolinUpdateInput": required(fields("image"), "image"), "PangolinSiteLink": fields("environmentId"), "PangolinTargetLink": fields("environmentId kind resource"), "PangolinOperation": typed(pangolin.Operation{}), "ProxmoxIntegration": typed(proxmox.Integration{}), "PBSServer": typed(pbs.Server{}), "PBSInput": required(typed(pbs.Input{}), "name", "url", "tokenId"), "PBSInventory": typed(pbs.Inventory{}), "ProxmoxInput": required(typed(proxmox.IntegrationInput{}), "name", "url", "tokenId"), "ProxmoxInventory": typed(proxmox.Inventory{}), "ProxmoxUpdatePlan": typed(proxmox.UpdatePlan{}), "KubernetesProtectionPlan": required(typed(kubernetes.ProtectionPlan{}), "name", "namespace", "pvcs", "mode", "keep"), "KubernetesRestoreRequest": typed(kubernetes.RestoreRequest{}), "ProxmoxBackups": typed(proxmox.BackupListing{}), "ProxmoxBackupInput": required(typed(proxmox.BackupInput{}), "vmid", "storage"), "ProxmoxVerifyInput": required(typed(proxmox.VerifyInput{}), "volid", "node", "storage"), "ProxmoxRestoreInput": required(typed(proxmox.RestoreInput{}), "volid", "node", "storage"), "ProxmoxUpdatePlanInput": required(typed(proxmox.UpdatePlanInput{}), "vmid", "method"), "ProxmoxUpdateDecision": required(typed(proxmox.UpdateDecision{}), "approve"), "ProxmoxApproval": fields("approval"), "ProxmoxUpdateRunInput": required(typed(proxmox.UpdateRunInput{}), "digest"), "ProxmoxUpdateSettings": required(typed(proxmox.UpdateSettings{}), "healthSeconds", "rebootMinutes", "version"), "HostSettings": required(typed(hosts.SettingsInput{}), "enabled"), "PCIDevice": typed(hostinfo.PCIDevice{}), "Disk": typed(hostinfo.Disk{}), "HostListing": typed(hostinfo.Listing{}), "HostFile": typed(hostinfo.File{}),
		"Agent": fields("id name tags:strings lastSeen online:bool revoked:bool certificateExpires kind mode checkinSeconds:int snapshotAt asleep:bool"), "AgentWake": fields("ok:bool next"), "AgentInput": required(fields("name tags:strings"), "name"), "AgentKey": fields("id name tags:strings expiresAt maxUses:int uses:int revoked:bool"), "AgentKeyInput": required(fields("name tags:strings days:int maxUses:int"), "name", "days"),
		"Stack": typed(stacks.Stack{}), "Stats": typed(containers.Stats{}), "ContainerStats": typed(containers.ContainerStats{}), "DuplicateInput": required(typed(containers.DuplicateInput{}), "name"), "AzureConnection": typed(aci.Connection{}), "AzureGroup": typed(aci.Group{}), "AzureGroupInput": required(typed(aci.CreateInput{}), "name", "containers"), "AzureLogs": fields("content"), "StackSource": typed(stacks.Source{}), "KubernetesNamespace": typed(kubernetes.Namespace{}), "KubernetesWorkload": typed(kubernetes.WorkloadDetail{}), "KubernetesPod": typed(kubernetes.Pod{}), "ContainerSummary": typed(containers.Summary{}), "StackConfiguration": typed(stacks.Configuration{}), "StackInput": required(fields("environmentId name definition configuration:StackConfiguration version:int import:bool"), "name", "environmentId"), "StackRun": fields("version:int services:strings"), "StackServices": fields("services:object health"), "ComposeService": typed(stacks.Service{}), "ComposeProject": typed(stacks.Project{}), "StackValue": fields("name value secret:bool version:int"), "StackValueInput": required(fields("value secret:bool version:int"), "version"),
		"GitAccount": typed(gitmodule.Account{}), "GitAccountInput": required(fields("name address username token ca"), "name", "address"), "Repository": typed(gitmodule.Repo{}), "GitSnapshot": fields("commit content"),
		"Action": typed(actions.Action{}), "ActionSummary": typed(actions.Summary{}), "ActionRunSummary": typed(actions.Run{}), "ActionInput": required(typed(actions.Input{}), "name", "script"), "ActionRun": required(typed(actions.RunInput{}), "version"), "ActionRuntime": typed(actions.RuntimeInfo{}), "RoleInput": required(fields("role"), "role"), "RoleResult": fields("role source"), "UserAccess": typed(auth.Access{}), "Revoked": fields("revoked:int"), "RoleMapping": typed(auth.RoleMapping{}), "RoleMappingInput": required(typed(auth.MappingInput{}), "providerId", "group", "role"), "MappingSimulation": required(typed(auth.SimulateInput{}), "providerId"), "MappingSimulationResult": typed(auth.Simulation{}), "MappingChange": typed(auth.Affected{}), "Session": typed(auth.SessionInfo{}), "ActionLanguage": typed(actions.Language{}),
		"LocalImage": typed(containers.Image{}), "ImageLayer": typed(containers.Layer{}), "ImageUpdate": typed(containers.ImageUpdate{}), "ImageRemoval": fields("tag force:bool"), "ImageRemovalResult": fields("Untagged Deleted"), "ImagePrune": fields("all:bool"),
		"FleetGroup": typed(fleets.Group{}), "FleetGroupInput": required(typed(fleets.GroupInput{}), "name"), "FleetMember": typed(fleets.Member{}), "FleetAccessInput": schema{"type": "object", "properties": schema{"grants": array(ref("FleetGrant"))}}, "FleetGrant": required(typed(fleets.Grant{}), "userId", "role"), "FleetVariables": schema{"type": "object", "properties": schema{"variables": schema{"type": "object", "additionalProperties": schema{"type": "string"}}}},
		"FleetDeployment": typed(fleets.Deployment{}), "FleetPlan": typed(fleets.FleetPlan{}), "FleetDeployInput": fields("environmentIds:strings redeploy:bool commit"), "FleetStarted": typed(fleets.Started{}),
		"FleetPolicy": typed(fleets.Policy{}), "FleetReport": typed(fleets.Report{}), "FleetFinding": typed(fleets.Finding{}), "FleetRulesTest": schema{"type": "object", "properties": schema{"rules": typed(fleets.Rules{}), "kind": schema{"type": "string", "enum": []string{"compose", "kubernetes"}}, "text": schema{"type": "string"}}}, "FleetRemediation": schema{"type": "object", "properties": schema{"jobs": array(typed(fleets.Target{}))}},
		"FleetEdgeJob": typed(fleets.EdgeJob{}), "FleetEdgeRun": typed(fleets.EdgeRun{}), "FleetCancelled": fields("cancelled:int"),
		"AppTemplate": typed(templates.Template{}), "AppTemplateValues": schema{"type": "object", "properties": schema{"values": schema{"type": "object", "additionalProperties": schema{"type": "string"}}}}, "AppTemplateRendered": fields("definition"), "AppTemplateImport": fields("url json"), "AppTemplateImported": schema{"type": "object", "properties": schema{"imported": schema{"type": "integer"}, "skipped": array(typed(templates.Skipped{}))}},
		"AppCatalog": typed(templates.Catalog{}), "AppDeployInput": required(typed(templates.DeployInput{}), "templateId", "environmentId", "name"), "AppDeployment": typed(templates.Deployment{}), "AppReject": fields("note"),
		"ScriptIsolation":   typed(actions.Isolation{}),
		"ContainerRegistry": typed(registries.Registry{}), "ContainerRegistryInput": required(typed(registries.Input{}), "name", "provider", "address", "username"), "RegistryMessage": fields("message"), "RegistryRepositories": typed(registries.Repositories{}), "RegistryTags": typed(registries.Tags{}),
		"TerminalSession": typed(terminals.Info{}), "TerminalInput": required(typed(terminals.Input{}), "environmentId", "target"), "TerminalCommand": required(typed(terminals.Command{}), "command"), "TerminalResult": typed(terminals.Result{}), "TerminalSettings": required(typed(terminals.Settings{}), "serverEnabled", "containerEnabled", "defaultShell", "idleMinutes"),
		"ImageUpdates": typed(updates.Overview{}), "ImageUpdateSettings": typed(updates.Settings{}), "ImageUpdateSettingsInput": required(fields("enabled:bool intervalMinutes:int notifyUrl clearNotify:bool healthSeconds:int version:int"), "intervalMinutes", "version"), "ImageUpdateDecisionInput": required(fields("decision note"), "decision"), "ImageUpdateDecision": typed(updates.Decision{}), "ImageUpdateCheck": fields("environmentId apply:bool"), "ImageUpdatePolicyInput": required(fields("kind environmentId target excluded:strings"), "kind", "target"), "ImageUpdateApply": required(fields("kind environmentId target"), "kind", "target"),
		"DockerNetwork": typed(containers.Network{}), "NetworkInput": required(typed(containers.NetworkInput{}), "name"), "NetworkCreated": fields("id warning"), "NetworkPrune": fields("removed:strings"), "NetworkConnection": required(typed(containers.NetworkConnection{}), "container"),
		"DockerVolume": typed(containers.Volume{}), "VolumeInput": required(typed(containers.VolumeInput{}), "name"), "VolumePruneInput": fields("all:bool"), "VolumePrune": fields("removed:strings spaceReclaimed:int"), "VolumeAttachment": required(typed(containers.VolumeAttachment{}), "container", "target"),
		"ImageBuild": typed(builds.Build{}), "ImageBuildInput": required(fields("name environmentId builderId source repositoryId branch commit context dockerfile dockerfileContent builder args:object secrets:object labels:object flags:strings preBuild image tags:strings push:bool version:int"), "name", "source", "image"),
		"WebsiteSite": typed(websites.Site{}), "WebsiteSiteInput": required(fields("name domains:strings repositoryId branch contentDir assetDirs:strings environmentId container image version:int"), "name", "repositoryId"), "WebsiteContent": typed(websites.Content{}), "WebsiteAssets": typed(websites.Assets{}), "WebsiteReport": typed(websites.Report{}), "WebsiteExtraction": typed(websites.Extraction{}), "WebsiteExtractionStarted": fields("extraction"), "WebsiteAISettings": typed(websites.AISettings{}), "WebsiteCodeTree": typed(websites.CodeTree{}), "WebsiteCodeSource": typed(websites.CodeSource{}), "WebsiteCodeInput": required(fields("content"), "content"), "WebsiteImage": schema{"type": "string", "contentMediaType": "image/*"}, "WebsiteImageFile": schema{"type": "string", "contentMediaType": "image/*"}, "WebsiteDraft": typed(websites.Draft{}), "WebsiteOperation": required(typed(websites.Operation{}), "op", "path", "pointer"),
		"WebsiteDraftInput": required(schema{"type": "object", "properties": schema{"version": schema{"type": "integer"}, "baseCommit": schema{"type": "string"}, "operations": array(ref("WebsiteOperation"))}, "additionalProperties": false}, "version", "baseCommit", "operations"), "WebsiteRebaseInput": required(fields("version:int"), "version"), "WebsiteReviewInput": required(fields("version:int action note"), "version", "action"),
		"WebsitePublishInput": required(fields("version:int message"), "version", "message"), "WebsitePublished": fields("release"), "WebsiteRelease": typed(websites.Release{}), "WebsiteMember": required(typed(websites.Member{}), "userId", "role"), "WebsiteMembersInput": required(schema{"type": "object", "properties": schema{"members": array(ref("WebsiteMember"))}, "additionalProperties": false}, "members"),
		"Checkout": typed(checkouts.Checkout{}), "CheckoutInput": required(fields("name repositoryId environmentId builderId onClone onPull command env:object version:int"), "name", "repositoryId"), "Builder": typed(builders.Builder{}), "BuilderInput": required(typed(builders.Builder{}), "name", "kind"), "BuilderCheck": fields("ok:bool message"), "CheckoutRun": fields("command"),
		"Procedure": typed(procedures.Procedure{}), "ProcedureTarget": typed(procedures.Target{}), "Schedule": typed(schedules.Schedule{}), "ScheduleInput": required(fields("name procedureId flowId actionId kind expression timezone runAt missedPolicy enabled:bool args:object primary:bool checkActionId errorHandlerId recoveryHandlerId version:int"), "name", "missedPolicy"),
		"App": typed(apps.App{}), "AppInput": required(typed(apps.Input{}), "name", "path"), "AppSettings": typed(apps.AppSettings{}),
		"AppTemplates":  schema{"type": "object", "additionalProperties": schema{"type": "object", "additionalProperties": schema{"type": "string"}}},
		"AppTypesInput": typed(apps.TypesInput{}), "AppTypes": typed(apps.Types{}), "AppBuild": typed(apps.Build{}),
		"AppPreview":     schema{"type": "object", "properties": schema{"files": schema{"type": "object", "additionalProperties": schema{"type": "string"}}}, "additionalProperties": false},
		"AppBackendTest": typed(apps.TestInput{}), "AppCallResult": typed(apps.CallResult{}),
		"Approval": typed(approvals.Approval{}), "ApproveInput": typed(approvals.ApproveInput{}), "RejectInput": typed(approvals.RejectInput{}),
		"WorkspaceGroup": typed(workspaces.Group{}), "WorkspaceGroupInput": required(typed(workspaces.GroupInput{}), "name"), "TimelineEntry": typed(schedules.TimelineEntry{}),
		"HTTPRoute": typed(routes.Route{}), "HTTPRouteInput": required(typed(routes.RouteInput{}), "name", "method", "path"), "RouteSecret": required(fields("secret"), "secret"),
		"RouteFile": typed(routes.File{}), "RouteFileUpload": required(schema{"type": "object", "properties": schema{"files": array(typed(routes.File{}))}, "additionalProperties": false}, "files"),
		"WebhookToken": typed(routes.Token{}), "WebhookTokenInput": required(typed(routes.TokenInput{}), "name", "scopes"),
		"EventStream": schema{"type": "string", "contentMediaType": "text/event-stream"},
		"Flow":        typed(flows.Flow{}), "FlowInput": required(typed(flows.Input{}), "name", "definition"), "OpenFlow": typed(flows.OpenFlow{}), "FlowLanguage": typed(flows.Language{}),
		"FlowCheck": required(typed(flows.CheckInput{}), "definition"), "FlowProblems": typed(flows.CheckResult{}), "FlowTest": required(typed(flows.TestInput{}), "definition"),
		"FlowText": required(fields("text"), "text"), "FlowParsed": typed(flows.Parsed{}), "FlowRunInput": required(typed(flows.RunInput{}), "version"),
		"FlowCall": typed(flows.CallInput{}), "FlowCallResult": typed(flows.CallResult{}), "FlowRunInfo": typed(flows.RunInfo{}), "FlowRun": typed(flows.Run{}), "SchedulePreview": required(fields("expression timezone"), "expression", "timezone"), "Occurrence": typed(schedules.Occurrence{}),
		"Webhook": typed(webhooks.Trigger{}), "WebhookInput": required(fields("name repositoryId action targetId planDigest enabled:bool version:int"), "name", "repositoryId", "action"), "WebhookSecret": fields("secret path version:int"), "Delivery": typed(webhooks.Delivery{}), "DeliveryPage": fields("items:object nextCursor:int"),
		"GitOpsAutomation": typed(automation.Automation{}), "GitOpsAutomationInput": required(typed(automation.Input{}), "enabled", "version"),
		"ResourceSync": typed(gitops.Sync{}), "ResourceSyncInput": required(fields("name repositoryId path prune:bool version:int"), "name", "repositoryId"), "ResourcePlan": typed(gitops.Plan{}), "PlanApproval": required(fields("digest"), "digest"), "ResourceExport": fields("toml"),
		"Workspace": typed(workspaces.Workspace{}), "WorkspaceInput": required(typed(workspaces.WorkspaceInput{}), "name"), "WorkspaceMembers": typed(workspaces.Members{}), "WorkspaceRole": required(typed(workspaces.RoleInput{}), "role"),
		"WorkspaceInvitationInput": required(typed(workspaces.InvitationInput{}), "username", "role"), "WorkspaceInvitation": typed(workspaces.Invitation{}), "WorkspaceJoined": fields("workspaceId"),
		"WorkspaceFolder": typed(workspaces.Folder{}), "WorkspaceFolderInput": required(typed(workspaces.FolderInput{}), "name"), "WorkspaceItem": typed(workspaces.Item{}), "WorkspaceItemDetail": typed(workspaces.ItemDetail{}),
		"WorkspaceFolderAssignment": typed(workspaces.FolderAssignment{}), "WorkspaceMove": required(typed(workspaces.MoveInput{}), "workspaceId"), "WorkspaceMoveResult": typed(workspaces.MoveResult{}),
		"WorkspaceTrashEntry": typed(workspaces.TrashEntry{}), "WorkspaceSearchResult": typed(workspaces.SearchResult{}),
		"ActionRunResult": typed(actions.RunResult{}), "ActionInfer": required(typed(actions.InferInput{}), "runtime", "script"), "ActionInferred": typed(actions.Inferred{}),
		"ActionWindmillImportInput": required(typed(actions.WindmillImportInput{}), "files"), "ActionWindmillImport": typed(actions.WindmillImport{}),
		"ActionDeploy": required(typed(actions.DeployInput{}), "version"), "ActionVersion": typed(actions.Version{}), "ActionCall": typed(actions.CallInput{}), "ActionCallResult": typed(actions.CallResult{}), "WorkflowRun": typed(actions.WorkflowRun{}),
		"ActionDependencyInput": required(typed(actions.DependencyInput{}), "runtime", "script"), "ActionDependencies": typed(actions.DependencyView{}), "ActionLock": typed(actions.Lock{}),
		"ActionDependencySettings": typed(actions.DependencySettingsView{}), "ActionDependencySettingsInput": typed(actions.DependencySettings{}),
		"ActionDependencySet": typed(actions.DependencySet{}), "ActionDependencySetInput": required(fields("workspaceId name ecosystem content default:bool"), "name", "ecosystem", "content"),
		"ActionDependencyCache": typed(actions.DependencyCache{}), "ActionCodebase": typed(actions.Codebase{}), "CodebaseArchive": schema{"type": "string", "contentMediaType": "application/gzip", "description": "A gzipped tar of the codebase's files."},
		"Job": typed(jobs.Job{}), "JobPage": fields("items:object nextCursor:int searched:int"), "JobSettings": typed(jobs.Settings{}), "Settings": typed(settings.General{}), "AuditEvent": fields("id:int actor action resource outcome at"), "ContainerPage": fields("items:object total:int offset:int limit:int states:object"), "ResourcePage": typed(resources.Page{}), "ResourceDetails": typed(resources.Details{}), "SearchResults": typed(resources.Results{}), "Summary": typed(resources.Summary{}), "Attention": typed(resources.Attention{}), "OpenAPI": schema{"type": "object", "additionalProperties": true, "description": "An OpenAPI 3.1 document."},
		"WebSocketMessage": required(fields("id type method path body:object"), "id", "type"), "WebSocketReply": required(fields("id type status:int body:object location"), "id", "type", "status", "body"),
	}
	for k, v := range map[string]schema{
		"JobDetails": typed(jobs.Details{}), "JobResolve": typed(jobs.ResolveInput{}), "RunLink": typed(delivery.Link{}), "RunLinkInput": fields("hours:int"), "Revoked": fields("revoked:int"),
		"FlowRestart": required(typed(flows.RestartInput{}), "from"), "ServiceLogLine": typed(servicelogs.Line{}), "Names": array(schema{"type": "string"}),
		"ServiceLogSettings": typed(servicelogs.Settings{}), "WorkerGroup": typed(workers.Group{}), "WorkerToken": fields("token"), "WorkerEvent": typed(workers.Event{}),
		"Trigger": typed(triggers.Trigger{}), "TriggerInput": required(fields("workspaceId name description kind config:object secret actionId flowId argument enabled:bool version:int"), "name", "kind"),
		"ItemVersion": typed(delivery.Version{}), "ItemDiff": fields("diff from:object to:object"), "Message": fields("message"),
		"DeliveryRules": typed(delivery.Rules{}), "DefinitionBundle": typed(definitions.Bundle{}), "DefinitionImport": typed(delivery.ImportInput{}),
		"DefinitionChanges": fields("changes:object"), "SyncResult": typed(delivery.SyncResult{}), "ForkInput": required(typed(delivery.ForkInput{}), "name"),
		"ForkCreated": fields("id changes:object"), "Fork": typed(delivery.Fork{}), "ForkUpdate": fields("changes:object conflicts:strings"),
		"RemoteInstance": typed(delivery.Remote{}), "WorkspaceList": array(schema{"type": "object", "additionalProperties": true}),
		"PromotionInput": required(typed(delivery.PromotionInput{}), "sourceId"), "Promotion": typed(delivery.Promotion{}), "PromotionReview": fields("approve:bool comment"),
		"CITest": required(typed(delivery.Test{}), "workspaceId", "kind", "name", "actionId"), "CIRun": typed(delivery.TestRun{}),
		"MCPMessage": schema{"type": "object", "additionalProperties": true, "description": "A JSON-RPC 2.0 request, notification or batch; the answer is a JSON-RPC response."},
	} {
		s[k] = v
	}
	set := func(name, field string, value schema) { s[name].(schema)["properties"].(schema)[field] = value }
	set("JobPage", "items", array(ref("Job")))
	set("DeliveryPage", "items", array(ref("Delivery")))
	set("StackServices", "services", array(ref("ComposeService")))
	set("AuthStatus", "providers", array(fields("id name kind")))
	set("SecurityInfo", "passkeys", array(fields("id name")))
	set("SecurityInfo", "identities", array(fields("id name kind")))
	set("SecurityInfo", "providers", array(fields("id name kind")))
	replacement := typed(containers.CreateInput{})
	rp := replacement["properties"].(schema)
	rp["revision"] = schema{"type": "string"}
	rp["confirm"] = schema{"type": "boolean", "const": true}
	replacement["required"] = []string{"name", "image", "revision", "confirm"}
	s["ContainerReplacement"] = replacement
	p := typed(auth.Provider{})
	props := p["properties"].(schema)
	for _, k := range []string{"clientSecret", "ca", "bindPassword"} {
		props[k] = schema{"type": "string", "writeOnly": true}
	}
	props["clearCA"] = schema{"type": "boolean"}
	s["ProviderInput"] = p
	for _, name := range []string{"Credentials", "Setup", "CreateUser", "Password"} {
		for _, key := range []string{"password", "current", "setupToken"} {
			if p, ok := s[name].(schema)["properties"].(schema)[key].(schema); ok {
				p["writeOnly"] = true
				p["format"] = "password"
			}
		}
	}
	for _, name := range []string{"User", "CreateUser", "NewAPIKey", "APIKey", "AuthUser"} {
		set(name, "role", schema{"type": "string", "enum": []string{"viewer", "operator", "admin"}})
	}
	set("AccountStatus", "status", schema{"type": "string", "enum": []string{"active", "disabled"}})
	set("Job", "state", schema{"type": "string", "enum": []string{"pending", "running", "succeeded", "failed", "cancelled"}})
	for _, name := range []string{"ContainerRegistry", "ContainerRegistryInput"} {
		set(name, "provider", schema{"type": "string", "enum": []string{"dockerhub", "ghcr", "quay", "gitlab", "google", "azure", "ecr", "custom"}})
	}
	set("ContainerRegistryInput", "secret", schema{"type": "string", "writeOnly": true})
	set("ContainerRegistryInput", "ca", schema{"type": "string", "writeOnly": true})
	set("Agent", "mode", schema{"type": "string", "enum": []string{"standard", "async"}})
	set("GitOpsAutomation", "targetKind", schema{"type": "string", "enum": []string{"repository", "sync"}})
	set("GitOpsAutomation", "status", schema{"type": "string", "enum": []string{"idle", "current", "waiting", "queued", "error"}})
	set("ImageUpdate", "status", schema{"type": "string", "enum": []string{"current", "available", "local", "error"}})
	set("TerminalSession", "state", schema{"type": "string", "enum": []string{"starting", "running", "exited"}})
	set("TerminalSession", "target", schema{"type": "string", "enum": []string{"server", "container"}})
	set("TerminalInput", "target", schema{"type": "string", "enum": []string{"server", "container"}})
	set("ActionRunSummary", "state", schema{"type": "string", "enum": []string{"pending", "running", "succeeded", "failed", "cancelled"}})
	set("StackConfiguration", "source", schema{"type": "string", "enum": []string{"", "editor", "host"}})
	set("HostFile", "content", schema{"type": "string", "contentEncoding": "base64"})
	set("MonitoringAlert", "resource", schema{"type": "string", "enum": []string{"cpu", "memory", "disk"}})
	set("MonitoringAlert", "level", schema{"type": "string", "enum": []string{"warning", "critical"}})
	set("Alerter", "kind", schema{"type": "string", "enum": alerts.Kinds})
	set("AlerterInput", "kind", schema{"type": "string", "enum": alerts.Kinds})
	for _, name := range []string{"Alert", "Alerter", "AlerterInput"} {
		level := "level"
		if name != "Alert" {
			level = "minLevel"
		}
		set(name, level, schema{"type": "string", "enum": []string{"info", "warning", "critical"}})
	}
	set("ImportSource", "source", schema{"type": "string", "enum": []string{"komodo", "portainer"}})
	for _, k := range []string{"key", "secret", "token"} {
		set("ImportSource", k, schema{"type": "string", "writeOnly": true})
	}
	for _, name := range []string{"Import", "ImportSummary"} {
		set(name, "source", schema{"type": "string", "enum": []string{"komodo", "portainer"}})
	}
	set("MoveRequest", "kind", schema{"type": "string", "enum": []string{"stack", "git", "container"}})
	set("Alert", "type", schema{"type": "string", "enum": alerts.Types})
	set("Settings", "logsRole", schema{"type": "string", "enum": []string{"viewer", "operator", "admin"}})
	set("Settings", "inspectRole", schema{"type": "string", "enum": []string{"viewer", "operator", "admin"}})
	destination := s["AlerterInput"].(schema)["properties"].(schema)["destination"].(schema)["properties"].(schema)
	for _, k := range []string{"url", "token", "secret", "password", "targets"} {
		destination[k] = schema{"type": "string", "description": "Write-only for kinds where it is a secret; empty keeps the saved value."}
	}
	set("MetricHistory", "range", schema{"type": "string", "enum": []string{"1h", "6h", "24h", "7d", "30d"}})
	s["HostListing"].(schema)["properties"].(schema)["entries"] = array(func() schema {
		entry := typed(hostinfo.Entry{})
		entry["properties"].(schema)["type"] = schema{"type": "string", "enum": []string{"directory", "file", "symlink", "other"}}
		return entry
	}())
	set("ScheduleInput", "missedPolicy", schema{"type": "string", "enum": []string{"skip", "once"}})
	set("ScheduleInput", "kind", schema{"type": "string", "enum": []string{"cron", "once"}})
	set("ScheduleInput", "runAt", schema{"type": "string", "format": "date-time"})
	set("WebSocketMessage", "type", schema{"type": "string", "enum": []string{"request", "subscribe", "unsubscribe"}})
	set("WebSocketMessage", "body", schema{})
	set("WebSocketReply", "body", schema{})
	return s
}

// AuthOperations lists the catalog's operations and the access each
// needs, for explaining what a role can do.
func AuthOperations() []auth.Operation {
	out := make([]auth.Operation, 0, len(catalog))
	for _, r := range catalog {
		out = append(out, auth.Operation{Method: r.method, Path: r.path, Title: r.title, Access: r.access})
	}
	return out
}
