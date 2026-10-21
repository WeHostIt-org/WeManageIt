// Package backupenv decides which environment variables a backup
// repository may hand to restic (and through it to rclone). Core checks a
// repository's variables when it is saved and before it is sent; the agent
// checks them again before running restic, so a compromised or outdated
// Core cannot make an agent run programs or write files through them.
package backupenv

import (
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// common are restic's own options any repository may set, and proxies.
var common = []string{"RESTIC_CACERT", "RESTIC_COMPRESSION", "RESTIC_PACK_SIZE", "RESTIC_READ_CONCURRENCY",
	"HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY"}

// byBackend are the variables each restic backend reads. Variables that
// name credential files, profiles or helper programs (AWS_CONFIG_FILE,
// AWS_PROFILE, AZURE_FORCE_CLI_CREDENTIAL, GOOGLE_EXTERNAL_ACCOUNT_ALLOW_EXECUTABLES
// and the like) are left out on purpose.
var byBackend = map[string][]string{
	"s3": {"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_DEFAULT_REGION", "AWS_REGION",
		"RESTIC_AWS_ASSUME_ROLE_ARN", "RESTIC_AWS_ASSUME_ROLE_SESSION_NAME", "RESTIC_AWS_ASSUME_ROLE_EXTERNAL_ID",
		"RESTIC_AWS_ASSUME_ROLE_POLICY", "RESTIC_AWS_ASSUME_ROLE_REGION", "RESTIC_AWS_ASSUME_ROLE_STS_ENDPOINT"},
	"b2":    {"B2_ACCOUNT_ID", "B2_ACCOUNT_KEY"},
	"azure": {"AZURE_ACCOUNT_NAME", "AZURE_ACCOUNT_KEY", "AZURE_ACCOUNT_SAS", "AZURE_ENDPOINT_SUFFIX", "AZURE_CLIENT_ID", "AZURE_TENANT_ID", "AZURE_CLIENT_SECRET"},
	"gs":    {"GOOGLE_PROJECT_ID", "GOOGLE_APPLICATION_CREDENTIALS", "GOOGLE_ACCESS_TOKEN"},
	"swift": {"ST_AUTH", "ST_USER", "ST_KEY", "SWIFT_DEFAULT_CONTAINER_POLICY"},
	"rest":  {"RESTIC_REST_USERNAME", "RESTIC_REST_PASSWORD"},
	// restic's own sftp backend runs ssh with its own options; it reads no
	// variables. Local repositories read none either.
	"sftp":   {},
	"local":  {},
	"rclone": {},
}

var name = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,127}$`)

// Backend is the restic backend of a repository string: local, s3, b2,
// azure, gs, swift, rest, sftp or rclone, or "" when it is none of them.
func Backend(repository string) string {
	if strings.HasPrefix(repository, "/") || filepath.IsAbs(repository) || len(repository) > 2 && repository[1] == ':' && (repository[2] == '\\' || repository[2] == '/') {
		return "local"
	}
	scheme, _, ok := strings.Cut(repository, ":")
	if _, known := byBackend[scheme]; ok && known && scheme != "local" {
		return scheme
	}
	return ""
}

// fileValue is how Core names a file it sends with the repository; the
// agent writes it privately and passes its path.
func fileValue(v string) bool {
	return strings.HasPrefix(v, "${file:") && strings.HasSuffix(v, "}")
}

// rcloneRefused says why an rclone variable is refused, or "". rclone has
// options that run programs (password_command, the sftp ssh option, auth
// proxies, metadata mappers, …), start its remote control server, or write
// and read files anywhere on the server (log_file, cache_dir, …).
func rcloneRefused(k, v string) string {
	parts := strings.Split(k, "_")
	has := func(words ...string) bool {
		return slices.ContainsFunc(parts, func(p string) bool { return slices.Contains(words, p) })
	}
	switch {
	case k == "RCLONE_CONFIG" || k == "RCLONE_CONFIG_DIR" || strings.HasPrefix(k, "RCLONE_RC"):
		return "changes where rclone reads its configuration or starts its remote control"
	case strings.Contains(k, "COMMAND"):
		// The sftp backend's checksum commands run on the remote side, and
		// Core turns them off with "none".
		if (strings.HasSuffix(k, "_MD5SUM_COMMAND") || strings.HasSuffix(k, "_SHA1SUM_COMMAND")) && (v == "none" || v == "") {
			return ""
		}
		return "runs a command"
	case has("SSH", "PROGRAM", "EXEC", "EXECUTABLE", "MAPPER") || strings.HasSuffix(k, "AUTH_PROXY"):
		return "runs a program"
	case strings.HasSuffix(k, "_FILE") || strings.HasSuffix(k, "_DIR") || strings.HasSuffix(k, "_DIRECTORY"):
		if fileValue(v) {
			return ""
		}
		return "reads or writes files on the server"
	}
	return ""
}

// Check refuses variables repository's backend does not use, and rclone
// options that run programs or touch files on the server.
func Check(repository string, env map[string]string) error {
	backend := Backend(repository)
	for k, v := range env {
		if err := check(backend, k, v); err != nil {
			return err
		}
	}
	return nil
}

func check(backend, k, v string) error {
	if !name.MatchString(k) {
		return fmt.Errorf("The variable %s is not one restic reads; use upper-case names", k)
	}
	if slices.Contains(common, k) || slices.Contains(byBackend[backend], k) {
		return nil
	}
	switch {
	case backend == "swift" && strings.HasPrefix(k, "OS_"):
		return nil
	case backend == "rclone" && strings.HasPrefix(k, "RCLONE_"):
		if why := rcloneRefused(k, v); why != "" {
			return fmt.Errorf("The rclone setting %s %s on the server, which WeManageIt does not allow", k, why)
		}
		return nil
	}
	if backend == "" {
		backend = "these"
	}
	return fmt.Errorf("The variable %s is not one %s repositories use; set only the backend's credentials and options", k, backend)
}
