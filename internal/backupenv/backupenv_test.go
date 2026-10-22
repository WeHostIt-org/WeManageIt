package backupenv

import "testing"

func TestBackend(t *testing.T) {
	for repo, want := range map[string]string{
		"/srv/backups": "local", `C:\backups`: "local", "s3:s3.amazonaws.com/b": "s3", "b2:bucket:x": "b2",
		"azure:c:/": "azure", "gs:b:/": "gs", "swift:c:/": "swift", "rest:https://h/": "rest",
		"sftp:u@h:/r": "sftp", "rclone:wmiremote:x": "rclone", "local:/x": "", "ftp://x": "",
	} {
		if got := Backend(repo); got != want {
			t.Errorf("Backend(%q) = %q, want %q", repo, got, want)
		}
	}
}

func TestCheckAllowList(t *testing.T) {
	ok := []struct {
		repo string
		env  map[string]string
	}{
		{"s3:h/b", map[string]string{"AWS_ACCESS_KEY_ID": "a", "AWS_SECRET_ACCESS_KEY": "b", "AWS_DEFAULT_REGION": "eu-west-1", "RESTIC_COMPRESSION": "max"}},
		{"b2:b:/", map[string]string{"B2_ACCOUNT_ID": "a", "B2_ACCOUNT_KEY": "b"}},
		{"azure:c:/", map[string]string{"AZURE_ACCOUNT_NAME": "a", "AZURE_ACCOUNT_KEY": "b"}},
		{"gs:b:/", map[string]string{"GOOGLE_PROJECT_ID": "p"}},
		{"swift:c:/", map[string]string{"OS_AUTH_URL": "https://k", "OS_PASSWORD": "p"}},
		{"rest:https://h/", map[string]string{"RESTIC_REST_USERNAME": "u", "RESTIC_REST_PASSWORD": "p", "RESTIC_CACERT": "${file:ca.pem}"}},
		{"/srv/r", nil},
		// What Core derives for an SFTP repository.
		{"rclone:wmisftp:/r", map[string]string{"RCLONE_CONFIG_WMISFTP_TYPE": "sftp", "RCLONE_CONFIG_WMISFTP_HOST": "h", "RCLONE_CONFIG_WMISFTP_KNOWN_HOSTS_FILE": "${file:known_hosts}",
			"RCLONE_CONFIG_WMISFTP_KEY_FILE": "${file:key}", "RCLONE_CONFIG_WMISFTP_SHELL_TYPE": "none", "RCLONE_CONFIG_WMISFTP_MD5SUM_COMMAND": "none",
			"RCLONE_CONFIG_WMISFTP_SHA1SUM_COMMAND": "none", "RCLONE_CONFIG_WMISFTP_PASS": "obscured"}},
		{"rclone:wmiremote:x", map[string]string{"RCLONE_CONFIG_WMIREMOTE_TYPE": "drive", "RCLONE_CONFIG_WMIREMOTE_TOKEN": "{}"}},
	}
	for _, c := range ok {
		if err := Check(c.repo, c.env); err != nil {
			t.Errorf("Check(%q, %v): %v", c.repo, c.env, err)
		}
	}
	bad := []struct {
		repo string
		env  map[string]string
	}{
		{"/srv/r", map[string]string{"AWS_ACCESS_KEY_ID": "a"}},
		{"/srv/r", map[string]string{"LD_PRELOAD": "/tmp/x.so"}},
		{"s3:h/b", map[string]string{"AWS_CONFIG_FILE": "/tmp/c"}},
		{"s3:h/b", map[string]string{"AWS_PROFILE": "x"}},
		{"s3:h/b", map[string]string{"B2_ACCOUNT_ID": "a"}},
		{"s3:h/b", map[string]string{"RESTIC_PASSWORD_COMMAND": "sh -c id"}},
		{"s3:h/b", map[string]string{"RESTIC_FROM_PASSWORD_COMMAND": "sh -c id"}},
		{"azure:c:/", map[string]string{"AZURE_FORCE_CLI_CREDENTIAL": "true"}},
		{"gs:b:/", map[string]string{"GOOGLE_EXTERNAL_ACCOUNT_ALLOW_EXECUTABLES": "1"}},
		{"sftp:u@h:/r", map[string]string{"RCLONE_CONFIG_X_TYPE": "local"}},
		{"rclone:r:x", map[string]string{"AWS_ACCESS_KEY_ID": "a"}},
		{"rclone:r:x", map[string]string{"rclone_config_r_type": "s3"}},
		{"rclone:r:x", map[string]string{"RCLONE_PASSWORD_COMMAND": "sh -c id"}},
		{"rclone:r:x", map[string]string{"RCLONE_CONFIG_R_SSH": "sh -c id"}},
		{"rclone:r:x", map[string]string{"RCLONE_SFTP_SSH": "sh -c id"}},
		{"rclone:r:x", map[string]string{"RCLONE_CONFIG_R_SERVER_COMMAND": "x"}},
		{"rclone:r:x", map[string]string{"RCLONE_CONFIG_R_BEARER_TOKEN_COMMAND": "x"}},
		{"rclone:r:x", map[string]string{"RCLONE_CONFIG_R_MD5SUM_COMMAND": "md5sum; id"}},
		{"rclone:r:x", map[string]string{"RCLONE_METADATA_MAPPER": "/bin/sh"}},
		{"rclone:r:x", map[string]string{"RCLONE_AUTH_PROXY": "/bin/sh"}},
		{"rclone:r:x", map[string]string{"RCLONE_CONFIG_R_PROGRAM": "/bin/sh"}},
		{"rclone:r:x", map[string]string{"RCLONE_RC": "true"}},
		{"rclone:r:x", map[string]string{"RCLONE_RC_NO_AUTH": "true"}},
		{"rclone:r:x", map[string]string{"RCLONE_CONFIG": "/tmp/evil.conf"}},
		{"rclone:r:x", map[string]string{"RCLONE_LOG_FILE": "/etc/cron.d/x"}},
		{"rclone:r:x", map[string]string{"RCLONE_CACHE_DIR": "/etc"}},
		{"rclone:r:x", map[string]string{"RCLONE_CONFIG_R_KEY_FILE": "/root/.ssh/id_ed25519"}},
	}
	for _, c := range bad {
		if err := Check(c.repo, c.env); err == nil {
			t.Errorf("Check(%q, %v) accepted", c.repo, c.env)
		}
	}
}
