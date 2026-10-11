package backuppolicies

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Repository kinds. "restic" is a restic repository string as restic takes
// it; the others are described by their fields, and Core builds the
// repository string and the variables restic needs from them.
var repositoryKinds = []string{"restic", "local", "s3", "sftp", "rest", "rclone"}

// s3Providers are the S3-compatible services with known endpoints.
var s3Providers = map[string]string{
	"aws":   "s3.amazonaws.com",
	"minio": "",
	"b2":    "",
	"r2":    "",
	"other": "",
}

var (
	bucketName = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$`)
	s3Prefix   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,511}$`)
	regionName = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)
)

func str(c map[string]any, k string) string {
	v, _ := c[k].(string)
	return strings.TrimSpace(v)
}

// destination is what Core derives from a repository's kind and fields: the
// restic repository string, and variables for restic that are not secret
// (credentials stay in the repository's write-only variables).
type destination struct {
	url string
	env map[string]string
	// secrets are the variables the kind needs in the write-only ones.
	secrets []string
	// files are written privately on the server for each run.
	files map[string]string
	// build turns the write-only variables into what restic needs.
	build func(env map[string]string)
	// appendOnly destinations refuse deletions by themselves.
	appendOnly bool
}

// prepare merges a destination's derived variables into the saved ones,
// and returns them with the files to write.
func (d destination) prepare(saved map[string]string) (map[string]string, map[string]string) {
	env := map[string]string{}
	for k, v := range saved {
		env[k] = v
	}
	if d.build != nil {
		d.build(env)
	}
	for k, v := range d.env {
		env[k] = v
	}
	return env, d.files
}

// resolveDestination checks a repository's fields and derives its restic
// repository.
func resolveDestination(kind string, config map[string]any, raw string) (destination, error) {
	d := destination{env: map[string]string{}, files: map[string]string{}}
	switch kind {
	case "", "restic":
		if !validURL(raw) {
			return d, errors.New("Enter a restic repository: an absolute path on the server, or s3:, sftp:, rest:, rclone:, b2:, azure:, gs: or swift: followed by its address")
		}
		d.url = raw
	case "local":
		p := str(config, "path")
		if !strings.HasPrefix(p, "/") && !(len(p) > 2 && p[1] == ':' && (p[2] == '\\' || p[2] == '/')) {
			return d, errors.New("Enter an absolute directory on the policy's server")
		}
		if !validURL(p) {
			return d, errors.New("Enter a directory without control characters")
		}
		d.url = p
	case "s3":
		provider := str(config, "provider")
		def, ok := s3Providers[provider]
		if !ok {
			return d, errors.New("Choose the S3 service: AWS, MinIO, Backblaze B2, Cloudflare R2 or another S3-compatible one")
		}
		endpoint := str(config, "endpoint")
		if endpoint == "" {
			endpoint = def
		}
		if endpoint == "" {
			return d, errors.New("Enter the service's S3 endpoint, such as https://s3.us-west-004.backblazeb2.com or https://<account>.r2.cloudflarestorage.com")
		}
		host := endpoint
		if strings.Contains(endpoint, "://") {
			u, err := url.Parse(endpoint)
			if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" {
				return d, errors.New("Enter the endpoint as https://host[:port], without a path")
			}
			host = u.Scheme + "://" + u.Host
		} else if strings.ContainsAny(endpoint, "/?@ ") {
			return d, errors.New("Enter the endpoint as a host name or https://host[:port]")
		}
		bucket := str(config, "bucket")
		if !bucketName.MatchString(bucket) {
			return d, errors.New("Enter the bucket's name: 3–63 lowercase letters, digits, dots and dashes")
		}
		d.url = "s3:" + host + "/" + bucket
		if prefix := strings.Trim(str(config, "prefix"), "/"); prefix != "" {
			if !s3Prefix.MatchString(prefix) || strings.Contains(prefix, "..") || strings.Contains(prefix, "//") {
				return d, errors.New("Use a prefix of letters, digits, dots, dashes, underscores and slashes")
			}
			d.url += "/" + prefix
		}
		region := str(config, "region")
		if provider == "r2" && region == "" {
			region = "auto"
		}
		if region != "" {
			if !regionName.MatchString(region) {
				return d, errors.New("Enter a region such as us-east-1")
			}
			d.env["AWS_DEFAULT_REGION"] = region
		}
		d.secrets = []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY"}
	case "sftp":
		if err := sftpDestination(config, &d); err != nil {
			return d, err
		}
	case "rclone":
		if err := rcloneDestination(config, &d); err != nil {
			return d, err
		}
	case "rest":
		u, err := url.Parse(str(config, "url"))
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return d, errors.New("Enter the REST server's address, such as https://backups.example.org:8000/storage-01, without a user or password")
		}
		d.url = "rest:" + strings.TrimRight(u.String(), "/") + "/"
		if ca := str(config, "ca"); ca != "" {
			if !strings.Contains(ca, "BEGIN CERTIFICATE") {
				return d, errors.New("Enter the server's CA certificate in PEM format")
			}
			d.files["ca.pem"] = ca + "\n"
			d.env["RESTIC_CACERT"] = "${file:ca.pem}"
		}
		// Append-only servers (rest-server --append-only) refuse deletions;
		// WeManageIt then never forgets or prunes there.
		if v, ok := config["appendOnly"]; ok {
			b, isBool := v.(bool)
			if !isBool {
				return d, errors.New("appendOnly is true or false")
			}
			d.appendOnly = b
		}
		d.secrets = []string{"RESTIC_REST_USERNAME", "RESTIC_REST_PASSWORD"}
		if b, _ := config["anonymous"].(bool); b {
			d.secrets = nil
		}
	default:
		return d, fmt.Errorf("Choose a kind of repository: %s", strings.Join(repositoryKinds, ", "))
	}
	return d, nil
}

// missing lists the credentials a kind needs that the variables lack.
func (d destination) missing(env map[string]string) []string {
	out := []string{}
	for _, k := range d.secrets {
		if env[k] == "" {
			out = append(out, k)
		}
	}
	return out
}
