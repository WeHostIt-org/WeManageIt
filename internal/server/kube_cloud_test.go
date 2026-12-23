package server

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"wemanageit/internal/modules/kubernetes/kubefake"
	"wemanageit/internal/platform"
)

// TestKubernetesCloud covers managed clusters: importing EKS, AKS and GKE
// clusters with provider credentials, the tokens each signs in with, their
// lifecycle and upgrades, and platform detection.
func TestKubernetesCloud(t *testing.T) {
	f := newInfraFixture(t, "kubecloud", nil)
	eks, aks, gke := newKubeAPI(f), newKubeAPI(f), newKubeAPI(f)
	eks.Token, aks.Token, gke.Token = "", "aks-cluster-token", "gke-token"
	eks.PutJSON(`{"apiVersion":"v1","kind":"Node","metadata":{"name":"ip-10-0-0-1","labels":{"eks.amazonaws.com/nodegroup":"general"}},"spec":{"providerID":"aws:///eu-west-1a/i-0abc"},"status":{"nodeInfo":{"kubeletVersion":"v1.30.4-eks-a737599","osImage":"Amazon Linux 2023"}}}`)
	ca := func(k *kubefake.Server) string {
		return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: k.Certificate().Raw}))
	}
	key, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(key)
	saJSON, _ := json.Marshal(map[string]string{"type": "service_account", "client_email": "wmi@acme-prod.iam.gserviceaccount.com",
		"private_key": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))})

	var mu sync.Mutex
	calls := []string{}
	bodies := map[string]string{}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mu.Lock()
		calls = append(calls, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		bodies[r.Method+" "+r.URL.Path] = string(body)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		p := r.URL.Path
		auth := r.Header.Get("Authorization")
		switch {
		// EKS, signed with Signature Version 4.
		case strings.HasPrefix(p, "/clusters/prod"):
			if !strings.HasPrefix(auth, "AWS4-HMAC-SHA256 Credential=AKIAIOSFODNN7EXAMPLE/") || !strings.Contains(auth, "/eu-west-1/eks/aws4_request") {
				w.WriteHeader(403)
				w.Write([]byte(`{"message":"The security token included in the request is invalid"}`))
				return
			}
			switch p {
			case "/clusters/prod":
				json.NewEncoder(w).Encode(map[string]any{"cluster": map[string]any{"name": "prod", "version": "1.30", "status": "ACTIVE", "endpoint": eks.URL,
					"certificateAuthority": map[string]string{"data": base64.StdEncoding.EncodeToString([]byte(ca(eks)))}}})
			case "/clusters/prod/node-groups":
				w.Write([]byte(`{"nodegroups":["general"]}`))
			case "/clusters/prod/node-groups/general":
				w.Write([]byte(`{"nodegroup":{"nodegroupName":"general","version":"1.30","status":"ACTIVE","instanceTypes":["m6i.large"],"scalingConfig":{"minSize":2,"maxSize":6,"desiredSize":3}}}`))
			default:
				w.Write([]byte(`{"update":{"id":"u-1","status":"InProgress"}}`))
			}
		// Entra ID.
		case strings.HasSuffix(p, "/oauth2/v2.0/token"):
			r.ParseForm()
			form, _ := url.ParseQuery(string(body))
			if form.Get("client_secret") != "s3cret" {
				w.WriteHeader(401)
				w.Write([]byte(`{"error":"invalid_client","error_description":"AADSTS7000215: Invalid client secret provided."}`))
				return
			}
			token := "arm-token"
			if form.Get("scope") == "6dae42f8-4368-4678-94ff-3960e28e3630/.default" {
				token = "aks-cluster-token"
			}
			json.NewEncoder(w).Encode(map[string]any{"access_token": token, "expires_in": 3599})
		case strings.Contains(p, "/managedClusters/web"):
			if auth != "Bearer arm-token" {
				w.WriteHeader(401)
				return
			}
			switch {
			case strings.HasSuffix(p, "/listClusterUserCredential"):
				cfg := "apiVersion: v1\nkind: Config\nclusters:\n- name: web\n  cluster:\n    server: " + aks.URL + "\n    certificate-authority-data: " + base64.StdEncoding.EncodeToString([]byte(ca(aks))) +
					"\nusers:\n- name: clusterUser\n  user:\n    exec:\n      command: kubelogin\ncontexts:\n- name: web\n  context:\n    cluster: web\n    user: clusterUser\ncurrent-context: web\n"
				json.NewEncoder(w).Encode(map[string]any{"kubeconfigs": []any{map[string]string{"name": "clusterUser", "value": base64.StdEncoding.EncodeToString([]byte(cfg))}}})
			case strings.HasSuffix(p, "/upgradeProfiles/default"):
				w.Write([]byte(`{"properties":{"controlPlaneProfile":{"kubernetesVersion":"1.30.5","upgrades":[{"kubernetesVersion":"1.31.1"},{"kubernetesVersion":"1.31.2"}]}}}`))
			case strings.Contains(p, "/agentPools/"):
				w.Write([]byte(`{"properties":{"orchestratorVersion":"1.30.5","count":3}}`))
			default:
				w.Write([]byte(`{"location":"westeurope","properties":{"currentKubernetesVersion":"1.30.5","provisioningState":"Succeeded","powerState":{"code":"Running"},"agentPoolProfiles":[{"name":"system","vmSize":"Standard_D4s_v5","count":3,"provisioningState":"Succeeded","currentOrchestratorVersion":"1.30.5","enableAutoScaling":true,"minCount":2,"maxCount":5}]}}`))
			}
		// Google.
		case p == "/token":
			form, _ := url.ParseQuery(string(body))
			parts := strings.Split(form.Get("assertion"), ".")
			claims, _ := base64.RawURLEncoding.DecodeString(parts[min(1, len(parts)-1)])
			if form.Get("grant_type") != "urn:ietf:params:oauth:grant-type:jwt-bearer" || len(parts) != 3 || !strings.Contains(string(claims), "wmi@acme-prod.iam.gserviceaccount.com") {
				w.WriteHeader(400)
				w.Write([]byte(`{"error":"invalid_grant"}`))
				return
			}
			w.Write([]byte(`{"access_token":"gke-token","expires_in":3599}`))
		case strings.HasPrefix(p, "/v1/projects/acme-prod/locations/europe-west1"):
			if auth != "Bearer gke-token" {
				w.WriteHeader(401)
				return
			}
			if strings.HasSuffix(p, "/serverConfig") {
				w.Write([]byte(`{"validMasterVersions":["1.31.1-gke.1000","1.30.5-gke.1014000","1.29.9-gke.100"]}`))
				return
			}
			if r.Method == "POST" {
				w.Write([]byte(`{"name":"operation-1"}`))
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"status": "RUNNING", "currentMasterVersion": "1.30.5-gke.1014000", "endpoint": strings.TrimPrefix(gke.URL, "https://"),
				"masterAuth": map[string]string{"clusterCaCertificate": base64.StdEncoding.EncodeToString([]byte(ca(gke)))},
				"nodePools":  []any{map[string]any{"name": "default-pool", "version": "1.30.5-gke.1014000", "status": "RUNNING", "initialNodeCount": 2, "config": map[string]string{"machineType": "e2-standard-4"}}}})
		default:
			w.WriteHeader(404)
		}
	}))
	defer provider.Close()
	f.app.Kubernetes.CloudEndpoints = map[string]string{"sts": "https://sts.eu-west-1.amazonaws.com", "eks": provider.URL, "aad": provider.URL, "arm": provider.URL, "google-token": provider.URL + "/token", "gke": provider.URL}

	type lifecycle struct {
		Platform, Provider, Version, Status, Problem string
		Managed                                      bool
		Upgrades                                     []string
		NodePools                                    []struct {
			Name    string
			Nodes   int
			Machine string
		}
	}
	eksAuth := map[string]any{"provider": "eks", "cluster": "prod", "region": "eu-west-1", "accessKeyId": "AKIAIOSFODNN7EXAMPLE", "secretAccessKey": "wJalrXUtnFEMI/K7MDENG/bPxRfiCYEXAMPLEKEY"}
	viewer := f.user("cloud-viewer", "viewer")
	f.call(viewer, "POST", "/api/kubernetes/cloud", map[string]any{"name": "eks-prod", "auth": eksAuth}, 403)
	f.call(f.admin, "POST", "/api/kubernetes/cloud", map[string]any{"name": "x", "auth": map[string]any{"provider": "eks", "cluster": "prod", "region": "europe"}}, 400)
	bad := map[string]any{}
	for k, v := range eksAuth {
		bad[k] = v
	}
	bad["accessKeyId"] = "AKIAWRONGWRONGWRONG"
	if body := string(f.call(f.admin, "POST", "/api/kubernetes/cloud", map[string]any{"name": "eks-prod", "auth": bad}, 502)); !strings.Contains(body, "security token") {
		t.Fatalf("bad key: %s", body)
	}

	// The review signs in and reads the cluster, and keeps nothing.
	f.call(viewer, "POST", "/api/kubernetes/cloud/review", map[string]any{"name": "eks-prod", "auth": eksAuth}, 403)
	f.call(f.admin, "POST", "/api/kubernetes/cloud/review", map[string]any{"name": "eks-prod", "auth": bad}, 502)
	reviewed := f.call(f.admin, "POST", "/api/kubernetes/cloud/review", map[string]any{"name": "eks-prod", "auth": eksAuth}, 200)
	var review platform.Review
	f.decode(reviewed, &review)
	if review.Blocked || len(review.Changes) == 0 || review.Changes[0].Name != "eks-prod" || strings.Contains(string(reviewed), "wJalrXUtnFEMI") {
		t.Fatalf("cloud review %s", reviewed)
	}
	if listed := string(f.call(f.admin, "GET", "/api/environments", nil, 200)); strings.Contains(listed, "eks-prod") {
		t.Fatalf("the review saved the cluster: %s", listed)
	}

	// EKS: the cluster token is a presigned STS request for the cluster.
	var env struct{ ID string }
	f.decode(f.call(f.admin, "POST", "/api/kubernetes/cloud", map[string]any{"name": "eks-prod", "auth": eksAuth}, 200), &env)
	auth := eks.Requests()[len(eks.Requests())-1].Header.Get("Authorization")
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(auth, "Bearer k8s-aws-v1."))
	if !strings.HasPrefix(auth, "Bearer k8s-aws-v1.") || err != nil || !strings.HasPrefix(string(raw), "https://sts.eu-west-1.amazonaws.com/?") ||
		!strings.Contains(string(raw), "Action=GetCallerIdentity") || !strings.Contains(string(raw), "X-Amz-SignedHeaders=host%3Bx-k8s-aws-id") || !strings.Contains(string(raw), "X-Amz-Signature=") {
		t.Fatalf("EKS token %q -> %s", auth, raw)
	}
	var l lifecycle
	f.decode(f.call(f.admin, "GET", "/api/environments/"+env.ID+"/kubernetes/lifecycle", nil, 200), &l)
	if !l.Managed || l.Platform != "Amazon EKS" || l.Version != "1.30" || len(l.Upgrades) != 1 || l.Upgrades[0] != "1.31" || len(l.NodePools) != 1 || l.NodePools[0].Nodes != 3 || l.NodePools[0].Machine != "m6i.large" {
		t.Fatalf("EKS lifecycle %+v", l)
	}
	f.call(f.admin, "POST", "/api/environments/"+env.ID+"/kubernetes/lifecycle/upgrade", map[string]string{"version": "1.31"}, 202)
	if b := bodies["POST /clusters/prod/updates"]; !strings.Contains(b, `"version":"1.31"`) {
		t.Fatalf("EKS upgrade %q", b)
	}
	// Connections made by hand can be read but not upgraded.
	plain := f.addCluster("plain", newKubeAPI(f))
	f.decode(f.call(f.admin, "GET", "/api/environments/"+plain+"/kubernetes/lifecycle", nil, 200), &l)
	if l.Managed || l.Platform != "Kubernetes" {
		t.Fatalf("plain lifecycle %+v", l)
	}
	f.call(f.admin, "POST", "/api/environments/"+plain+"/kubernetes/lifecycle/upgrade", map[string]string{"version": "1.31"}, 409)

	// AKS: a service principal signs in for the cluster and for Azure.
	aksAuth := map[string]any{"provider": "aks", "cluster": "web", "tenantId": "11111111-2222-3333-4444-555555555555", "clientId": "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee",
		"clientSecret": "wrong", "subscriptionId": "99999999-8888-7777-6666-555555555555", "resourceGroup": "rg-web"}
	if body := string(f.call(f.admin, "POST", "/api/kubernetes/cloud", map[string]any{"name": "aks-web", "auth": aksAuth}, 502)); !strings.Contains(body, "Invalid client secret") {
		t.Fatalf("AKS bad secret: %s", body)
	}
	aksAuth["clientSecret"] = "s3cret"
	f.decode(f.call(f.admin, "POST", "/api/kubernetes/cloud", map[string]any{"name": "aks-web", "auth": aksAuth}, 200), &env)
	f.decode(f.call(f.admin, "GET", "/api/environments/"+env.ID+"/kubernetes/lifecycle", nil, 200), &l)
	if l.Version != "1.30.5" || l.Status != "Running" || len(l.Upgrades) != 2 || len(l.NodePools) != 1 || l.NodePools[0].Name != "system" {
		t.Fatalf("AKS lifecycle %+v", l)
	}
	f.call(f.admin, "POST", "/api/environments/"+env.ID+"/kubernetes/lifecycle/upgrade", map[string]string{"version": "1.31.2", "nodePool": "system"}, 202)
	if b := bodies["PUT /subscriptions/99999999-8888-7777-6666-555555555555/resourceGroups/rg-web/providers/Microsoft.ContainerService/managedClusters/web/agentPools/system"]; !strings.Contains(b, `"orchestratorVersion":"1.31.2"`) {
		t.Fatalf("AKS pool upgrade %q", b)
	}

	// GKE: a service account key signs a JWT for an access token.
	gkeAuth := map[string]any{"provider": "gke", "cluster": "shop", "project": "acme-prod", "location": "europe-west1", "serviceAccountJson": string(saJSON)}
	f.decode(f.call(f.admin, "POST", "/api/kubernetes/cloud", map[string]any{"name": "gke-shop", "auth": gkeAuth}, 200), &env)
	f.decode(f.call(f.admin, "GET", "/api/environments/"+env.ID+"/kubernetes/lifecycle", nil, 200), &l)
	if l.Version != "1.30.5-gke.1014000" || len(l.Upgrades) != 1 || l.Upgrades[0] != "1.31.1-gke.1000" || l.NodePools[0].Machine != "e2-standard-4" {
		t.Fatalf("GKE lifecycle %+v", l)
	}
	f.call(f.admin, "POST", "/api/environments/"+env.ID+"/kubernetes/lifecycle/upgrade", map[string]string{"version": "1.31.1-gke.1000"}, 202)
	if b := bodies["POST /v1/projects/acme-prod/locations/europe-west1/clusters/shop:updateMaster"]; !strings.Contains(b, "1.31.1-gke.1000") {
		t.Fatalf("GKE upgrade %q %v", b, calls)
	}
	// Credentials never come back.
	if body := string(f.call(f.admin, "GET", "/api/environments", nil, 200)); strings.Contains(body, "s3cret") || strings.Contains(body, "PRIVATE KEY") {
		t.Fatal("credentials listed")
	}
}

// TestKubernetesNodesAndOmni covers cordoning and draining nodes, and
// Talos clusters provisioned through Sidero Omni with a stand-in omnictl.
func TestKubernetesNodesAndOmni(t *testing.T) {
	f := newInfraFixture(t, "kubeomni", nil)
	k := newKubeAPI(f)
	k.PutJSON(
		`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"web-1","namespace":"shop"},"spec":{"nodeName":"node-1"},"status":{"phase":"Running"}}`,
		`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"db-0","namespace":"shop"},"spec":{"nodeName":"node-1"},"status":{"phase":"Running"}}`,
		`{"apiVersion":"v1","kind":"Pod","metadata":{"name":"logs-x","namespace":"kube-system","ownerReferences":[{"kind":"DaemonSet","name":"logs"}]},"spec":{"nodeName":"node-1"},"status":{"phase":"Running"}}`,
	)
	k.Handle = func(w http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, "/eviction") {
			return false
		}
		if strings.Contains(r.URL.Path, "/db-0/") {
			w.WriteHeader(429)
			w.Write([]byte(`{"kind":"Status","status":"Failure","message":"Cannot evict pod as it would violate the pod's disruption budget.","reason":"TooManyRequests","code":429}`))
			return true
		}
		w.WriteHeader(201)
		w.Write([]byte(`{"kind":"Status","status":"Success"}`))
		return true
	}
	cluster := f.addCluster("nodes", k)
	base := "/api/environments/" + cluster + "/kubernetes"
	viewer := f.user("node-viewer", "viewer")
	f.call(viewer, "POST", base+"/nodes/node-1/cordon", nil, 403)
	f.call(f.admin, "POST", base+"/nodes/node-1/reboot", nil, 400)
	f.call(f.admin, "POST", base+"/nodes/node-1/cordon", nil, 200)
	if spec, _ := k.Get("v1", "Node", "", "node-1")["spec"].(map[string]any); spec["unschedulable"] != true {
		t.Fatalf("not cordoned: %v", spec)
	}
	var drain struct {
		Evicted []string
		Blocked []struct{ Pod, Reason string }
		Skipped []struct{ Pod, Reason string }
	}
	f.decode(f.call(f.admin, "POST", base+"/nodes/node-1/drain", nil, 200), &drain)
	if len(drain.Evicted) != 1 || drain.Evicted[0] != "shop/web-1" || len(drain.Blocked) != 1 || !strings.Contains(drain.Blocked[0].Reason, "PodDisruptionBudget") || len(drain.Skipped) != 1 {
		t.Fatalf("drain %+v", drain)
	}
	f.call(f.admin, "POST", base+"/nodes/node-1/uncordon", nil, 200)
	if spec, _ := k.Get("v1", "Node", "", "node-1")["spec"].(map[string]any); spec["unschedulable"] != false {
		t.Fatalf("not uncordoned: %v", spec)
	}

	// Sidero Omni.
	exe, _ := os.Executable()
	f.app.Kubernetes.OmnictlBin = exe
	state := filepath.Join(t.TempDir(), "omni.json")
	os.WriteFile(state, []byte(`{"key":"omni-service-account-key-0123456789","classes":["control-planes","workers"]}`), 0o600)
	talos := newKubeAPI(f)
	kube, _ := json.Marshal(kubefake.OmniKube{Server: talos.URL, Token: talos.Token, CA: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: talos.Certificate().Raw}))})
	t.Setenv("WMI_FAKE_OMNI", "1")
	t.Setenv("WMI_FAKE_OMNI_STATE", state)
	t.Setenv("WMI_FAKE_OMNI_KUBE", string(kube))
	f.call(f.admin, "POST", "/api/kubernetes/omni/clusters", map[string]any{"name": "edge"}, 400)
	f.call(f.admin, "PUT", "/api/kubernetes/omni", map[string]string{"endpoint": "http://omni.example.com", "key": "omni-service-account-key-0123456789"}, 400)
	f.call(f.admin, "PUT", "/api/kubernetes/omni", map[string]string{"endpoint": "https://acme.omni.siderolabs.io", "key": "omni-service-account-key-wrong-wrong"}, 502)
	f.call(viewer, "GET", "/api/kubernetes/omni", nil, 403)
	type omni struct {
		Connected      bool
		MachineClasses []string
		Clusters       []struct {
			ID, Name, State, Message string
			EnvironmentID            *string
		}
	}
	var o omni
	f.decode(f.call(f.admin, "PUT", "/api/kubernetes/omni", map[string]string{"endpoint": "https://acme.omni.siderolabs.io", "key": "omni-service-account-key-0123456789"}, 200), &o)
	if !o.Connected || len(o.MachineClasses) != 2 {
		t.Fatalf("omni %+v", o)
	}
	input := map[string]any{"name": "edge", "kubernetesVersion": "1.33.2", "talosVersion": "1.10.5", "controlPlanes": 3, "controlPlaneClass": "control-planes", "workers": 2, "workerClass": "workers"}
	f.call(f.admin, "POST", "/api/kubernetes/omni/clusters", map[string]any{"name": "edge", "kubernetesVersion": "1.33.2", "talosVersion": "1.10.5", "controlPlanes": 2, "controlPlaneClass": "control-planes"}, 400)
	f.decode(f.call(f.admin, "POST", "/api/kubernetes/omni/clusters", input, 200), &o)
	if len(o.Clusters) != 1 || o.Clusters[0].State != "provisioning" || !strings.Contains(o.Clusters[0].Message, "scaling up") {
		t.Fatalf("new cluster %+v", o.Clusters)
	}
	raw, _ := os.ReadFile(state)
	var st kubefake.OmniState
	json.Unmarshal(raw, &st)
	if tpl := st.Clusters["edge"].Template; !strings.Contains(tpl, "version: v1.33.2") || !strings.Contains(tpl, "kind: Workers\nmachineClass:\n  name: workers\n  size: 2") {
		t.Fatalf("template %q", tpl)
	}
	f.call(f.admin, "POST", "/api/kubernetes/omni/clusters", input, 409)
	// Once Omni reports it ready, it is connected.
	st.Clusters["edge"] = kubefake.OmniEntry{Template: st.Clusters["edge"].Template, Ready: true}
	raw, _ = json.Marshal(st)
	os.WriteFile(state, raw, 0o600)
	f.decode(f.call(f.admin, "POST", "/api/kubernetes/omni/clusters/"+o.Clusters[0].ID+"/check", nil, 200), &o)
	if o.Clusters[0].State != "ready" || o.Clusters[0].EnvironmentID == nil {
		t.Fatalf("ready cluster %+v", o.Clusters)
	}
	envID := *o.Clusters[0].EnvironmentID
	f.call(f.admin, "GET", "/api/environments/"+envID+"/kubernetes", nil, 200)
	f.call(f.admin, "DELETE", "/api/kubernetes/omni/clusters/"+o.Clusters[0].ID, nil, 200)
	raw, _ = os.ReadFile(state)
	if strings.Contains(string(raw), `"edge"`) {
		t.Fatal("cluster left in Omni")
	}
	if body := string(f.call(f.admin, "GET", "/api/environments", nil, 200)); strings.Contains(body, envID) {
		t.Fatal("environment left behind")
	}
}
