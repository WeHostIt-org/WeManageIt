// Package errsummary explains common raw errors in plain words: what went
// wrong, what to do about it and where the guide says more. The original
// text always stays beside the explanation, never replaced by it.
package errsummary

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// Explanation is a raw error in plain words. Section is the heading in
// docs/COMMON-ERRORS.md that explains it.
type Explanation struct {
	Code    string `json:"code"`
	Summary string `json:"summary"`
	Fix     string `json:"fix"`
	Section string `json:"section"`
}

type rule struct {
	Explanation
	match *regexp.Regexp
}

// maxText bounds what is searched: the cause is near one of the ends.
const maxText = 16 << 10

func pattern(s string) *regexp.Regexp { return regexp.MustCompile(`(?i)` + s) }

// rules are tried in order, the most specific first: an SSH "permission
// denied (publickey)" is a failed sign-in, not a file permission.
var rules = []rule{
	{Explanation{"repository-locked", "The repository is locked by another operation.", "Wait for the other operation to end, then try again. If nothing is running, remove the stale lock.", "Repository Locked"},
		pattern(`repository is already locked|unable to create lock|already locked (exclusively )?by|index\.lock|could not lock config file`)},
	{Explanation{"authentication-failed", "Sign-in was refused: the credentials are wrong or expired.", "Check the saved user name, password, key or token, then test the connection.", "Authentication Failed"},
		pattern(`permission denied \((publickey|password|keyboard|gssapi)|authentication failed|authentication required|wrong password|incorrect password|invalid (credentials|password|api key|access token)|login failed|access denied for user|unable to authenticate|no supported methods remain|could not read username|InvalidAccessKeyId|SignatureDoesNotMatch|\b401 unauthorized|\b(status|status code|http|http/[0-9.]+|error)[ :]+401\b`)},
	{Explanation{"no-space", "The disk is full.", "Free space on the disk that the operation writes to, or give it more, then try again.", "Disk Full"},
		pattern(`no space left on device|disk quota exceeded|not enough space on the disk|\bENOSPC\b`)},
	{Explanation{"permission-denied", "Permission was denied.", "Give the account that runs this access to the file, folder or resource named in the full error.", "Permission Denied"},
		pattern(`permission denied|operation not permitted|access is denied|\bEACCES\b|\bEPERM\b|AccessDenied|\b403 forbidden|\b(status|status code|http|http/[0-9.]+|error)[ :]+403\b`)},
	{Explanation{"name-not-found", "The host name could not be found.", "Check the address for typing errors, and that DNS works on the machine that connects.", "Host Name Not Found"},
		pattern(`no such host|could not resolve host|name or service not known|temporary failure in name resolution|\bENOTFOUND\b|server misbehaving`)},
	{Explanation{"certificate", "The server's certificate is not trusted.", "Renew the certificate or fix its name, or add the authority that signed it to the connection.", "Certificate Not Trusted"},
		pattern(`x509: |certificate (has expired|verify failed|signed by unknown|is not trusted|is not valid)|self[- ]signed certificate|SSL certificate problem`)},
	{Explanation{"network-unreachable", "The network address could not be reached.", "Check that the server is on, the address and port are right, and no firewall blocks the way.", "Network Unreachable"},
		pattern(`network is unreachable|no route to host|connection refused|actively refused|connection timed out|connect: operation timed out|dial tcp[^\n]*i/o timeout|\b(ECONNREFUSED|EHOSTUNREACH|ENETUNREACH|ETIMEDOUT)\b|failed to connect to`)},
	{Explanation{"timeout", "The operation took too long and was stopped.", "Try again. If it keeps happening, check how busy the server is, or raise the time limit.", "Timed Out"},
		pattern(`context deadline exceeded|i/o timeout|\btimed out\b|client\.timeout exceeded|gateway time-?out`)},
}

// lockAge finds how old restic says a lock is: "created at … (1h2m3.4s ago)".
var lockAge = regexp.MustCompile(`\(([0-9][0-9a-zµ.]*) ago\)`)

// Explain explains a raw error, or returns nil when it is not a common
// one: the text then speaks for itself.
func Explain(text string) *Explanation {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	if len(text) > maxText {
		text = text[:maxText/2] + "\n" + text[len(text)-maxText/2:]
	}
	for _, r := range rules {
		if !r.match.MatchString(text) {
			continue
		}
		e := r.Explanation
		if e.Code == "repository-locked" {
			if m := lockAge.FindStringSubmatch(text); m != nil {
				if d, err := time.ParseDuration(m[1]); err == nil {
					e.Summary += " The lock was made " + Age(d) + " ago."
				}
			}
		}
		return &e
	}
	return nil
}

// Age is a duration in one readable unit: "27 minutes", not "26m51.45s".
func Age(d time.Duration) string {
	unit := func(n int, name string) string {
		if n == 1 {
			return "1 " + name
		}
		return fmt.Sprintf("%d %ss", n, name)
	}
	switch {
	case d < time.Second:
		return "less than a second"
	case d < time.Minute:
		return unit(int(d/time.Second), "second")
	case d < time.Hour:
		return unit(int(d/time.Minute), "minute")
	case d < 48*time.Hour:
		return unit(int(d/time.Hour), "hour")
	}
	return unit(int(d/(24*time.Hour)), "day")
}
