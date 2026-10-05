package registries

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Amazon ECR issues 12-hour registry passwords in exchange for an access key,
// so WeManageIt stores the key and fetches a fresh token whenever it is used.

var ecrAddress = regexp.MustCompile(`^(\d{12})\.dkr\.ecr\.([a-z0-9-]+)\.amazonaws\.com$`)

func hmacSHA256(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

// awsEscape percent-encodes as RFC 3986 requires (spaces as %20).
func awsEscape(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

func sha256Hex(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// signV4 adds an AWS Signature Version 4 Authorization header for a request
// whose headers (other than Authorization) are already set.
func signV4(r *http.Request, body []byte, accessKey, secretKey, region, service string, now time.Time) {
	stamp := now.UTC().Format("20060102T150405Z")
	day := stamp[:8]
	r.Header.Set("X-Amz-Date", stamp)
	host := r.Host
	if host == "" {
		host = r.URL.Host
	}
	headers := map[string]string{"host": host}
	for k, v := range r.Header {
		headers[strings.ToLower(k)] = strings.Join(v, ",")
	}
	names := make([]string, 0, len(headers))
	for k := range headers {
		names = append(names, k)
	}
	sort.Strings(names)
	var canonicalHeaders strings.Builder
	for _, k := range names {
		canonicalHeaders.WriteString(k + ":" + strings.TrimSpace(headers[k]) + "\n")
	}
	signed := strings.Join(names, ";")
	query := r.URL.Query()
	keys := make([]string, 0, len(query))
	for k := range query {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var pairs []string
	for _, k := range keys {
		for _, v := range query[k] {
			pairs = append(pairs, awsEscape(k)+"="+awsEscape(v))
		}
	}
	path := r.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	canonical := strings.Join([]string{r.Method, path, strings.Join(pairs, "&"), canonicalHeaders.String(), signed, sha256Hex(body)}, "\n")
	scope := day + "/" + region + "/" + service + "/aws4_request"
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + sha256Hex([]byte(canonical))
	key := hmacSHA256([]byte("AWS4"+secretKey), day)
	key = hmacSHA256(key, region)
	key = hmacSHA256(key, service)
	key = hmacSHA256(key, "aws4_request")
	signature := hex.EncodeToString(hmacSHA256(key, toSign))
	r.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+accessKey+"/"+scope+", SignedHeaders="+signed+", Signature="+signature)
}

// ecrCall invokes one ECR JSON API operation.
func (m *Module) ecrCall(ctx context.Context, region, accessKey, secretKey, operation string, in, out any) error {
	body, _ := json.Marshal(in)
	endpoint := "https://api.ecr." + region + ".amazonaws.com/"
	if m.ECREndpoint != nil {
		endpoint = m.ECREndpoint(region)
	}
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-amz-json-1.1")
	req.Header.Set("X-Amz-Target", "AmazonEC2ContainerRegistry_V20150921."+operation)
	signV4(req, body, accessKey, secretKey, region, "ecr", time.Now())
	res, err := m.client("").Do(req)
	if err != nil {
		return fmt.Errorf("Cannot reach Amazon ECR: %w", err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode != 200 {
		var e struct {
			Type    string `json:"__type"`
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &e)
		if e.Message == "" {
			e.Message = http.StatusText(res.StatusCode)
		}
		return errors.New("Amazon ECR: " + e.Message)
	}
	return json.Unmarshal(data, out)
}

// ecrPassword exchanges the stored access key for a registry password.
func (m *Module) ecrPassword(ctx context.Context, region, accessKey, secretKey string) (string, error) {
	var out struct {
		AuthorizationData []struct {
			AuthorizationToken string `json:"authorizationToken"`
		} `json:"authorizationData"`
	}
	if err := m.ecrCall(ctx, region, accessKey, secretKey, "GetAuthorizationToken", map[string]any{}, &out); err != nil {
		return "", err
	}
	if len(out.AuthorizationData) == 0 {
		return "", errors.New("Amazon ECR returned no authorization token")
	}
	raw, err := base64.StdEncoding.DecodeString(out.AuthorizationData[0].AuthorizationToken)
	user, password, ok := strings.Cut(string(raw), ":")
	if err != nil || !ok || user != "AWS" {
		return "", errors.New("Amazon ECR returned an invalid authorization token")
	}
	return password, nil
}

func (m *Module) ecrRepositories(ctx context.Context, region, accessKey, secretKey string) ([]string, error) {
	var names []string
	token := ""
	for page := 0; page < 10; page++ {
		in := map[string]any{"maxResults": 1000}
		if token != "" {
			in["nextToken"] = token
		}
		var out struct {
			Repositories []struct {
				RepositoryName string `json:"repositoryName"`
			} `json:"repositories"`
			NextToken string `json:"nextToken"`
		}
		if err := m.ecrCall(ctx, region, accessKey, secretKey, "DescribeRepositories", in, &out); err != nil {
			return nil, err
		}
		for _, r := range out.Repositories {
			names = append(names, r.RepositoryName)
		}
		if token = out.NextToken; token == "" {
			break
		}
	}
	return names, nil
}
