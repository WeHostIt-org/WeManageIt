package notify

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Verification is how a source's webhook proves a request came from the
// sender. The secret is stored sealed for the source and checked here; the
// previous secret is also accepted for 24 hours after a rotation.
//
//   - hmac: Header carries Prefix followed by the HMAC-SHA256 of the raw body
//     with the secret, as hex or base64 (Encoding). With TimestampHeader set,
//     the HMAC covers timestamp "." body, and the timestamp (unix seconds or
//     milliseconds, or RFC 3339) must be within ToleranceSeconds of now.
//   - token: Header carries the secret itself (GitLab's X-Gitlab-Token).
//   - bearer: Authorization: Bearer <secret>.
//   - basic: Authorization: Basic with Username and the secret as password.
//   - path: the secret is the last part of the URL, for senders that cannot
//     set headers. It is weaker: URLs end up in logs.
//
// DeliveryHeader, when set, names a header with an ID unique to each
// delivery. Repeats within 24 hours are answered without being processed.
type Verification struct {
	Method           string `json:"method"`
	Header           string `json:"header,omitempty"`
	Prefix           string `json:"prefix,omitempty"`
	Encoding         string `json:"encoding,omitempty"`
	TimestampHeader  string `json:"timestampHeader,omitempty"`
	ToleranceSeconds int    `json:"toleranceSeconds,omitempty"`
	DeliveryHeader   string `json:"deliveryHeader,omitempty"`
	Username         string `json:"username,omitempty"`
}

var (
	headerName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,63}$`)
	deliveryID = regexp.MustCompile(`^[\x21-\x7e]{1,200}$`)
)

// normalize fills in defaults and checks a verification for saving.
func (v *Verification) normalize() error {
	v.Header = strings.TrimSpace(v.Header)
	v.TimestampHeader = strings.TrimSpace(v.TimestampHeader)
	v.DeliveryHeader = strings.TrimSpace(v.DeliveryHeader)
	switch v.Method {
	case "hmac":
		if v.Header == "" {
			v.Header = "X-Signature"
		}
		if v.Encoding == "" {
			v.Encoding = "hex"
		}
		if v.Encoding != "hex" && v.Encoding != "base64" {
			return errors.New("verification.encoding must be hex or base64")
		}
		if len(v.Prefix) > 32 || strings.ContainsFunc(v.Prefix, func(r rune) bool { return r < 0x21 || r > 0x7e }) {
			return errors.New("verification.prefix must be up to 32 visible characters, such as sha256=")
		}
		if v.TimestampHeader != "" {
			if !headerName.MatchString(v.TimestampHeader) {
				return errors.New("verification.timestampHeader must be a header name")
			}
			if v.ToleranceSeconds == 0 {
				v.ToleranceSeconds = 300
			}
			if v.ToleranceSeconds < 30 || v.ToleranceSeconds > 3600 {
				return errors.New("verification.toleranceSeconds must be 30–3600")
			}
		} else {
			v.ToleranceSeconds = 0
		}
		v.Username = ""
	case "token":
		if v.Header == "" {
			v.Header = "X-Webhook-Token"
		}
		v.Prefix, v.Encoding, v.TimestampHeader, v.ToleranceSeconds, v.Username = "", "", "", 0, ""
	case "bearer", "path":
		v.Header, v.Prefix, v.Encoding, v.TimestampHeader, v.ToleranceSeconds, v.Username = "", "", "", "", 0, ""
	case "basic":
		v.Username = strings.TrimSpace(v.Username)
		if v.Username == "" || len(v.Username) > 128 || strings.Contains(v.Username, ":") {
			return errors.New("verification.username must be 1–128 characters without a colon")
		}
		v.Header, v.Prefix, v.Encoding, v.TimestampHeader, v.ToleranceSeconds = "", "", "", "", 0
	default:
		return errors.New("verification.method must be hmac, token, bearer, basic or path")
	}
	if v.Header != "" && !headerName.MatchString(v.Header) {
		return errors.New("verification.header must be a header name")
	}
	if v.DeliveryHeader != "" && !headerName.MatchString(v.DeliveryHeader) {
		return errors.New("verification.deliveryHeader must be a header name")
	}
	return nil
}

var (
	errNoProof    = errors.New("the request carries no signature or token")
	errProof      = errors.New("the signature or token does not match")
	errTimestamp  = errors.New("the timestamp is missing or outside the allowed window")
	errPathSecret = errors.New("the address's token does not match")
)

// check verifies a request against each accepted secret. pathToken is the
// token part of the URL, for the path method.
func (v Verification) check(r *http.Request, body []byte, pathToken string, secrets []string, now time.Time) error {
	if len(secrets) == 0 {
		return errProof
	}
	switch v.Method {
	case "hmac":
		given := strings.TrimSpace(r.Header.Get(v.Header))
		if given == "" {
			return errNoProof
		}
		if v.Prefix != "" {
			if len(given) < len(v.Prefix) || !strings.EqualFold(given[:len(v.Prefix)], v.Prefix) {
				return errProof
			}
			given = given[len(v.Prefix):]
		}
		var sig []byte
		var err error
		if v.Encoding == "base64" {
			sig, err = base64.StdEncoding.DecodeString(given)
			if err != nil {
				sig, err = base64.RawURLEncoding.DecodeString(strings.TrimRight(given, "="))
			}
		} else {
			sig, err = hex.DecodeString(given)
		}
		if err != nil || len(sig) != sha256.Size {
			return errProof
		}
		signed := body
		if v.TimestampHeader != "" {
			ts := strings.TrimSpace(r.Header.Get(v.TimestampHeader))
			at, ok := parseTimestamp(ts)
			if !ok {
				return errTimestamp
			}
			if d := now.Sub(at); math.Abs(d.Seconds()) > float64(v.ToleranceSeconds) {
				return errTimestamp
			}
			signed = append(append([]byte(ts), '.'), body...)
		}
		for _, s := range secrets {
			h := hmac.New(sha256.New, []byte(s))
			h.Write(signed)
			if hmac.Equal(h.Sum(nil), sig) {
				return nil
			}
		}
		return errProof
	case "token":
		return matchAny(strings.TrimSpace(r.Header.Get(v.Header)), secrets)
	case "bearer":
		given, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			return errNoProof
		}
		return matchAny(strings.TrimSpace(given), secrets)
	case "basic":
		user, password, ok := r.BasicAuth()
		if !ok {
			return errNoProof
		}
		if subtle.ConstantTimeCompare([]byte(user), []byte(v.Username)) != 1 {
			return errProof
		}
		return matchAny(password, secrets)
	case "path":
		if pathToken == "" {
			return errNoProof
		}
		if matchAny(pathToken, secrets) != nil {
			return errPathSecret
		}
		return nil
	}
	return errProof
}

func matchAny(given string, secrets []string) error {
	if given == "" {
		return errNoProof
	}
	ok := 0
	for _, s := range secrets {
		ok |= subtle.ConstantTimeCompare([]byte(given), []byte(s))
	}
	if ok != 1 {
		return errProof
	}
	return nil
}

// parseTimestamp reads unix seconds, unix milliseconds or RFC 3339.
func parseTimestamp(s string) (time.Time, bool) {
	if n, err := strconv.ParseInt(s, 10, 64); err == nil {
		if n > 1e12 {
			return time.UnixMilli(n), true
		}
		return time.Unix(n, 0), true
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

// Sign is the hmac verification's signature header value for a body, for
// senders and tests: Prefix + HMAC-SHA256 of (timestamp "." body, or body).
func (v Verification) Sign(secret, timestamp string, body []byte) string {
	signed := body
	if v.TimestampHeader != "" {
		signed = append(append([]byte(timestamp), '.'), body...)
	}
	h := hmac.New(sha256.New, []byte(secret))
	h.Write(signed)
	if v.Encoding == "base64" {
		return v.Prefix + base64.StdEncoding.EncodeToString(h.Sum(nil))
	}
	return v.Prefix + hex.EncodeToString(h.Sum(nil))
}

// ---- rate limits --------------------------------------------------------------

// limiter is each source's token bucket, per Core replica: up to the
// source's rate a minute, with a minute's worth of burst.
type limiter struct {
	mu      sync.Mutex
	sources map[string]*bucket
}

type bucket struct {
	tokens float64
	last   time.Time
	// logged is when a refused request was last recorded, so a flood
	// records one reject a minute instead of one per request.
	logged time.Time
}

// allow takes a token for a source. It returns how long to wait when
// refused, and whether to record the refusal.
func (l *limiter) allow(id string, perMinute int, now time.Time) (ok bool, wait time.Duration, record bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sources == nil {
		l.sources = map[string]*bucket{}
	}
	b := l.sources[id]
	if b == nil {
		b = &bucket{tokens: float64(perMinute), last: now}
		l.sources[id] = b
	}
	rate := float64(perMinute)
	b.tokens = math.Min(rate, b.tokens+now.Sub(b.last).Seconds()*rate/60)
	b.last = now
	if b.tokens < 1 {
		record = now.Sub(b.logged) >= time.Minute
		if record {
			b.logged = now
		}
		return false, time.Duration((1 - b.tokens) * 60 / rate * float64(time.Second)), record
	}
	b.tokens--
	return true, 0, false
}

func retryAfter(d time.Duration) string {
	return fmt.Sprint(int(math.Ceil(d.Seconds())))
}
