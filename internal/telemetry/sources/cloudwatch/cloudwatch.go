// Package cloudwatch is the Amazon CloudWatch data source: metrics through
// GetMetricData (metric statistics, metric math and SEARCH expressions) and
// logs through CloudWatch Logs Insights.
//
// It speaks to AWS directly, without the AWS SDK: requests are signed with
// a hand-written Signature Version 4 (sigv4.go) and sent through the
// framework's guarded client like every other external source.
//
// Protocols. CloudWatch metrics (service "monitoring") are called with the
// AWS JSON 1.0 protocol, which CloudWatch has accepted since 2023: a POST
// to the service root with X-Amz-Target GraniteServiceVersion20100801.<Op>
// and Content-Type application/x-amz-json-1.0; times travel as epoch
// seconds. Should an endpoint ever refuse JSON, the fallback is the older
// Query API (form-encoded Action=GetMetricData with an XML response); it is
// deliberately not implemented alongside. CloudWatch Logs only speaks AWS
// JSON 1.1 (X-Amz-Target Logs_20140328.<Op>). STS AssumeRole uses the
// Query API (a signed GET) and answers in XML.
package cloudwatch

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/telemetry/guard"
	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourceutil"
)

func init() {
	sources.Register(sources.Kind{
		ID:            "cloudwatch",
		Name:          "Amazon CloudWatch",
		Description:   "Chart Amazon CloudWatch metrics (statistics, metric math and search expressions) and query CloudWatch Logs with Logs Insights. Connects with an access key, optionally assuming an IAM role.",
		Caps:          sources.Capabilities{Metrics: true, Logs: true, Tables: true, Alerting: true},
		QueryLanguage: "cloudwatch",
		SecretFields:  []string{"accessKey", "secretKey"},
		SettingFields: []sources.SettingField{
			{Name: "region", Label: "Default region", Type: "string", Help: "The AWS region to query, such as us-east-1."},
			{Name: "authType", Label: "Authentication", Type: "select", Options: []string{"keys", "assumeRole"}, Help: "keys signs with the access key; assumeRole uses the access key to assume an IAM role first."},
			{Name: "assumeRoleArn", Label: "Assume role ARN", Type: "string", Help: "The IAM role to assume, such as arn:aws:iam::123456789012:role/grafana-reader."},
			{Name: "externalId", Label: "External ID", Type: "string", Help: "The external ID the role's trust policy requires, if any."},
			{Name: "endpoint", Label: "Endpoint", Type: "string", Help: "Leave empty to use AWS's regional endpoints. Set it to send every call (metrics, logs and STS) to one base URL, such as a VPC endpoint."},
			{Name: "timeout", Label: "Timeout (seconds)", Type: "number", Help: "At most 30. Logs Insights queries are stopped when they run longer."},
		},
		URLRequired:       false,
		PluginCredentials: true,
		New: func(cfg sources.Config, deps sources.Deps) (sources.Source, error) {
			return New(cfg, deps)
		},
	})
}

// regionPattern accepts AWS region names only (us-east-1, eu-central-2,
// us-gov-west-1, us-isob-east-1, cn-north-1), so a region can never change
// the host a request goes to.
var regionPattern = regexp.MustCompile(`^[a-z]{2}(-[a-z]+)+-\d{1,2}$`)

// rolePattern is the shape of an IAM role ARN.
var rolePattern = regexp.MustCompile(`^arn:aws[a-z-]*:iam::\d{12}:role/[\w+=,.@/-]{1,512}$`)

// Source is a CloudWatch data source.
type Source struct {
	cfg      sources.Config
	deps     sources.Deps
	region   string
	endpoint string
	timeout  time.Duration

	mu      sync.Mutex
	temp    Credentials
	expires time.Time
}

// New checks the settings and builds a source.
func New(cfg sources.Config, deps sources.Deps) (*Source, error) {
	region := strings.TrimSpace(cfg.Setting("region"))
	if region == "" {
		return nil, errors.New("CloudWatch needs a region, such as us-east-1")
	}
	if !regionPattern.MatchString(region) {
		return nil, fmt.Errorf("%q is not an AWS region name", region)
	}
	endpoint := strings.TrimSpace(cfg.Setting("endpoint"))
	if endpoint != "" {
		if err := guard.ValidURL(endpoint); err != nil {
			return nil, fmt.Errorf("endpoint: %v", err)
		}
	}
	switch cfg.Setting("authType") {
	case "", "keys":
	case "assumeRole":
		if !rolePattern.MatchString(strings.TrimSpace(cfg.Setting("assumeRoleArn"))) {
			return nil, errors.New("assumeRole needs an IAM role ARN, such as arn:aws:iam::123456789012:role/reader")
		}
	default:
		return nil, fmt.Errorf("unknown authentication %q: use keys or assumeRole", cfg.Setting("authType"))
	}
	return &Source{cfg: cfg, deps: deps, region: region, endpoint: endpoint, timeout: sourceutil.Timeout(cfg)}, nil
}

// serviceURL is a service's base URL: the endpoint setting, or AWS's
// regional endpoint.
func (s *Source) serviceURL(service string) string {
	if s.endpoint != "" {
		return s.endpoint
	}
	domain := ".amazonaws.com"
	if strings.HasPrefix(s.region, "cn-") {
		domain = ".amazonaws.com.cn"
	}
	return "https://" + service + "." + s.region + domain
}

// client is a sourceutil client for one service whose Auth signs requests
// with creds over body.
func (s *Source) client(service string, creds Credentials, body []byte) *sourceutil.Client {
	cfg := s.cfg
	cfg.URL = s.serviceURL(service)
	c := sourceutil.NewClient(cfg, s.deps)
	c.Timeout = s.timeout
	c.Auth = func(req *http.Request) { Sign(req, body, creds, s.region, service, time.Now()) }
	return c
}

// redactor is a client used only to scrub errors.
func (s *Source) redactor() *sourceutil.Client { return sourceutil.NewClient(s.cfg, s.deps) }

// baseCredentials are the configured access key.
func (s *Source) baseCredentials() (Credentials, error) {
	ak := strings.TrimSpace(s.cfg.Secrets["accessKey"])
	sk := strings.TrimSpace(s.cfg.Secrets["secretKey"])
	if ak == "" || sk == "" {
		return Credentials{}, errors.New("CloudWatch needs an access key and a secret key")
	}
	return Credentials{AccessKeyID: ak, SecretAccessKey: sk}, nil
}

// credentials returns the credentials to sign with: the access key, or the
// assumed role's temporary credentials, cached until five minutes before
// they expire.
func (s *Source) credentials(ctx context.Context) (Credentials, error) {
	base, err := s.baseCredentials()
	if err != nil {
		return Credentials{}, err
	}
	if s.cfg.Setting("authType") != "assumeRole" {
		return base, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.temp.AccessKeyID != "" && time.Now().Before(s.expires.Add(-5*time.Minute)) {
		return s.temp, nil
	}
	creds, exp, err := s.assumeRole(ctx, base)
	if err != nil {
		return Credentials{}, err
	}
	s.temp, s.expires = creds, exp
	return creds, nil
}

type assumeRoleResponse struct {
	Credentials struct {
		AccessKeyID     string `xml:"AccessKeyId"`
		SecretAccessKey string `xml:"SecretAccessKey"`
		SessionToken    string `xml:"SessionToken"`
		Expiration      string `xml:"Expiration"`
	} `xml:"AssumeRoleResult>Credentials"`
}

type xmlError struct {
	Code    string `xml:"Error>Code"`
	Message string `xml:"Error>Message"`
}

// assumeRole calls STS AssumeRole (Query API, signed GET, XML answer).
func (s *Source) assumeRole(ctx context.Context, base Credentials) (Credentials, time.Time, error) {
	q := url.Values{}
	q.Set("Action", "AssumeRole")
	q.Set("Version", "2011-06-15")
	q.Set("RoleArn", strings.TrimSpace(s.cfg.Setting("assumeRoleArn")))
	q.Set("RoleSessionName", "wemanageit")
	q.Set("DurationSeconds", "3600")
	if ext := strings.TrimSpace(s.cfg.Setting("externalId")); ext != "" {
		q.Set("ExternalId", ext)
	}
	c := s.client("sts", base, nil)
	req, err := c.NewRequest(ctx, http.MethodGet, "/", q, nil)
	if err != nil {
		return Credentials{}, time.Time{}, err
	}
	// STS answers JSON when asked for it; the XML form is the documented one.
	req.Header.Set("Accept", "text/xml")
	b, err := c.Do(ctx, req)
	if err != nil {
		var he *sourceutil.HTTPError
		if errors.As(err, &he) {
			var xe xmlError
			if xml.Unmarshal(b, &xe) == nil && xe.Code != "" {
				he.Message = c.Redact(strings.TrimSpace(xe.Code + ": " + xe.Message))
			}
			return Credentials{}, time.Time{}, fmt.Errorf("assuming the role failed: %w", he)
		}
		return Credentials{}, time.Time{}, fmt.Errorf("assuming the role failed: %w", err)
	}
	var res assumeRoleResponse
	if err := xml.Unmarshal(b, &res); err != nil || res.Credentials.AccessKeyID == "" || res.Credentials.SecretAccessKey == "" {
		return Credentials{}, time.Time{}, errors.New("assuming the role failed: STS returned no credentials")
	}
	exp, err := time.Parse(time.RFC3339, strings.TrimSpace(res.Credentials.Expiration))
	if err != nil {
		exp = time.Now().Add(15 * time.Minute)
	}
	return Credentials{
		AccessKeyID:     res.Credentials.AccessKeyID,
		SecretAccessKey: res.Credentials.SecretAccessKey,
		SessionToken:    res.Credentials.SessionToken,
	}, exp, nil
}

// call sends one AWS JSON protocol operation: target is the full
// X-Amz-Target and contentType the protocol's (application/x-amz-json-1.0
// or -1.1).
func (s *Source) call(ctx context.Context, service, target, contentType string, in, out any) error {
	creds, err := s.credentials(ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	c := s.client(service, creds, body)
	req, err := c.NewRequest(ctx, http.MethodPost, "/", nil, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("X-Amz-Target", target)
	b, err := c.Do(ctx, req)
	if err != nil {
		var he *sourceutil.HTTPError
		if errors.As(err, &he) {
			if msg := awsErrorMessage(b); msg != "" {
				he.Message = c.Redact(msg)
			}
			return he
		}
		return err
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(b, out); err != nil {
		return fmt.Errorf("AWS returned a response that is not valid JSON: %s", c.Redact(err.Error()))
	}
	return nil
}

// awsErrorMessage reads an AWS JSON error body
// ({"__type":"com.amazonaws...#ValidationException","message":"..."}) as
// "ValidationException: ...".
func awsErrorMessage(b []byte) string {
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return sourceutil.ErrorMessage(b)
	}
	typ, _ := m["__type"].(string)
	if i := strings.LastIndexAny(typ, "#"); i >= 0 {
		typ = typ[i+1:]
	}
	if i := strings.Index(typ, ":"); i >= 0 {
		typ = typ[:i]
	}
	msg := sourceutil.ErrorMessage(b)
	switch {
	case typ != "" && msg != "" && !strings.HasPrefix(msg, "{"):
		return typ + ": " + msg
	case typ != "":
		return typ
	}
	return msg
}

// Query runs every visible target.
func (s *Source) Query(ctx context.Context, req sources.Request) ([]model.Frame, error) {
	var frames []model.Frame
	for _, q := range sourceutil.Visible(req.Queries) {
		var t Target
		if err := sourceutil.Decode(q, &t); err != nil {
			return nil, s.redactor().Scrub(err)
		}
		var (
			fs  []model.Frame
			err error
		)
		if strings.EqualFold(t.QueryMode, "Logs") {
			fs, err = s.logs(ctx, req, q, t)
		} else {
			fs, err = s.metrics(ctx, req, q, t)
		}
		if err != nil {
			return nil, s.redactor().Scrub(fmt.Errorf("query %s: %w", sourceutil.RefID(q), err))
		}
		frames = append(frames, fs...)
	}
	return frames, nil
}

// Health lists metrics (one page) to prove the region, the credentials and
// the role work.
func (s *Source) Health(ctx context.Context) error {
	var out listMetricsResponse
	if err := s.call(ctx, "monitoring", metricsTarget+"ListMetrics", metricsContentType, map[string]any{}, &out); err != nil {
		return s.redactor().Scrub(err)
	}
	return nil
}
