// Package agentprotocol defines the outbound agent protocol. Requests are signed
// inside verified HTTPS so reverse proxies never need to forward client identity.
package agentprotocol

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"runtime"
	"strconv"
	"time"
	"wemanageit/internal/version"
)

// Enrollment registers a server. Kind is "kubernetes" for agents running in a cluster.
type Enrollment struct{ Key, Name, CSR, Kind string }
type Identity struct {
	ID, Certificate, PrivateKey string
	// CoreCA is the certificate authority (PEM) of Core's HTTPS certificate
	// when public roots do not trust it. Agents keep it with their identity
	// and trust it for Core from then on, so no CA file has to be copied.
	CoreCA string `json:",omitempty"`
}

// ALPN is the protocol name agents offer in their TLS handshake. Core then
// asks for the agent's certificate (mutual TLS) and checks that signed
// requests use the same one; browsers never offer it, so they are never
// asked for a certificate.
const ALPN = "wmi-agent/1"

type Task struct {
	ID, Kind, Method, Path, Action, Project, Definition string
	Header                                              http.Header
	Body                                                []byte
	Deadline                                            time.Time
	// Artifact is set when the agent downloads a file for this task from
	// Core (the "artifact" operation), such as a checkout's archive.
	Artifact bool
}

// Checkout is the body of a "checkout" task. Actions:
//   - sync: download the commit's tar archive (Task.Artifact) into
//     <checkouts root>/<Name>, then run Script (the on-clone script for a new
//     checkout, the on-pull script otherwise);
//   - run: run Script in the checkout;
//   - remove: delete the checkout.
//
// ComposeTree is the body of a "compose-tree" task: the commit's tar archive
// (Task.Artifact) is synced into <projects directory>/<Task.Project>, then
// Compose runs Task.Action with File, a path inside it.
type ComposeTree struct {
	File, Commit string
	DockerConfig json.RawMessage
}

// Build is the body of a "build" task: an imagebuild.Spec, run in the
// task's archive (Task.Artifact) or a context on the server, with registry
// credentials as a Docker config.json.
type Build struct {
	Spec         json.RawMessage
	DockerConfig json.RawMessage
}

// Scripts run with sh -c in the checkout directory, with Env plus
// WMI_CHECKOUT, WMI_COMMIT and WMI_REPOSITORY.
type Checkout struct {
	Name, Repository, Commit string
	OnClone, OnPull, Script  string
	Env                      map[string]string
}
type Result struct {
	ID       string
	Sequence int
	Status   int
	Header   http.Header
	Body     []byte
	Done     bool
	Error    string
}

func Message(r *http.Request, body []byte) []byte {
	h := sha256.Sum256(body)
	return []byte(r.Method + "\n" + r.URL.RequestURI() + "\n" + r.Header.Get("X-WMI-Time") + "\n" + r.Header.Get("X-WMI-Nonce") + "\n" + hex.EncodeToString(h[:]))
}
func Sign(r *http.Request, body []byte, certificate string, key ed25519.PrivateKey) {
	nonce := make([]byte, 24)
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	r.Header.Set("X-WMI-Certificate", certificate)
	r.Header.Set("X-WMI-Time", strconv.FormatInt(time.Now().Unix(), 10))
	r.Header.Set("X-WMI-Nonce", base64.RawURLEncoding.EncodeToString(nonce))
	r.Header.Set("X-WMI-Signature", base64.StdEncoding.EncodeToString(ed25519.Sign(key, Message(r, body))))
	// Core shows which version runs where.
	r.Header.Set("X-WMI-Agent-Version", version.Version)
	r.Header.Set("X-WMI-Agent-Platform", runtime.GOOS+"/"+runtime.GOARCH)
	// And, for in-app upgrades, the container it runs in and its image.
	if Container != "" {
		r.Header.Set("X-WMI-Agent-Container", Container)
		r.Header.Set("X-WMI-Agent-Image", Image)
	}
}

// Container is the ID of the container the agent runs in, or "none" outside
// one; Image is the container's image reference. The agent sets them at
// start.
var Container, Image string

// Checkin is an asynchronous agent's periodic report. Snapshot holds the raw
// responses for SnapshotPaths ("docker:" or "kubernetes:" prefixed) and
// "stats" (a host usage sample).
type Checkin struct {
	Mode     string
	Interval int
	Snapshot map[string]json.RawMessage
}

// CheckinReply asks the agent to stay connected until Core lets it sleep.
type CheckinReply struct{ Wake bool }

// SleepTask is returned by a poll when an awake asynchronous agent may sleep.
const SleepTask = "sleep"

// Read-only requests an asynchronous agent captures at every check-in. Core
// answers the same requests from the snapshot while the agent is asleep.
var (
	DockerSnapshot     = []string{"/version", "/info", "/containers/json?all=true", "/images/json"}
	KubernetesSnapshot = []string{"/version", "/api/v1/nodes", "/api/v1/namespaces", "/api/v1/pods?limit=2000"}
)
