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
	"strconv"
	"time"
)

// Enrollment registers a server. Kind is "kubernetes" for agents running in a cluster.
type Enrollment struct{ Key, Name, CSR, Kind string }
type Identity struct{ ID, Certificate, PrivateKey string }
type Task struct {
	ID, Kind, Method, Path, Action, Project, Definition string
	Header                                              http.Header
	Body                                                []byte
	Deadline                                            time.Time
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
}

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
