package inventory

import (
	"context"
	"net"
	"net/url"
	pathpkg "path"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// execer is a transaction or the pool.
type execer interface {
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// Identifier schemes and their strength (§4.4). Schemes not listed are
// weak.
var schemeStrength = map[string]int{
	"smbios-uuid": 3, "machine-id": 3, "serial": 3, "docker-engine-id": 3, "k8s-node-uid": 3,
	"zpool-guid": 3, "zfs-dataset": 3, "ceph-fsid": 3, "ceph-osd": 3, "rbd-pool": 3, "rbd-image": 3, "cephfs": 3,
	"iscsi-iqn": 3, "wwn": 3, "nfs-export": 3, "smb-share": 3, "s3-bucket": 3, "s3-endpoint": 3, "arn": 3,
	"mac":  2,
	"fqdn": 1, "hostname": 1, "ip": 1, "cidr": 1, "vlan": 1,
}

// strengthOf is a scheme's strength; cloud-instance:<provider> and
// provider-id:<provider> are strong.
func strengthOf(scheme string) int {
	if s, ok := schemeStrength[scheme]; ok {
		return s
	}
	if strings.HasPrefix(scheme, "cloud-instance:") || strings.HasPrefix(scheme, "provider-id:") {
		return 3
	}
	return 1
}

// mergeable schemes may merge assets; grouping-only ones never do.
func mergeable(scheme string) bool { return scheme != "cidr" && scheme != "vlan" }

var macDigits = regexp.MustCompile(`[^0-9a-f]`)

// normalize puts an identifier in its canonical form, so the same thing
// reported by two sources compares equal.
func normalize(scheme, value string) string {
	v := strings.TrimSpace(value)
	switch scheme {
	case "mac":
		hex := macDigits.ReplaceAllString(strings.ToLower(v), "")
		if len(hex) != 12 || hex == "000000000000" {
			return ""
		}
		return hex[0:2] + ":" + hex[2:4] + ":" + hex[4:6] + ":" + hex[6:8] + ":" + hex[8:10] + ":" + hex[10:12]
	case "smbios-uuid", "machine-id", "docker-engine-id", "k8s-node-uid", "zpool-guid", "ceph-fsid":
		v = strings.ToLower(strings.ReplaceAll(v, "-", ""))
		if strings.Trim(v, "0f") == "" {
			// All-zero and all-F UUIDs are placeholders, not identities.
			return ""
		}
		return v
	case "fqdn", "hostname":
		return strings.TrimSuffix(strings.ToLower(v), ".")
	case "ip":
		ip := net.ParseIP(v)
		if ip == nil || ip.IsUnspecified() || ip.IsLoopback() {
			return ""
		}
		return ip.String()
	case "nfs-export":
		host, path, ok := strings.Cut(v, ":")
		if !ok {
			return strings.ToLower(v)
		}
		return strings.ToLower(host) + ":" + pathpkg.Clean("/"+path)
	case "smb-share":
		return strings.ToLower(strings.TrimRight(strings.ReplaceAll(v, `\`, "/"), "/"))
	case "s3-endpoint":
		return s3Endpoint(v)
	case "s3-bucket":
		if _, rest, ok := strings.Cut(v, "://"); ok {
			v = rest
		}
		endpoint, bucket, ok := strings.Cut(v, "/")
		if !ok {
			return strings.ToLower(v)
		}
		return s3Endpoint(endpoint) + "/" + bucket
	case "serial":
		v = strings.ToUpper(v)
		switch v {
		case "", "0", "NONE", "N/A", "NA", "DEFAULT STRING", "TO BE FILLED BY O.E.M.", "SYSTEM SERIAL NUMBER", "123456789", "NOT SPECIFIED":
			return ""
		}
		return v
	}
	return v
}

// s3Endpoint lower-cases an endpoint host, drops the default port and
// unifies the AWS regional and global forms.
func s3Endpoint(v string) string {
	v = strings.ToLower(strings.TrimSpace(v))
	if u, err := url.Parse(v); err == nil && u.Host != "" {
		v = u.Host
	}
	v = strings.TrimSuffix(strings.TrimSuffix(v, ":443"), ":80")
	if v == "s3.amazonaws.com" || (strings.HasPrefix(v, "s3.") && strings.HasSuffix(v, ".amazonaws.com")) || (strings.HasPrefix(v, "s3-") && strings.HasSuffix(v, ".amazonaws.com")) {
		return "s3.amazonaws.com"
	}
	return v
}

// secretish names facts and diff keys that must never be kept.
var secretish = regexp.MustCompile(`(?i)(password|passwd|secret|token|apikey|api_key|private|credential|cookie|session)`)

// redactDiff drops values whose key looks like a secret. Facts are
// already allowlisted (§6.3); this is the second line, as the audit
// trail's redaction is for its entries.
func redactDiff(diff map[string]any) map[string]any {
	for k := range diff {
		if secretish.MatchString(k) {
			diff[k] = "[REDACTED]"
		}
	}
	return diff
}

// stripURL removes credentials, queries and fragments from an address
// kept as a fact or evidence (§11.4).
func stripURL(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Host == "" {
		if i := strings.IndexAny(raw, "?#"); i >= 0 {
			raw = raw[:i]
		}
		if at := strings.LastIndex(raw, "@"); at >= 0 && strings.Contains(raw[:at], ":") {
			raw = raw[at+1:]
		}
		return raw
	}
	u.User = nil
	u.RawQuery, u.Fragment, u.RawFragment = "", "", ""
	return u.String()
}

// hostOf is the host of an address or host:port, lower case.
func hostOf(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "x://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

// validHost reports whether s is a plausible DNS name (not an address).
func validHost(s string) bool {
	if s == "" || len(s) > 253 || net.ParseIP(s) != nil || !strings.Contains(s, ".") {
		return false
	}
	for _, label := range strings.Split(s, ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '*') {
				return false
			}
		}
	}
	return true
}
