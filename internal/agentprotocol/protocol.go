// Package agentprotocol defines the outbound agent protocol. Requests are signed
// inside verified HTTPS so reverse proxies never need to forward client identity.
package agentprotocol

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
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
	// TaskKey is the Ed25519 public key (base64) Core signs every task with.
	// The agent pins the first one it receives, at enrolment or (for agents
	// enrolled earlier) at its next renewal, and never replaces it from a
	// later response.
	TaskKey string `json:",omitempty"`
	// CoreTrust says which authorities the agent trusts for Core's HTTPS
	// (TrustPinned, TrustBoth or TrustPublic), set from Settings → HTTPS →
	// Agent Trust. Empty leaves the agent's choice as it is. The agent takes
	// a mode only when Core's current certificate verifies under it.
	CoreTrust string `json:",omitempty"`
	// RenewBy asks the agent to renew its certificate now (to move to the
	// authority Core issues from); it is sent while the certificate predates
	// it. Older agents ignore it and renew in the last 7 days as before.
	RenewBy *time.Time `json:",omitempty"`
	// Signature is Core's task-key signature (base64) over TrustMessage, on
	// trust and renewal answers. It binds the answer to the request it
	// answers (the request's nonce), so an agent with a pinned task key
	// takes a changed authority, trust mode or renewal request only from
	// Core itself, not from whoever holds a certificate for Core's name.
	// Older agents ignore it; agents keep what they trust when an older
	// Core leaves it out.
	Signature string `json:",omitempty"`
}

// TrustMessage is what Core signs for an Identity answer to the agent
// request with the given nonce (X-WMI-Nonce): the agent's ID and every
// field the agent acts on. Fields added to Identity later need a new
// version prefix here.
func TrustMessage(agent, nonce string, id Identity) []byte {
	h := sha256.New()
	field := func(b string) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write([]byte(b))
	}
	renewBy := ""
	if id.RenewBy != nil {
		renewBy = strconv.FormatInt(id.RenewBy.UnixNano(), 10)
	}
	field(id.ID)
	field(id.Certificate)
	field(id.CoreCA)
	field(id.TaskKey)
	field(id.CoreTrust)
	field(renewBy)
	return []byte("wmi-trust/1\n" + agent + "\n" + nonce + "\n" + hex.EncodeToString(h.Sum(nil)))
}

// SignTrust signs an Identity answer to agent's request with nonce.
func SignTrust(agent, nonce string, id *Identity, key ed25519.PrivateKey) {
	id.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(key, TrustMessage(agent, nonce, *id)))
}

// ErrUnsignedTrust is an Identity answer without a signature (an older Core).
var ErrUnsignedTrust = errors.New("Core's answer is not signed")

// VerifyTrust checks an Identity answer to agent's request with nonce
// against Core's task key.
func VerifyTrust(agent, nonce string, id Identity, key ed25519.PublicKey) error {
	if id.Signature == "" {
		return ErrUnsignedTrust
	}
	sig, err := base64.StdEncoding.DecodeString(id.Signature)
	if err != nil || len(key) != ed25519.PublicKeySize || id.ID != agent || !ed25519.Verify(key, TrustMessage(agent, nonce, id), sig) {
		return errors.New("Core's answer does not verify against the pinned task key")
	}
	return nil
}

// Trust modes for Core's HTTPS certificate: the pinned private authority
// only, the pinned authority and the system's (while Core moves to a
// publicly trusted certificate), or the system's only.
const (
	TrustPinned = "pinned"
	TrustBoth   = "both"
	TrustPublic = "public"
)

// ValidTrust reports whether mode is a trust mode.
func ValidTrust(mode string) bool {
	return mode == TrustPinned || mode == TrustBoth || mode == TrustPublic
}

// TrustProblem is what an agent reports, on a connection verified against
// the system's authorities, when it cannot verify Core's certificate against
// the authority it pins but the system's authorities trust it. Core only
// shows it.
type TrustProblem struct {
	// Issuer is the common name of the authority that issued Core's
	// certificate, as the agent saw it.
	Issuer string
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
	// ArtifactSHA256 is the artifact's SHA-256 (hex); the agent refuses an
	// artifact download that does not match it.
	ArtifactSHA256 string `json:",omitempty"`
	// Tenant is the tenant (decimal ID) a task acts for, "" for the
	// platform. A tenant task is held to the tenant workload policy
	// (internal/tenancy/workload) by Core and again by the agent, which
	// checks the tenant against the label of every object it touches.
	// Core sends tenant tasks only to agents that report the policy
	// (Tenancy); the signature covers it (TaskMessage, wmi-task/2), so an
	// older agent, which would ignore it, cannot verify such a task and
	// refuses it.
	Tenant string `json:",omitempty"`
	// Signature is Core's Ed25519 signature over TaskMessage (base64).
	Signature string `json:",omitempty"`
}

// TaskMessage is what Core signs for a task delivered to agent: the task ID,
// the agent's ID, the kind, the deadline and a hash of everything else the
// agent acts on. A task captured for one agent, changed in transit or
// replayed after its deadline does not verify. Fields added to Task later
// need a new version prefix here.
func TaskMessage(agent string, t Task) []byte {
	h := sha256.New()
	field := func(b []byte) {
		var n [8]byte
		binary.BigEndian.PutUint64(n[:], uint64(len(b)))
		h.Write(n[:])
		h.Write(b)
	}
	field([]byte(t.Method))
	field([]byte(t.Path))
	field([]byte(t.Action))
	field([]byte(t.Project))
	field([]byte(t.Definition))
	keys := make([]string, 0, len(t.Header))
	for k := range t.Header {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	field([]byte(strconv.Itoa(len(keys))))
	for _, k := range keys {
		field([]byte(k))
		field([]byte(strconv.Itoa(len(t.Header[k]))))
		for _, v := range t.Header[k] {
			field([]byte(v))
		}
	}
	field(t.Body)
	field([]byte(strconv.FormatBool(t.Artifact)))
	field([]byte(t.ArtifactSHA256))
	prefix := "wmi-task/1\n"
	if t.Tenant != "" {
		// Tasks for a tenant are a new version, which older agents do not
		// verify; platform tasks keep version 1.
		field([]byte(t.Tenant))
		prefix = "wmi-task/2\n"
	}
	return []byte(prefix + agent + "\n" + t.ID + "\n" + t.Kind + "\n" + strconv.FormatInt(t.Deadline.UnixNano(), 10) + "\n" + hex.EncodeToString(h.Sum(nil)))
}

// SignTask signs t for agent with Core's task key.
func SignTask(agent string, t *Task, key ed25519.PrivateKey) {
	t.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(key, TaskMessage(agent, *t)))
}

// ErrUnsignedTask is a task without a signature.
var ErrUnsignedTask = errors.New("task is not signed by Core")

// VerifyTask checks t's signature for agent against Core's pinned task key
// and that its deadline has not passed.
func VerifyTask(agent string, t Task, key ed25519.PublicKey, now time.Time) error {
	if t.Signature == "" {
		return ErrUnsignedTask
	}
	sig, err := base64.StdEncoding.DecodeString(t.Signature)
	if err != nil || len(key) != ed25519.PublicKeySize || !ed25519.Verify(key, TaskMessage(agent, t), sig) {
		return errors.New("task signature does not verify against Core's pinned task key")
	}
	if t.Deadline.IsZero() || now.After(t.Deadline) {
		return errors.New("task deadline has passed")
	}
	// The agent remembers task IDs for MaxTaskLifetime; a later deadline
	// would let the task be replayed after it was forgotten.
	if t.Deadline.Sub(now) > MaxTaskLifetime {
		return errors.New("task deadline is too far ahead")
	}
	return nil
}

// MaxTaskLifetime is the furthest ahead a task's deadline may be: Core
// gives the longest tasks (backups, OS updates, Host Scripts) 24 hours,
// plus an hour for clock differences. Agents remember accepted task IDs
// this long.
const MaxTaskLifetime = 25 * time.Hour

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
	// Security is the environment's restrictions (environments.Security),
	// checked against the configuration Compose resolves on the server.
	// Agents predating it ignore it; Core still checks the files it sends.
	Security json.RawMessage `json:",omitempty"`
}

// ComposeTreeV2 is the body of a "compose-tree-v2" task, a Git Stack: as
// ComposeTree, with the Stack's settings (Compose files, environment, env
// files and deploy steps) as stacks.ExecutionOptions, registry credentials
// included.
type ComposeTreeV2 struct {
	File, Commit string
	Options      json.RawMessage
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
	// Instance is the agent process sending it (Poll.Instance).
	Instance string `json:",omitempty"`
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
	infoMu.RLock()
	defer infoMu.RUnlock()
	// Core shows which version runs where.
	r.Header.Set("X-WMI-Agent-Version", version.Version)
	r.Header.Set("X-WMI-Agent-Platform", runtime.GOOS+"/"+runtime.GOARCH)
	// And, for in-app upgrades, the container it runs in and its image.
	if Container != "" {
		r.Header.Set("X-WMI-Agent-Container", Container)
		r.Header.Set("X-WMI-Agent-Image", Image)
	}
	if Install != "" {
		r.Header.Set("X-WMI-Agent-Install", Install)
	}
	// Whether it refuses what would give Core the host through Docker, so
	// Core can show which servers run without it.
	if Restrictions != "" {
		r.Header.Set("X-WMI-Agent-Restrictions", Restrictions)
	}
	// Which opt-in options it runs with, so Core can show them (it cannot
	// change them).
	if Options != "" {
		r.Header.Set("X-WMI-Agent-Options", Options)
	}
	// The tenant workload policy version it enforces, so Core sends tenant
	// work only to agents that check it.
	if Tenancy != "" {
		r.Header.Set("X-WMI-Agent-Tenancy", Tenancy)
	}
}

// Tenancy is the tenant workload policy version the agent enforces
// (workload.Version, decimal). The agent sets it at start; agents from
// before tenant work send nothing and never receive it.
var Tenancy string

// Options is the opt-in options the agent runs with (FormatOptions). The
// agent sets it at start; agents from before it send nothing, and Core
// shows their options as unknown.
var Options string

// FormatOptions is the X-WMI-Agent-Options value for options (flag names
// without the dash): comma-separated, or "none" when there are none.
func FormatOptions(options []string) string {
	if len(options) == 0 {
		return "none"
	}
	return strings.Join(options, ",")
}

// ParseOptions reads an X-WMI-Agent-Options value. ok is false when there
// is none or it is malformed (an agent from before it), so Core keeps the
// options unknown. Names Core does not know are kept, for agents newer
// than Core.
func ParseOptions(value string) (options []string, ok bool) {
	if value == "none" {
		return []string{}, true
	}
	if value == "" || len(value) > 1024 {
		return nil, false
	}
	parts := strings.Split(value, ",")
	if len(parts) > 64 {
		return nil, false
	}
	for _, p := range parts {
		if !optionName.MatchString(p) {
			return nil, false
		}
		if !slices.Contains(options, p) {
			options = append(options, p)
		}
	}
	return options, true
}

var optionName = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}$`)

// Restrictions is what the agent refuses whatever Core sends: "docker"
// with -docker-restricted, "none" without. The agent sets it at start;
// agents from before it send nothing.
var Restrictions string

// How an agent that can upgrade itself from Core (NativeUpgradeTask) is
// installed: the wemanageit-agent systemd service, or the WeManageItAgent
// Windows service.
const (
	InstallSystemd = "systemd"
	InstallWindows = "windows"
)

// Install is one of them, or empty for any other agent. The agent sets it
// at start.
var Install string

// NativeUpgradeTask replaces a system service agent's binary with a signed release
// (body NativeUpgrade, the binary as the task's artifact).
const NativeUpgradeTask = "agent-upgrade"

// NativeUpgrade is the body of a NativeUpgradeTask. Manifest and Signature
// are the release's signed manifest and its signature (base64), which must
// name Version and, for Platform, the artifact's SHA-256. ID is Core's
// upgrade, which the agent reports a rollback for. Timeout is how
// long the new agent has to reach Core before the previous one is put back.
type NativeUpgrade struct {
	ID, Version, Platform string
	Manifest, Signature   string
	Timeout               time.Duration
}

// Container is the ID of the container the agent runs in, or "none" outside
// one; Image is the container's image reference. The agent sets them at
// start.
var Container, Image string

// infoMu guards what the agent reports about itself (Container, Image,
// Install, Restrictions, Options, Tenancy) between the agent setting it
// and Sign reading it.
var infoMu sync.RWMutex

// SetInfo sets one of the values the agent reports about itself. A value
// that stays the same is not written again, so the agents tests run in
// one process, which all find the same, never race on it.
func SetInfo(p *string, v string) {
	infoMu.Lock()
	defer infoMu.Unlock()
	if *p != v {
		*p = v
	}
}

// Checkin is an asynchronous agent's periodic report. Snapshot holds the raw
// responses for SnapshotPaths ("docker:" or "kubernetes:" prefixed) and
// "stats" (a host usage sample), and TelemetrySnapshot ("observability")
// for what the agent collected since its last check-in. Observe is the
// digest of the collection configuration it runs (see ObserveDigest).
type Checkin struct {
	Mode     string
	Interval int
	Snapshot map[string]json.RawMessage
	Observe  string `json:",omitempty"`
	// SecretFiles is as in a Poll.
	SecretFiles string `json:",omitempty"`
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
