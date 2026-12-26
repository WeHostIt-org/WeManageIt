// Package cloudtest is a fake of the parts of Azure Key Vault, Entra ID and
// AWS Secrets Manager that Core uses. It keeps everything in memory. Its
// client reaches it under any host name, over TLS.
package cloudtest

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"time"
)

// AzureSecret is a Key Vault secret's current version.
type AzureSecret struct {
	Value       string            `json:"value"`
	ContentType string            `json:"contentType,omitempty"`
	Tags        map[string]string `json:"tags,omitempty"`
	Managed     bool              `json:"managed,omitempty"`
}

// AWSSecret is a Secrets Manager secret with its versions and the stage
// labels they have.
type AWSSecret struct {
	Versions map[string]string
	Stages   map[string]string
	Deleted  bool
}

// Current is the value people read.
func (s AWSSecret) Current() string { return s.Versions[s.Stages["AWSCURRENT"]] }

// Cloud is the fake's state. Change it inside Set.
type Cloud struct {
	*httptest.Server
	mu sync.Mutex
	// ClientSecret and AccessKey are the credentials it takes.
	ClientSecret, AccessKey string
	Azure                   map[string]AzureSecret
	// Recoverable are deleted names that cannot be used again yet.
	Recoverable []string
	AWS         map[string]*AWSSecret
	// Before, when set, runs once before the next change of a current
	// version: somebody else was faster.
	Before func(c *Cloud)
	// Refuse answers every request with this status and a message that
	// repeats the request.
	Refuse   int
	Requests []string
}

const token = "entra-token"

func New(clientSecret, accessKey string) *Cloud {
	c := &Cloud{ClientSecret: clientSecret, AccessKey: accessKey, Azure: map[string]AzureSecret{}, AWS: map[string]*AWSSecret{}}
	c.Server = httptest.NewTLSServer(http.HandlerFunc(c.serve))
	return c
}

// Set changes or reads the state.
func (c *Cloud) Set(change func(*Cloud)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	change(c)
}

// Client reaches the fake whatever host is asked for.
func (c *Cloud) Client() *http.Client {
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // the fake's own certificate
		DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, network, c.Listener.Addr().String())
		}}}
}

func reply(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (c *Cloud) serve(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	defer c.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	target := strings.TrimPrefix(r.Header.Get("X-Amz-Target"), "secretsmanager.")
	c.Requests = append(c.Requests, strings.TrimSpace(r.Method+" "+r.URL.Path+" "+target))
	switch {
	case c.Refuse != 0:
		reply(w, c.Refuse, map[string]any{"__type": "SomeException", "message": string(raw), "error": map[string]string{"code": "BadParameter", "message": string(raw)}})
	case strings.HasSuffix(r.URL.Path, "/oauth2/v2.0/token"):
		r.Body = io.NopCloser(strings.NewReader(string(raw)))
		if r.PostFormValue("client_secret") != c.ClientSecret {
			reply(w, 401, map[string]string{"error": "invalid_client", "error_description": string(raw)})
			return
		}
		reply(w, 200, map[string]any{"access_token": token, "expires_in": 3600})
	case strings.HasPrefix(r.URL.Path, "/secrets/"):
		c.azure(w, r, raw)
	case target != "":
		c.aws(w, r, target, raw)
	default:
		reply(w, 404, map[string]string{})
	}
}

func (c *Cloud) azure(w http.ResponseWriter, r *http.Request, raw []byte) {
	fail := func(status int, code string) {
		reply(w, status, map[string]any{"error": map[string]any{"code": code, "message": "about " + string(raw)}})
	}
	name := strings.TrimPrefix(r.URL.Path, "/secrets/")
	if r.Header.Get("Authorization") != "Bearer "+token {
		fail(401, "Unauthorized")
		return
	}
	s, ok := c.Azure[name]
	switch r.Method {
	case "GET":
		if !ok {
			fail(404, "SecretNotFound")
			return
		}
	case "PUT":
		if slices.Contains(c.Recoverable, name) {
			fail(409, "Conflict")
			return
		}
		s = AzureSecret{}
		_ = json.Unmarshal(raw, &s)
		c.Azure[name] = s
	case "DELETE":
		if !ok {
			fail(404, "SecretNotFound")
			return
		}
		delete(c.Azure, name)
		c.Recoverable = append(c.Recoverable, name)
	}
	reply(w, 200, struct {
		AzureSecret
		Attributes map[string]int64 `json:"attributes"`
	}{s, map[string]int64{"updated": time.Now().Unix()}})
}

func (c *Cloud) aws(w http.ResponseWriter, r *http.Request, action string, raw []byte) {
	fail := func(code string) {
		reply(w, 400, map[string]string{"__type": "com.amazonaws.secretsmanager#" + code, "message": "about " + string(raw)})
	}
	if !strings.Contains(r.Header.Get("Authorization"), "Credential="+c.AccessKey+"/") {
		fail("UnrecognizedClientException")
		return
	}
	var in struct {
		Name, SecretId, SecretString, ClientRequestToken string
		VersionStage, MoveToVersionId                    string
		RemoveFromVersionId                              string
		VersionStages                                    []string
	}
	_ = json.Unmarshal(raw, &in)
	s := c.AWS[in.SecretId+in.Name]
	switch {
	case action == "CreateSecret":
		if s != nil && s.Deleted {
			fail("InvalidRequestException")
			return
		}
		if s != nil {
			fail("ResourceExistsException")
			return
		}
		c.AWS[in.Name] = &AWSSecret{Versions: map[string]string{in.ClientRequestToken: in.SecretString}, Stages: map[string]string{"AWSCURRENT": in.ClientRequestToken}}
		reply(w, 200, map[string]string{"Name": in.Name})
		return
	case s == nil:
		fail("ResourceNotFoundException")
		return
	case s.Deleted:
		fail("InvalidRequestException")
		return
	}
	switch action {
	case "GetSecretValue":
		reply(w, 200, map[string]any{"SecretString": s.Current(), "VersionId": s.Stages["AWSCURRENT"], "CreatedDate": 1767323045.5})
	case "PutSecretValue":
		s.Versions[in.ClientRequestToken] = in.SecretString
		for _, stage := range in.VersionStages {
			s.Stages[stage] = in.ClientRequestToken
		}
		reply(w, 200, map[string]string{})
	case "UpdateSecretVersionStage":
		if before := c.Before; before != nil {
			c.Before = nil
			before(c)
		}
		if s.Stages[in.VersionStage] != in.RemoveFromVersionId {
			fail("InvalidParameterException")
			return
		}
		if in.MoveToVersionId == "" {
			delete(s.Stages, in.VersionStage)
		} else {
			s.Stages[in.VersionStage] = in.MoveToVersionId
			if in.VersionStage == "AWSCURRENT" {
				s.Stages["AWSPREVIOUS"] = in.RemoveFromVersionId
			}
		}
		reply(w, 200, map[string]string{})
	case "DeleteSecret":
		s.Deleted = true
		reply(w, 200, map[string]string{})
	default:
		fail("InvalidAction")
	}
}
