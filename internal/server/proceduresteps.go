package server

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

// procedureStepOperation is the API operation a Procedure step stands for
// on one target: the request a person would make to do the same thing
// directly. Procedures allow a step only when its saver, runner and author
// could each make that request themselves (auth's UserCan). An empty path
// means the step has no single direct operation.
func procedureStepOperation(action, target string) (method, path string, body []byte) {
	id := url.PathEscape(target)
	switch {
	case action == "git.sync" || action == "git.deploy":
		return http.MethodPost, "/api/git/repositories/" + id + "/" + strings.TrimPrefix(action, "git."), nil
	case strings.HasPrefix(action, "compose."):
		return http.MethodPost, "/api/stacks/" + id + "/" + strings.TrimPrefix(action, "compose."), nil
	case action == "checkout.pull" || action == "checkout.run":
		return http.MethodPost, "/api/checkouts/" + id + "/" + strings.TrimPrefix(action, "checkout."), nil
	case action == "build.run":
		return http.MethodPost, "/api/builds/" + id + "/run", nil
	case action == "image.pull":
		return http.MethodPost, "/api/environments/" + id + "/images/pull", nil
	case action == "image.updates":
		return http.MethodPost, "/api/environments/" + id + "/images/updates", nil
	case action == "vulnerability.scan":
		body, _ = json.Marshal(map[string]string{"environmentId": target})
		return http.MethodPost, "/api/vulnerabilities/scan", body
	case action == "database.backup":
		return http.MethodPost, "/api/backups", nil
	case action == "backup.run", action == "backup.restoretest":
		// A restore test runs the policy's check hooks on its server, as a
		// backup runs its hooks.
		return http.MethodPost, "/api/backup-policies/" + id + "/run", nil
	case action == "backup.verify":
		return http.MethodPost, "/api/backup-repositories/" + id + "/verify", nil
	case action == "backup.replicate":
		return http.MethodPost, "/api/backup-repositories/" + id + "/copy", nil
	case action == "action.run":
		return http.MethodPost, "/api/actions/" + id + "/run", nil
	}
	return "", "", nil
}
