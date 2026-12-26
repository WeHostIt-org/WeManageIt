// Package cloudtest is a fake of the parts of Azure Key Vault, Entra ID and
// AWS Secrets Manager that Core uses. It keeps everything in memory. Its
// client reaches it under any host name, over TLS.
package cloudtest

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"fmt"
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
	// Version is this one's; Old are the ones before it, the oldest first.
	Version string        `json:"-"`
	Old     []AzureSecret `json:"-"`
	// Off: the version is disabled.
	Off bool `json:"-"`
	// NotBefore and Expires are its dates, 0 for none.
	NotBefore int64 `json:"-"`
	Expires   int64 `json:"-"`
}

// Add makes s the current version of a secret.
func (c *Cloud) Add(name string, s AzureSecret) AzureSecret {
	c.versions++
	s.Version = fmt.Sprintf("v%d", c.versions)
	if was, ok := c.Azure[name]; ok {
		s.Old = append(slices.Clone(was.Old), was)
		s.Old[len(s.Old)-1].Old = nil
	}
	c.Azure[name] = s
	return s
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
	versions    int
	// Before, when set, runs once before the next change of a current
	// version: somebody else was faster. After runs once after the next new
	// Key Vault version.
	After func(c *Cloud)
	// NoList refuses to list a secret's versions, NoPatch to change one and
	// NoPut to make one.
	NoList, NoPatch, NoPut bool
	// Lose carries out the next write and breaks before it answers. Broken
	// then refuses everything after it.
	Lose, Broken bool
	Before       func(c *Cloud)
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
	if c.Lose && (r.Method == "PUT" || target == "CreateSecret" || target == "PutSecretValue") {
		c.Lose = false
		unheard := w
		w = httptest.NewRecorder()
		defer func() {
			reply(unheard, 502, map[string]string{})
			if c.Broken {
				c.Refuse = 500
			}
		}()
	}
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
	name, version, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/secrets/"), "/")
	if r.Header.Get("Authorization") != "Bearer "+token {
		fail(401, "Unauthorized")
		return
	}
	type attributes struct {
		Updated   int64 `json:"updated"`
		Created   int64 `json:"created"`
		Enabled   bool  `json:"enabled"`
		NotBefore int64 `json:"nbf,omitempty"`
		Expires   int64 `json:"exp,omitempty"`
	}
	type item struct {
		ID string `json:"id"`
		AzureSecret
		Attributes attributes `json:"attributes"`
	}
	describe := func(s AzureSecret) item {
		var n int64
		_, _ = fmt.Sscanf(s.Version, "v%d", &n)
		return item{"https://" + r.Host + "/secrets/" + name + "/" + s.Version, s, attributes{time.Now().Unix(), n, !s.Off, s.NotBefore, s.Expires}}
	}
	if r.Method == "PUT" && c.Before != nil {
		before := c.Before
		c.Before = nil
		before(c)
	}
	s, ok := c.Azure[name]
	if version == "versions" && c.NoList || r.Method == "PATCH" && c.NoPatch || r.Method == "PUT" && c.NoPut {
		fail(403, "Forbidden")
		return
	}
	if !ok && version == "versions" {
		reply(w, 200, map[string]any{"value": []item{}})
		return
	}
	if !ok && r.Method != "PUT" {
		fail(404, "SecretNotFound")
		return
	}
	if ok && s.Version == "" {
		s = c.Add(name, s)
		s.Old = nil
		c.Azure[name] = s
	}
	switch {
	case r.Method == "GET" && version == "versions":
		list := []item{}
		for _, v := range append(slices.Clone(s.Old), s) {
			v.Value = ""
			list = append(list, describe(v))
		}
		reply(w, 200, map[string]any{"value": list})
		return
	case version != "":
		i := slices.IndexFunc(s.Old, func(v AzureSecret) bool { return v.Version == version })
		at := &s
		if i >= 0 {
			at = &s.Old[i]
		} else if s.Version != version {
			fail(404, "SecretNotFound")
			return
		}
		if r.Method == "PATCH" {
			at.Off = strings.Contains(string(raw), `"enabled":false`)
			c.Azure[name] = s
		}
		reply(w, 200, describe(*at))
		return
	case r.Method == "PUT":
		if slices.Contains(c.Recoverable, name) {
			fail(409, "Conflict")
			return
		}
		s = AzureSecret{}
		_ = json.Unmarshal(raw, &s)
		var dates struct {
			Attributes attributes `json:"attributes"`
		}
		_ = json.Unmarshal(raw, &dates)
		s.NotBefore, s.Expires = dates.Attributes.NotBefore, dates.Attributes.Expires
		s = c.Add(name, s)
		if after := c.After; after != nil {
			c.After = nil
			after(c)
		}
	case r.Method == "DELETE":
		delete(c.Azure, name)
		c.Recoverable = append(c.Recoverable, name)
	}
	reply(w, 200, describe(s))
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
