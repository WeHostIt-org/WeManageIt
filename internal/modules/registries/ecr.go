package registries

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"wemanageit/internal/awssig"
)

// Amazon ECR issues 12-hour registry passwords in exchange for an access key,
// so WeManageIt stores the key and fetches a fresh token whenever it is used.

var ecrAddress = regexp.MustCompile(`^(\d{12})\.dkr\.ecr\.([a-z0-9-]+)\.amazonaws\.com$`)

// signV4 adds an AWS Signature Version 4 Authorization header.
func signV4(r *http.Request, body []byte, accessKey, secretKey, region, service string, now time.Time) {
	awssig.Sign(r, body, accessKey, secretKey, region, service, now)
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
	res, err := m.client("", false).Do(req)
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
