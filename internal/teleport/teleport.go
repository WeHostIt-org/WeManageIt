// Package teleport is WeManageIt's client of a Teleport cluster: the
// Cluster interface the teleport module uses, its implementation over
// Teleport's own Go API client (api.go, the Apache-2.0 api module only,
// never Teleport's AGPL lib packages) and the SSH terminal session Core
// runs through Teleport's proxy. teleporttest fakes a cluster for tests.
// See docs/design/teleport.md.
package teleport

import (
	"context"
	"crypto"
	"encoding/json"
	"errors"
	"net"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// Info is what a cluster says about itself and the identity Core uses.
type Info struct {
	Cluster string `json:"cluster"`
	Version string `json:"version"`
	// User is the identity's Teleport user (the bot's user, bot-<name>).
	User string `json:"user"`
	// Expires is when the identity's certificates expire.
	Expires time.Time `json:"expires"`
}

// Node is a Teleport SSH node.
type Node struct {
	ID       string            `json:"id"`
	Hostname string            `json:"hostname"`
	Addr     string            `json:"addr"`
	Version  string            `json:"version"`
	SubKind  string            `json:"subKind,omitempty"`
	Labels   map[string]string `json:"labels"`
}

// AccessRequest is a Teleport access request. State is pending, approved,
// denied or promoted (Teleport's own names, lower case).
type AccessRequest struct {
	ID                 string    `json:"id"`
	User               string    `json:"user"`
	State              string    `json:"state"`
	Roles              []string  `json:"roles"`
	Resources          []string  `json:"resources"`
	Reason             string    `json:"reason"`
	SuggestedReviewers []string  `json:"suggestedReviewers"`
	Created            time.Time `json:"created"`
	Expires            time.Time `json:"expires"`
	// AccessUntil is how long approved access would last.
	AccessUntil time.Time `json:"accessUntil"`
	// Reviewer and ResolveReason say who resolved it in Teleport and why.
	Reviewer      string `json:"reviewer"`
	ResolveReason string `json:"resolveReason"`
}

// Event is one entry of Teleport's audit log. Raw is the whole event.
type Event struct {
	UID          string          `json:"uid"`
	Type         string          `json:"type"`
	Code         string          `json:"code"`
	Time         time.Time       `json:"time"`
	User         string          `json:"user"`
	Login        string          `json:"login"`
	ServerID     string          `json:"serverId"`
	ServerHost   string          `json:"serverHost"`
	SessionID    string          `json:"sessionId"`
	Impersonator string          `json:"impersonator"`
	Success      *bool           `json:"success,omitempty"`
	Raw          json.RawMessage `json:"raw"`
}

// CertRequest asks for short-lived certificates for User (the identity's
// own user, or another one it may impersonate) to reach Node.
type CertRequest struct {
	User string
	Node string
	TTL  time.Duration
	// SSHPublicKey is in authorized_keys form; TLSPublicKey PKIX DER.
	SSHPublicKey []byte
	TLSPublicKey []byte
}

// Certs are a user's certificates and the cluster's authorities.
type Certs struct {
	// SSH is the user certificate in authorized_keys form; TLS is PEM.
	SSH []byte
	TLS []byte
	// TLSCAs are PEM certificates; HostCAs are the SSH host authorities'
	// public keys, which sign node host certificates.
	TLSCAs  [][]byte
	HostCAs []ssh.PublicKey
}

// Cluster is a connection to one Teleport cluster as Core's identity.
type Cluster interface {
	Ping(ctx context.Context) (Info, error)
	Nodes(ctx context.Context) ([]Node, error)
	AccessRequests(ctx context.Context) ([]AccessRequest, error)
	// SetRequestState approves or denies a pending request.
	SetRequestState(ctx context.Context, id string, approve bool, reason string, annotations map[string][]string) error
	// Events reads the audit log from from on, oldest first, continuing
	// at startKey; it returns the key to continue at ("" at the end).
	Events(ctx context.Context, from time.Time, startKey string, limit int) ([]Event, string, error)
	UserCerts(ctx context.Context, req CertRequest) (Certs, error)
	// Dial reaches node through the proxy as the user certs belong to.
	Dial(ctx context.Context, certs Certs, key crypto.Signer, node string) (net.Conn, error)
	Close() error
}

// Unavailable reports an error from a cluster that cannot be reached, as
// opposed to a refusal.
func Unavailable(err error) bool {
	if err == nil {
		return false
	}
	var ne net.Error
	if errors.As(err, &ne) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "connection refused") || strings.Contains(s, "unavailable") || strings.Contains(s, "no such host") || strings.Contains(s, "connection problem")
}

// Logins are the Unix logins a user certificate allows, without
// Teleport's internal principals.
func Logins(cert *ssh.Certificate) []string {
	var out []string
	for _, p := range cert.ValidPrincipals {
		if !strings.HasPrefix(p, "-teleport-") {
			out = append(out, p)
		}
	}
	return out
}

// HostKeyCallback accepts a node's host certificate signed by one of
// cas, for the principal the connection was made to.
func HostKeyCallback(cas []ssh.PublicKey) ssh.HostKeyCallback {
	checker := &ssh.CertChecker{IsHostAuthority: func(auth ssh.PublicKey, _ string) bool {
		for _, ca := range cas {
			if string(ca.Marshal()) == string(auth.Marshal()) {
				return true
			}
		}
		return false
	}}
	return func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		if _, ok := key.(*ssh.Certificate); !ok {
			return errors.New("The node did not present a Teleport host certificate")
		}
		return checker.CheckHostKey(hostname, remote, key)
	}
}

// ParseUserCert reads an authorized_keys form user certificate.
func ParseUserCert(raw []byte) (*ssh.Certificate, error) {
	key, _, _, _, err := ssh.ParseAuthorizedKey(raw)
	if err != nil {
		return nil, err
	}
	cert, ok := key.(*ssh.Certificate)
	if !ok || cert.CertType != ssh.UserCert {
		return nil, errors.New("Teleport did not return an SSH user certificate")
	}
	return cert, nil
}
