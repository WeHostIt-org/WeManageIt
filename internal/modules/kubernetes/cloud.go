package kubernetes

import (
	"context"
	"crypto"
	"crypto/hmac"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/modules/environments"
	"wemanageit/internal/platform"
)

// Managed clusters: EKS, AKS and GKE, signed in to with the provider's own
// credentials instead of a long-lived Kubernetes token.
//
//	eks  an AWS access key; the cluster token is a presigned STS
//	     GetCallerIdentity request (as aws eks get-token makes), the EKS
//	     API is signed with Signature Version 4
//	aks  an Entra ID service principal; tokens for the AKS server
//	     application and for Azure Resource Manager
//	gke  a Google service account key; an OAuth access token from a signed
//	     JWT, for the cluster and the GKE API
//
// Tokens are kept until shortly before they expire. Lifecycle covers the
// control plane version, node pools and upgrades through each provider's
// API.

const (
	aksServerApp = "6dae42f8-4368-4678-94ff-3960e28e3630"
	googleScope  = "https://www.googleapis.com/auth/cloud-platform"
)

var (
	awsRegion  = regexp.MustCompile(`^[a-z]{2}(-gov)?-[a-z]+-[0-9]$`)
	cloudName  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)
	azureID    = regexp.MustCompile(`^[0-9a-fA-F-]{36}$`)
	gcpProject = regexp.MustCompile(`^[a-z][a-z0-9-]{4,29}$`)
	gcpZone    = regexp.MustCompile(`^[a-z]+-[a-z]+[0-9](-[a-z])?$`)
	minorVer   = regexp.MustCompile(`^v?(\d+)\.(\d+)`)
)

// cloudURL is a provider endpoint; CloudEndpoints replaces them in tests.
func (m *Module) cloudURL(name, region string) string {
	if u := m.CloudEndpoints[name]; u != "" {
		return strings.TrimRight(u, "/")
	}
	switch name {
	case "sts":
		return "https://sts." + region + ".amazonaws.com"
	case "eks":
		return "https://eks." + region + ".amazonaws.com"
	case "aad":
		return "https://login.microsoftonline.com"
	case "arm":
		return "https://management.azure.com"
	case "google-token":
		return "https://oauth2.googleapis.com/token"
	case "gke":
		return "https://container.googleapis.com"
	}
	return ""
}

func validateCloud(a *environments.CloudAuth) error {
	if !cloudName.MatchString(a.Cluster) {
		return errors.New("Name the cluster as the provider knows it")
	}
	switch a.Provider {
	case "eks":
		if !awsRegion.MatchString(a.Region) {
			return errors.New("Give the AWS region, such as eu-west-1")
		}
		if len(a.AccessKeyID) < 16 || len(a.AccessKeyID) > 128 || a.SecretAccessKey == "" {
			return errors.New("Give an AWS access key ID and secret access key")
		}
	case "aks":
		if !azureID.MatchString(a.TenantID) || !azureID.MatchString(a.ClientID) || !azureID.MatchString(a.SubscriptionID) || a.ClientSecret == "" {
			return errors.New("Give the tenant, client and subscription IDs and the client secret of a service principal")
		}
		if !cloudName.MatchString(a.ResourceGroup) {
			return errors.New("Give the cluster's resource group")
		}
	case "gke":
		if !gcpProject.MatchString(a.Project) || !gcpZone.MatchString(a.Location) {
			return errors.New("Give the Google Cloud project and the cluster's region or zone, such as europe-west1")
		}
		if _, err := serviceAccount(a.ServiceAccountJSON); err != nil {
			return err
		}
	default:
		return errors.New("The provider is eks, aks or gke")
	}
	return nil
}

// ---- Signing ----

func hmacSHA(key []byte, data string) []byte {
	h := hmac.New(sha256.New, key)
	h.Write([]byte(data))
	return h.Sum(nil)
}

func sha256Hex(b []byte) string {
	s := sha256.Sum256(b)
	return hex.EncodeToString(s[:])
}

// awsEscape is SigV4's URI encoding.
func awsEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

func canonicalQuery(q url.Values) string {
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := []string{}
	for _, k := range keys {
		for _, v := range q[k] {
			parts = append(parts, awsEscape(k)+"="+awsEscape(v))
		}
	}
	return strings.Join(parts, "&")
}

func awsSigningKey(secret, date, region, service string) []byte {
	k := hmacSHA([]byte("AWS4"+secret), date)
	k = hmacSHA(k, region)
	k = hmacSHA(k, service)
	return hmacSHA(k, "aws4_request")
}

// eksToken presigns STS GetCallerIdentity for the cluster, valid for 15
// minutes, the way aws eks get-token does.
func eksToken(a environments.CloudAuth, stsBase string, now time.Time) string {
	u, _ := url.Parse(stsBase + "/")
	amzDate, date := now.UTC().Format("20060102T150405Z"), now.UTC().Format("20060102")
	scope := date + "/" + a.Region + "/sts/aws4_request"
	q := url.Values{"Action": {"GetCallerIdentity"}, "Version": {"2011-06-15"}, "X-Amz-Algorithm": {"AWS4-HMAC-SHA256"},
		"X-Amz-Credential": {a.AccessKeyID + "/" + scope}, "X-Amz-Date": {amzDate}, "X-Amz-Expires": {"60"}, "X-Amz-SignedHeaders": {"host;x-k8s-aws-id"}}
	canonical := strings.Join([]string{"GET", "/", canonicalQuery(q), "host:" + u.Host, "x-k8s-aws-id:" + a.Cluster, "", "host;x-k8s-aws-id", sha256Hex(nil)}, "\n")
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, sha256Hex([]byte(canonical))}, "\n")
	q.Set("X-Amz-Signature", hex.EncodeToString(hmacSHA(awsSigningKey(a.SecretAccessKey, date, a.Region, "sts"), toSign)))
	u.RawQuery = canonicalQuery(q)
	return "k8s-aws-v1." + base64.RawURLEncoding.EncodeToString([]byte(u.String()))
}

// signAWS signs a request to an AWS API with Signature Version 4.
func signAWS(req *http.Request, body []byte, a environments.CloudAuth, service string, now time.Time) {
	amzDate, date := now.UTC().Format("20060102T150405Z"), now.UTC().Format("20060102")
	scope := date + "/" + a.Region + "/" + service + "/aws4_request"
	hash := sha256Hex(body)
	req.Header.Set("X-Amz-Date", amzDate)
	req.Header.Set("X-Amz-Content-Sha256", hash)
	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	headers := "host:" + req.URL.Host + "\nx-amz-content-sha256:" + hash + "\nx-amz-date:" + amzDate + "\n"
	signed := "host;x-amz-content-sha256;x-amz-date"
	canonical := strings.Join([]string{req.Method, path, canonicalQuery(req.URL.Query()), headers, signed, hash}, "\n")
	toSign := strings.Join([]string{"AWS4-HMAC-SHA256", amzDate, scope, sha256Hex([]byte(canonical))}, "\n")
	sig := hex.EncodeToString(hmacSHA(awsSigningKey(a.SecretAccessKey, date, a.Region, service), toSign))
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+a.AccessKeyID+"/"+scope+", SignedHeaders="+signed+", Signature="+sig)
}

type googleKey struct {
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	key         *rsa.PrivateKey
}

func serviceAccount(raw string) (googleKey, error) {
	var k googleKey
	if err := json.Unmarshal([]byte(raw), &k); err != nil || k.ClientEmail == "" || k.PrivateKey == "" {
		return k, errors.New("Paste the service account's JSON key")
	}
	block, _ := pem.Decode([]byte(k.PrivateKey))
	if block == nil {
		return k, errors.New("The service account key has no private key")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		if k.key, err = x509.ParsePKCS1PrivateKey(block.Bytes); err != nil {
			return k, errors.New("The service account's private key cannot be read")
		}
		return k, nil
	}
	rk, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return k, errors.New("The service account key is not an RSA key")
	}
	k.key = rk
	return k, nil
}

// ---- Tokens ----

type cloudToken struct {
	token   string
	expires time.Time
}

func (m *Module) httpClient() *http.Client {
	if m.HTTP != nil {
		return m.HTTP
	}
	return &http.Client{Timeout: 30 * time.Second}
}

// oauthToken posts a token request and reads access_token and expires_in.
func (m *Module) oauthToken(ctx context.Context, endpoint string, form url.Values) (string, time.Duration, error) {
	req, _ := http.NewRequestWithContext(ctx, "POST", endpoint, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := m.httpClient().Do(req)
	if err != nil {
		return "", 0, err
	}
	defer res.Body.Close()
	var out struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   any    `json:"expires_in"`
		Error       string `json:"error"`
		Description string `json:"error_description"`
	}
	_ = json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&out)
	if res.StatusCode != 200 || out.AccessToken == "" {
		return "", 0, fmt.Errorf("sign-in refused: %s", firstOf(out.Description, out.Error, res.Status))
	}
	secs := 3600
	switch v := out.ExpiresIn.(type) {
	case float64:
		secs = int(v)
	case string:
		secs, _ = strconv.Atoi(v)
	}
	return out.AccessToken, time.Duration(secs) * time.Second, nil
}

// providerToken returns a token for the cluster (api false) or for the
// provider's management API (api true; AKS and GKE).
func (m *Module) providerToken(ctx context.Context, env string, a environments.CloudAuth, api bool) (string, error) {
	key := env + "/" + a.Provider + "/" + strconv.FormatBool(api) + "/" + sha256Hex([]byte(a.AccessKeyID + a.SecretAccessKey + a.ClientID + a.ClientSecret + a.ServiceAccountJSON))[:16]
	if v, ok := m.cloudTokens.Load(key); ok {
		if t := v.(cloudToken); t.expires.After(m.now().Add(time.Minute)) {
			return t.token, nil
		}
	}
	var token string
	var life time.Duration
	var err error
	switch a.Provider {
	case "eks":
		token, life = eksToken(a, m.cloudURL("sts", a.Region), m.now()), 14*time.Minute
	case "aks":
		scope := aksServerApp + "/.default"
		if api {
			scope = "https://management.azure.com/.default"
		}
		token, life, err = m.oauthToken(ctx, m.cloudURL("aad", "")+"/"+url.PathEscape(a.TenantID)+"/oauth2/v2.0/token",
			url.Values{"grant_type": {"client_credentials"}, "client_id": {a.ClientID}, "client_secret": {a.ClientSecret}, "scope": {scope}})
	case "gke":
		var k googleKey
		if k, err = serviceAccount(a.ServiceAccountJSON); err != nil {
			return "", err
		}
		endpoint := m.cloudURL("google-token", "")
		now := m.now()
		head := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
		claims, _ := json.Marshal(map[string]any{"iss": k.ClientEmail, "scope": googleScope, "aud": endpoint, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix()})
		unsigned := head + "." + base64.RawURLEncoding.EncodeToString(claims)
		digest := sha256.Sum256([]byte(unsigned))
		sig, serr := rsa.SignPKCS1v15(rand.Reader, k.key, crypto.SHA256, digest[:])
		if serr != nil {
			return "", serr
		}
		token, life, err = m.oauthToken(ctx, endpoint, url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "assertion": {unsigned + "." + base64.RawURLEncoding.EncodeToString(sig)}})
	default:
		return "", errors.New("Unknown cloud provider " + a.Provider)
	}
	if err != nil {
		return "", fmt.Errorf("Could not sign in to %s: %v", providerNames[a.Provider], err)
	}
	m.cloudTokens.Store(key, cloudToken{token, m.now().Add(life)})
	return token, nil
}

// CloudToken is the environments module's hook for managed clusters.
func (m *Module) CloudToken(ctx context.Context, env string, a environments.CloudAuth) (string, error) {
	return m.providerToken(ctx, env, a, false)
}

var providerNames = map[string]string{"eks": "Amazon EKS", "aks": "Azure AKS", "gke": "Google GKE"}

// ---- Provider APIs ----

// cloudCall sends a request to a provider's management API.
func (m *Module) cloudCall(ctx context.Context, env string, a environments.CloudAuth, method, u string, body any, out any) error {
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, u, strings.NewReader(string(raw)))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if a.Provider == "eks" {
		signAWS(req, raw, a, "eks", m.now())
	} else {
		token, err := m.providerToken(ctx, env, a, true)
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := m.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("%s: %v", providerNames[a.Provider], err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode >= 300 {
		var e struct {
			Message string `json:"message"`
			Error   any    `json:"error"`
		}
		_ = json.Unmarshal(data, &e)
		msg := e.Message
		if m, ok := e.Error.(map[string]any); ok && msg == "" {
			msg, _ = m["message"].(string)
		}
		return fmt.Errorf("%s refused the request (%s): %s", providerNames[a.Provider], res.Status, firstOf(msg, strings.TrimSpace(string(data))))
	}
	if out != nil && len(data) > 0 {
		return json.Unmarshal(data, out)
	}
	return nil
}

func (m *Module) aksBase(a environments.CloudAuth) string {
	return m.cloudURL("arm", "") + "/subscriptions/" + url.PathEscape(a.SubscriptionID) + "/resourceGroups/" + url.PathEscape(a.ResourceGroup) +
		"/providers/Microsoft.ContainerService/managedClusters/" + url.PathEscape(a.Cluster)
}

const aksAPI = "?api-version=2024-09-01"

func (m *Module) gkeBase(a environments.CloudAuth) string {
	return m.cloudURL("gke", "") + "/v1/projects/" + url.PathEscape(a.Project) + "/locations/" + url.PathEscape(a.Location)
}

// NodePool is a provider's group of nodes.
type NodePool struct {
	Name     string `json:"name"`
	Version  string `json:"version"`
	Status   string `json:"status"`
	Nodes    int    `json:"nodes"`
	Min      int    `json:"min"`
	Max      int    `json:"max"`
	Machine  string `json:"machine,omitempty"`
	Autoscal bool   `json:"autoscaling"`
}

// Lifecycle is a cluster's platform and, for managed clusters with cloud
// credentials, its state at the provider.
type Lifecycle struct {
	// Platform is detected from the nodes: Amazon EKS, Azure AKS, Google
	// GKE, Talos, k3s, RKE2, OpenShift or Kubernetes.
	Platform  string     `json:"platform"`
	OS        string     `json:"os"`
	Kubelet   string     `json:"kubelet"`
	Provider  string     `json:"provider"`
	Managed   bool       `json:"managed"`
	Cluster   string     `json:"cluster,omitempty"`
	Location  string     `json:"location,omitempty"`
	Status    string     `json:"status,omitempty"`
	Version   string     `json:"version,omitempty"`
	Upgrades  []string   `json:"upgrades"`
	NodePools []NodePool `json:"nodePools"`
	Problem   string     `json:"problem,omitempty"`
}

// describe reads a managed cluster from its provider: the API address, CA,
// state, version, upgrades and node pools.
func (m *Module) describe(ctx context.Context, env string, a environments.CloudAuth) (Lifecycle, string, string, error) {
	l := Lifecycle{Provider: a.Provider, Managed: true, Cluster: a.Cluster, Upgrades: []string{}, NodePools: []NodePool{}}
	var endpoint, ca string
	switch a.Provider {
	case "eks":
		l.Location = a.Region
		base := m.cloudURL("eks", a.Region) + "/clusters/" + url.PathEscape(a.Cluster)
		var d struct {
			Cluster struct {
				Version, Endpoint, Status string
				CertificateAuthority      struct{ Data string } `json:"certificateAuthority"`
			} `json:"cluster"`
		}
		if err := m.cloudCall(ctx, env, a, "GET", base, nil, &d); err != nil {
			return l, "", "", err
		}
		l.Status, l.Version, endpoint = d.Cluster.Status, d.Cluster.Version, d.Cluster.Endpoint
		if b, err := base64.StdEncoding.DecodeString(d.Cluster.CertificateAuthority.Data); err == nil {
			ca = string(b)
		}
		if mm := minorVer.FindStringSubmatch(l.Version); mm != nil {
			minor, _ := strconv.Atoi(mm[2])
			l.Upgrades = []string{mm[1] + "." + strconv.Itoa(minor+1)}
		}
		var groups struct {
			Nodegroups []string `json:"nodegroups"`
		}
		_ = m.cloudCall(ctx, env, a, "GET", base+"/node-groups", nil, &groups)
		for _, g := range groups.Nodegroups {
			var ng struct {
				Nodegroup struct {
					NodegroupName, Version, Status string
					InstanceTypes                  []string `json:"instanceTypes"`
					ScalingConfig                  struct {
						MinSize, MaxSize, DesiredSize int
					} `json:"scalingConfig"`
				} `json:"nodegroup"`
			}
			if m.cloudCall(ctx, env, a, "GET", base+"/node-groups/"+url.PathEscape(g), nil, &ng) == nil {
				n := ng.Nodegroup
				l.NodePools = append(l.NodePools, NodePool{Name: n.NodegroupName, Version: n.Version, Status: n.Status, Nodes: n.ScalingConfig.DesiredSize,
					Min: n.ScalingConfig.MinSize, Max: n.ScalingConfig.MaxSize, Machine: strings.Join(n.InstanceTypes, ", "), Autoscal: n.ScalingConfig.MaxSize > n.ScalingConfig.MinSize})
			}
		}
	case "aks":
		l.Location = a.ResourceGroup
		var d struct {
			Location   string `json:"location"`
			Properties struct {
				KubernetesVersion string                `json:"currentKubernetesVersion"`
				ProvisioningState string                `json:"provisioningState"`
				PowerState        struct{ Code string } `json:"powerState"`
				Pools             []struct {
					Name, VMSize, ProvisioningState string
					Count, MinCount, MaxCount       int
					OrchestratorVersion             string `json:"currentOrchestratorVersion"`
					EnableAutoScaling               bool   `json:"enableAutoScaling"`
				} `json:"agentPoolProfiles"`
			} `json:"properties"`
		}
		if err := m.cloudCall(ctx, env, a, "GET", m.aksBase(a)+aksAPI, nil, &d); err != nil {
			return l, "", "", err
		}
		l.Location = d.Location + " · " + a.ResourceGroup
		l.Version, l.Status = d.Properties.KubernetesVersion, firstOf(d.Properties.PowerState.Code, d.Properties.ProvisioningState)
		for _, p := range d.Properties.Pools {
			l.NodePools = append(l.NodePools, NodePool{Name: p.Name, Version: p.OrchestratorVersion, Status: p.ProvisioningState, Nodes: p.Count, Min: p.MinCount, Max: p.MaxCount, Machine: p.VMSize, Autoscal: p.EnableAutoScaling})
		}
		var up struct {
			Properties struct {
				ControlPlaneProfile struct {
					Upgrades []struct {
						KubernetesVersion string `json:"kubernetesVersion"`
					} `json:"upgrades"`
				} `json:"controlPlaneProfile"`
			} `json:"properties"`
		}
		if m.cloudCall(ctx, env, a, "GET", m.aksBase(a)+"/upgradeProfiles/default"+aksAPI, nil, &up) == nil {
			for _, u := range up.Properties.ControlPlaneProfile.Upgrades {
				l.Upgrades = append(l.Upgrades, u.KubernetesVersion)
			}
		}
		var creds struct {
			Kubeconfigs []struct{ Value string } `json:"kubeconfigs"`
		}
		if err := m.cloudCall(ctx, env, a, "POST", m.aksBase(a)+"/listClusterUserCredential"+aksAPI, map[string]any{}, &creds); err == nil && len(creds.Kubeconfigs) > 0 {
			if raw, err := base64.StdEncoding.DecodeString(creds.Kubeconfigs[0].Value); err == nil {
				if k, err := parse(string(raw)); err == nil && len(k.Clusters) > 0 {
					endpoint = k.Clusters[0].Cluster.Server
					if k.Clusters[0].Cluster.CAData != "" {
						ca, _ = decode("certificate-authority-data", k.Clusters[0].Cluster.CAData)
					}
				}
			}
		}
	case "gke":
		l.Location = a.Project + " · " + a.Location
		var d struct {
			Status, CurrentMasterVersion, Endpoint string
			MasterAuth                             struct{ ClusterCaCertificate string } `json:"masterAuth"`
			NodePools                              []struct {
				Name, Version, Status string
				InitialNodeCount      int                          `json:"initialNodeCount"`
				Config                struct{ MachineType string } `json:"config"`
				Autoscaling           struct {
					Enabled                    bool
					MinNodeCount, MaxNodeCount int
				} `json:"autoscaling"`
			} `json:"nodePools"`
		}
		if err := m.cloudCall(ctx, env, a, "GET", m.gkeBase(a)+"/clusters/"+url.PathEscape(a.Cluster), nil, &d); err != nil {
			return l, "", "", err
		}
		l.Status, l.Version, endpoint = d.Status, d.CurrentMasterVersion, d.Endpoint
		if b, err := base64.StdEncoding.DecodeString(d.MasterAuth.ClusterCaCertificate); err == nil {
			ca = string(b)
		}
		for _, p := range d.NodePools {
			l.NodePools = append(l.NodePools, NodePool{Name: p.Name, Version: p.Version, Status: p.Status, Nodes: p.InitialNodeCount, Min: p.Autoscaling.MinNodeCount,
				Max: p.Autoscaling.MaxNodeCount, Machine: p.Config.MachineType, Autoscal: p.Autoscaling.Enabled})
		}
		var sc struct {
			ValidMasterVersions []string `json:"validMasterVersions"`
		}
		if m.cloudCall(ctx, env, a, "GET", m.gkeBase(a)+"/serverConfig", nil, &sc) == nil {
			for _, v := range sc.ValidMasterVersions {
				if newerVersion(v, l.Version) {
					l.Upgrades = append(l.Upgrades, v)
				}
			}
		}
	}
	if endpoint != "" && !strings.HasPrefix(endpoint, "https://") {
		endpoint = "https://" + endpoint
	}
	return l, endpoint, ca, nil
}

// newerVersion compares dotted versions (1.30.5-gke.100 style).
func newerVersion(a, b string) bool {
	split := func(v string) []int {
		out := []int{}
		for _, p := range strings.FieldsFunc(strings.TrimPrefix(v, "v"), func(r rune) bool { return r == '.' || r == '-' }) {
			n, err := strconv.Atoi(strings.TrimPrefix(p, "gke"))
			if err != nil {
				continue
			}
			out = append(out, n)
		}
		return out
	}
	x, y := split(a), split(b)
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return len(x) > len(y)
}

// CloudImport connects a managed cluster from its provider.
type CloudImport struct {
	Name string                 `json:"name"`
	Tags []string               `json:"tags"`
	Auth environments.CloudAuth `json:"auth"`
}

func (m *Module) importCloud(w http.ResponseWriter, r *http.Request) {
	if !platform.RequireRole(w, r, "admin") {
		return
	}
	var in CloudImport
	if !platform.Decode(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	if err := validateCloud(&in.Auth); err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	ctx := r.Context()
	l, endpoint, ca, err := m.describe(ctx, "import", in.Auth)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	if endpoint == "" {
		platform.Error(w, 502, providerNames[in.Auth.Provider]+" did not give the cluster's API address; check the service principal or key may read the cluster's credentials")
		return
	}
	auth := in.Auth
	e, err := m.Environments.Create(ctx, environments.Input{Name: in.Name, Endpoint: endpoint, Tags: in.Tags, Kind: "kubernetes", TLS: &environments.TLSCredentials{CA: ca, Cloud: &auth}})
	if err != nil {
		platform.Error(w, 400, err.Error())
		return
	}
	// The connection must work before it is kept.
	full, c, err := m.Environments.Get(ctx, e.ID)
	if err == nil {
		var v struct{ GitVersion string }
		_, err = m.get(ctx, full, c, "/version", &v)
	}
	if err != nil {
		_, _ = m.DB.Exec(context.WithoutCancel(ctx), `DELETE FROM environments WHERE id::text=$1`, e.ID)
		platform.Error(w, 502, "Signed in to "+providerNames[in.Auth.Provider]+", but the cluster refused the connection: "+err.Error())
		return
	}
	m.auditDetails(r, "kubernetes.cloud.import", e.ID, map[string]any{"provider": in.Auth.Provider, "cluster": in.Auth.Cluster, "version": l.Version})
	platform.JSON(w, 200, e)
}

// detectPlatform names a cluster's platform from its nodes.
func detectPlatform(nodes []map[string]any) (platform, os, kubelet string) {
	platform = "Kubernetes"
	for _, n := range nodes {
		info := obj(obj(n["status"])["nodeInfo"])
		os, kubelet = str(info["osImage"]), str(info["kubeletVersion"])
		provider := str(obj(n["spec"])["providerID"])
		labels := obj(obj(n["metadata"])["labels"])
		switch {
		case strings.HasPrefix(provider, "aws://") && labels["eks.amazonaws.com/nodegroup"] != nil || strings.Contains(kubelet, "-eks-"):
			platform = "Amazon EKS"
		case strings.HasPrefix(provider, "azure://") && labels["kubernetes.azure.com/cluster"] != nil:
			platform = "Azure AKS"
		case strings.HasPrefix(provider, "gce://") && labels["cloud.google.com/gke-nodepool"] != nil:
			platform = "Google GKE"
		case strings.Contains(strings.ToLower(os), "talos"):
			platform = "Talos"
		case strings.Contains(kubelet, "+k3s"):
			platform = "k3s"
		case strings.Contains(kubelet, "+rke2"):
			platform = "RKE2"
		case labels["node.openshift.io/os_id"] != nil:
			platform = "OpenShift"
		default:
			continue
		}
		return
	}
	return
}

func (m *Module) lifecycle(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbRead, ""); !ok {
		return
	}
	ctx := r.Context()
	out := Lifecycle{Upgrades: []string{}, NodePools: []NodePool{}}
	if c != nil && c.Cloud != nil {
		l, _, _, err := m.describe(ctx, e.ID, *c.Cloud)
		out = l
		if err != nil {
			out.Problem = err.Error()
		}
	}
	var nodes struct {
		Items []map[string]any `json:"items"`
	}
	if _, err := m.get(ctx, e, c, "/api/v1/nodes", &nodes); err == nil {
		out.Platform, out.OS, out.Kubelet = detectPlatform(nodes.Items)
	}
	if out.Provider == "" {
		out.Provider = map[string]string{"Amazon EKS": "eks", "Azure AKS": "aks", "Google GKE": "gke"}[out.Platform]
	}
	platform.JSON(w, 200, out)
}

// UpgradeInput upgrades the control plane, or one node pool, to version.
type UpgradeInput struct {
	Version  string `json:"version"`
	NodePool string `json:"nodePool"`
}

var versionText = regexp.MustCompile(`^v?\d+\.\d+(\.\d+)?([-+.][A-Za-z0-9.-]+)?$`)

func (m *Module) upgradeCluster(w http.ResponseWriter, r *http.Request) {
	e, c, ok := m.kubeCluster(w, r)
	if !ok {
		return
	}
	if _, ok := m.allow(w, r, e.ID, VerbManage, ""); !ok {
		return
	}
	if c == nil || c.Cloud == nil {
		platform.Error(w, 409, "Upgrades need the cluster connected with its cloud provider's credentials")
		return
	}
	var in UpgradeInput
	if !platform.Decode(w, r, &in) {
		return
	}
	if !versionText.MatchString(in.Version) || in.NodePool != "" && !cloudName.MatchString(in.NodePool) {
		platform.Error(w, 400, "Choose a version, such as 1.31")
		return
	}
	a, ctx := *c.Cloud, r.Context()
	var err error
	switch a.Provider {
	case "eks":
		base := m.cloudURL("eks", a.Region) + "/clusters/" + url.PathEscape(a.Cluster)
		if in.NodePool == "" {
			err = m.cloudCall(ctx, e.ID, a, "POST", base+"/updates", map[string]any{"version": in.Version}, nil)
		} else {
			err = m.cloudCall(ctx, e.ID, a, "POST", base+"/node-groups/"+url.PathEscape(in.NodePool)+"/update-version", map[string]any{"version": in.Version}, nil)
		}
	case "aks":
		if in.NodePool == "" {
			var cluster map[string]any
			if err = m.cloudCall(ctx, e.ID, a, "GET", m.aksBase(a)+aksAPI, nil, &cluster); err == nil {
				obj(cluster["properties"])["kubernetesVersion"] = in.Version
				err = m.cloudCall(ctx, e.ID, a, "PUT", m.aksBase(a)+aksAPI, map[string]any{"location": cluster["location"], "properties": cluster["properties"], "identity": cluster["identity"], "sku": cluster["sku"]}, nil)
			}
		} else {
			pool := m.aksBase(a) + "/agentPools/" + url.PathEscape(in.NodePool) + aksAPI
			var p map[string]any
			if err = m.cloudCall(ctx, e.ID, a, "GET", pool, nil, &p); err == nil {
				obj(p["properties"])["orchestratorVersion"] = in.Version
				err = m.cloudCall(ctx, e.ID, a, "PUT", pool, map[string]any{"properties": p["properties"]}, nil)
			}
		}
	case "gke":
		base := m.gkeBase(a) + "/clusters/" + url.PathEscape(a.Cluster)
		if in.NodePool == "" {
			err = m.cloudCall(ctx, e.ID, a, "POST", base+":updateMaster", map[string]any{"masterVersion": in.Version}, nil)
		} else {
			err = m.cloudCall(ctx, e.ID, a, "POST", base+"/nodePools/"+url.PathEscape(in.NodePool)+":update", map[string]any{"nodeVersion": in.Version, "imageType": "COS_CONTAINERD"}, nil)
		}
	}
	details := map[string]any{"provider": a.Provider, "version": in.Version, "nodePool": firstOf(in.NodePool, "control plane")}
	if err != nil {
		details["error"] = err.Error()
		m.auditOutcome(r, "kubernetes.cloud.upgrade", e.ID, "failure", details)
		platform.Error(w, 502, err.Error())
		return
	}
	m.auditDetails(r, "kubernetes.cloud.upgrade", e.ID, details)
	platform.JSON(w, 202, map[string]string{"status": "Upgrade started at " + providerNames[a.Provider] + "; it can take a while"})
}
