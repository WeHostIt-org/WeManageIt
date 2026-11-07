package pluginkit

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Cloud request signing for plugin credential types, so these services
// can be plugins rather than Core nodes: AWS Signature Version 4, Azure
// Storage, Table and Cosmos DB Shared Key, and Snowflake's key-pair JWT.

// CloudSigningTypes sign requests the way one cloud's APIs expect; they
// set Authorization (and their date headers) themselves.
var CloudSigningTypes = []string{"aws-sigv4", "azure-shared-key", "snowflake-jwt"}

// AzureVariants are the Azure services Shared Key signs for.
var AzureVariants = []string{"storage", "table", "cosmos"}

var awsRegion = regexp.MustCompile(`^[a-z]{2}(-gov|-iso[a-z]*)?-[a-z]+-\d$`)

// AWSScope derives an AWS endpoint's signing service and region from its
// host: dynamodb.eu-west-1.amazonaws.com, bucket.s3.us-east-2.amazonaws.com;
// a global endpoint (iam.amazonaws.com) is us-east-1; another host gives
// neither.
func AWSScope(host string) (service, region string) {
	host = strings.ToLower(host)
	if h, _, ok := strings.Cut(host, ":"); ok {
		host = h
	}
	aws := false
	for _, suffix := range []string{".amazonaws.com.cn", ".amazonaws.com", ".api.aws"} {
		if h, ok := strings.CutSuffix(host, suffix); ok {
			host, aws = h, true
			break
		}
	}
	if !aws {
		// Not an AWS endpoint: the plugin names the service and region.
		return "", ""
	}
	parts := strings.Split(host, ".")
	for i := len(parts) - 1; i >= 0; i-- {
		if awsRegion.MatchString(parts[i]) {
			region = parts[i]
			for j := i - 1; j >= 0; j-- {
				if parts[j] != "dualstack" && parts[j] != "fips" {
					return strings.TrimSuffix(parts[j], "-fips"), region
				}
			}
			return "", region
		}
	}
	return parts[len(parts)-1], "us-east-1"
}

// awsEscape is AWS's URI encoding: everything but A-Z, a-z, 0-9, -, _, .
// and ~ as %XY.
func awsEscape(s string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		c := s[i]
		if 'A' <= c && c <= 'Z' || 'a' <= c && c <= 'z' || '0' <= c && c <= '9' || c == '-' || c == '_' || c == '.' || c == '~' {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

func escapePath(path string, escape func(string) string) string {
	if path == "" {
		return "/"
	}
	segs := strings.Split(path, "/")
	for i, s := range segs {
		segs[i] = escape(s)
	}
	return strings.Join(segs, "/")
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func hmacSHA256(key []byte, s string) []byte {
	m := hmac.New(sha256.New, key)
	m.Write([]byte(s))
	return m.Sum(nil)
}

// signAWS signs req with Signature Version 4. The path and query are
// rewritten in AWS's encoding, so what is signed is what is sent.
func signAWS(req *http.Request, s *Signing, values map[string]string, body []byte, now time.Time) error {
	x := func(t string) string { return strings.TrimSpace(Expand(t, values)) }
	keyID, secret, token := x(s.AccessKeyID), Expand(s.Key, values), x(s.SessionToken)
	if keyID == "" || secret == "" {
		return errors.New("the credential has no AWS access key")
	}
	service, region := AWSScope(req.URL.Hostname())
	if v := x(s.Service); v != "" {
		service = v
	}
	if v := x(s.Region); v != "" {
		region = v
	}
	if service == "" || !awsRegion.MatchString(region) {
		return fmt.Errorf("could not tell the AWS service and region of %s; the plugin should name them", req.URL.Hostname())
	}
	amzDate, date := now.UTC().Format("20060102T150405Z"), now.UTC().Format("20060102")
	hash := sha256Hex(body)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", hash)
	if token != "" {
		req.Header.Set("X-Amz-Security-Token", token)
	}
	// The path once encoded as sent; S3 signs it so, others encode it
	// again.
	once := escapePath(req.URL.Path, awsEscape)
	req.URL.RawPath = once
	canonicalPath := once
	if service != "s3" {
		canonicalPath = escapePath(once, awsEscape)
	}
	q := req.URL.Query()
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	pairs := []string{}
	for _, k := range keys {
		vs := append([]string{}, q[k]...)
		sort.Strings(vs)
		for _, v := range vs {
			pairs = append(pairs, awsEscape(k)+"="+awsEscape(v))
		}
	}
	req.URL.RawQuery = strings.Join(pairs, "&")
	host := req.Host
	if host == "" {
		host = req.URL.Host
	}
	headers := map[string]string{"host": host}
	for k, vs := range req.Header {
		l := strings.ToLower(k)
		if strings.HasPrefix(l, "x-amz-") || l == "content-type" || l == "content-md5" {
			headers[l] = strings.Join(strings.Fields(strings.Join(vs, ",")), " ")
		}
	}
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, n := range names {
		canonicalHeaders.WriteString(n + ":" + headers[n] + "\n")
	}
	signed := strings.Join(names, ";")
	canonical := strings.Join([]string{req.Method, canonicalPath, req.URL.RawQuery, canonicalHeaders.String(), signed, hash}, "\n")
	scope := date + "/" + region + "/" + service + "/aws4_request"
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, sha256Hex([]byte(canonical))}, "\n")
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+keyID+"/"+scope+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(hmacSHA256(awsSigningKey(secret, date, region, service), toSign)))
	return nil
}

// awsSigningKey derives a day's SigV4 key for a region and service.
func awsSigningKey(secret, date, region, service string) []byte {
	k := hmacSHA256([]byte("AWS4"+secret), date)
	k = hmacSHA256(k, region)
	k = hmacSHA256(k, service)
	return hmacSHA256(k, "aws4_request")
}

// signAzure signs req with an Azure account key: Shared Key for Storage
// (blobs, queues, files, Data Lake) and Tables, or a Cosmos DB master key
// token.
func signAzure(req *http.Request, s *Signing, values map[string]string, body []byte, now time.Time) error {
	account := strings.TrimSpace(Expand(s.Account, values))
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(Expand(s.Key, values)))
	if err != nil || len(key) == 0 {
		return errors.New("the account key is not base64 text")
	}
	variant := orDefault(s.Variant, "storage")
	if account == "" && variant != "cosmos" {
		return errors.New("the credential names no storage account")
	}
	date := now.UTC().Format(http.TimeFormat)
	req.Header.Set("x-ms-date", date)
	if req.Header.Get("x-ms-version") == "" {
		req.Header.Set("x-ms-version", orDefault(s.Version, map[string]string{"storage": "2023-11-03", "table": "2019-02-02", "cosmos": "2018-12-31"}[variant]))
	}
	switch variant {
	case "cosmos":
		segs := strings.Split(strings.Trim(req.URL.Path, "/"), "/")
		kind, link := "", ""
		switch {
		case len(segs) == 1 && segs[0] == "":
		case len(segs)%2 == 0:
			kind, link = segs[len(segs)-2], strings.Join(segs, "/")
		default:
			kind, link = segs[len(segs)-1], strings.Join(segs[:len(segs)-1], "/")
		}
		toSign := strings.ToLower(req.Method) + "\n" + strings.ToLower(kind) + "\n" + link + "\n" + strings.ToLower(date) + "\n\n"
		req.Header.Set("Authorization", url.QueryEscape("type=master&ver=1.0&sig="+base64.StdEncoding.EncodeToString(hmacSHA256(key, toSign))))
		return nil
	case "table":
		resource := "/" + account + escapedOrRoot(req.URL)
		if comp := req.URL.Query().Get("comp"); comp != "" {
			resource += "?comp=" + comp
		}
		toSign := strings.Join([]string{req.Method, req.Header.Get("Content-MD5"), req.Header.Get("Content-Type"), date, resource}, "\n")
		req.Header.Set("Authorization", "SharedKey "+account+":"+base64.StdEncoding.EncodeToString(hmacSHA256(key, toSign)))
		return nil
	}
	length := ""
	if len(body) > 0 {
		length = fmt.Sprint(len(body))
	}
	h := func(k string) string { return req.Header.Get(k) }
	names := []string{}
	for k := range req.Header {
		if l := strings.ToLower(k); strings.HasPrefix(l, "x-ms-") {
			names = append(names, l)
		}
	}
	sort.Strings(names)
	var headers strings.Builder
	for _, n := range names {
		headers.WriteString(n + ":" + strings.Join(strings.Fields(req.Header.Get(n)), " ") + "\n")
	}
	resource := "/" + account + escapedOrRoot(req.URL)
	params := map[string][]string{}
	for k, vs := range req.URL.Query() {
		params[strings.ToLower(k)] = append(params[strings.ToLower(k)], vs...)
	}
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		vs := params[k]
		sort.Strings(vs)
		resource += "\n" + k + ":" + strings.Join(vs, ",")
	}
	toSign := strings.Join([]string{req.Method, h("Content-Encoding"), h("Content-Language"), length, h("Content-MD5"), h("Content-Type"), "",
		h("If-Modified-Since"), h("If-Match"), h("If-None-Match"), h("If-Unmodified-Since"), h("Range")}, "\n") + "\n" + headers.String() + resource
	req.Header.Set("Authorization", "SharedKey "+account+":"+base64.StdEncoding.EncodeToString(hmacSHA256(key, toSign)))
	return nil
}

func escapedOrRoot(u *url.URL) string {
	if p := u.EscapedPath(); p != "" {
		return p
	}
	return "/"
}

// SnowflakeIdentity is the account and user a Snowflake key-pair JWT
// names: upper case, the account without a locator's region.
func SnowflakeIdentity(account, user string) string {
	account = strings.ToUpper(strings.TrimSpace(account))
	if a, _, ok := strings.Cut(account, "."); ok {
		account = a
	}
	return account + "." + strings.ToUpper(strings.TrimSpace(user))
}

// signSnowflake signs a Snowflake key-pair JWT for req: issued by
// ACCOUNT.USER.SHA256:<public key fingerprint> for ACCOUNT.USER, RS256.
func signSnowflake(req *http.Request, s *Signing, values map[string]string, now time.Time) error {
	key, err := privateKey([]byte(Expand(s.Key, values)))
	if err != nil {
		return err
	}
	der, err := x509.MarshalPKIXPublicKey(key.Public())
	if err != nil {
		return errors.New("the private key's public key cannot be read")
	}
	sum := sha256.Sum256(der)
	who := SnowflakeIdentity(Expand(s.Account, values), Expand(s.User, values))
	token, err := SignJWT("RS256", []byte(Expand(s.Key, values)), "", map[string]any{"iss": who + ".SHA256:" + base64.StdEncoding.EncodeToString(sum[:]), "sub": who},
		jwtTTL(s.TTL), now)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Snowflake-Authorization-Token-Type", "KEYPAIR_JWT")
	return nil
}
