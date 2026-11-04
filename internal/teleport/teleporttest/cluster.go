// Package teleporttest is an in-memory Teleport cluster for tests: nodes,
// access requests, an audit log with a cursor, user certificates with
// impersonation rules, and nodes reached through a fake proxy that run an
// in-process SSH server trusting the cluster's user authority.
package teleporttest

import (
	"bytes"
	"context"
	"crypto"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"wemanageit/internal/teleport"
)

// Cluster is a fake teleport.Cluster. Exported fields may be changed by
// tests between calls (under Lock).
type Cluster struct {
	sync.Mutex
	Name, Version, User string
	Expires             time.Time
	NodeList            []teleport.Node
	Requests            []teleport.AccessRequest
	Log                 []teleport.Event
	// LoginsOf are each user's logins; Impersonable the users the
	// identity may impersonate (any when nil).
	LoginsOf     map[string][]string
	Impersonable []string
	// Down makes every call fail as unreachable.
	Down bool
	// Updates records SetRequestState calls.
	Updates []Update
	// Opened records the shells the nodes started (user@node).
	Opened []string

	userCA, hostCA ssh.Signer
}

// Update is one SetRequestState call.
type Update struct {
	ID          string
	Approve     bool
	Reason      string
	Annotations map[string][]string
}

var errDown = &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}

// New makes a cluster named name whose identity is user bot-wemanageit.
func New(name string) *Cluster {
	return &Cluster{Name: name, Version: "17.2.0", User: "bot-wemanageit", Expires: time.Now().Add(time.Hour), LoginsOf: map[string][]string{},
		userCA: signer(), hostCA: signer()}
}

func signer() ssh.Signer {
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	s, _ := ssh.NewSignerFromKey(key)
	return s
}

func (c *Cluster) check() error {
	if c.Down {
		return errDown
	}
	return nil
}

func (c *Cluster) Close() error { return nil }

func (c *Cluster) Ping(context.Context) (teleport.Info, error) {
	c.Lock()
	defer c.Unlock()
	if err := c.check(); err != nil {
		return teleport.Info{}, err
	}
	return teleport.Info{Cluster: c.Name, Version: c.Version, User: c.User, Expires: c.Expires}, nil
}

func (c *Cluster) Nodes(context.Context) ([]teleport.Node, error) {
	c.Lock()
	defer c.Unlock()
	if err := c.check(); err != nil {
		return nil, err
	}
	return slices.Clone(c.NodeList), nil
}

func (c *Cluster) AccessRequests(context.Context) ([]teleport.AccessRequest, error) {
	c.Lock()
	defer c.Unlock()
	if err := c.check(); err != nil {
		return nil, err
	}
	return slices.Clone(c.Requests), nil
}

func (c *Cluster) SetRequestState(_ context.Context, id string, approve bool, reason string, annotations map[string][]string) error {
	c.Lock()
	defer c.Unlock()
	if err := c.check(); err != nil {
		return err
	}
	for i, r := range c.Requests {
		if r.ID != id {
			continue
		}
		if r.State != "pending" {
			return fmt.Errorf("the access request is already %s", r.State)
		}
		c.Requests[i].State, c.Requests[i].ResolveReason = "denied", reason
		if approve {
			c.Requests[i].State = "approved"
		}
		c.Updates = append(c.Updates, Update{ID: id, Approve: approve, Reason: reason, Annotations: annotations})
		return nil
	}
	return errors.New("access request not found")
}

// Emit appends an event to the audit log; its UID is its position.
func (c *Cluster) Emit(e teleport.Event) {
	c.Lock()
	defer c.Unlock()
	if e.UID == "" {
		e.UID = "uid-" + strconv.Itoa(len(c.Log)+1)
	}
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	if e.Raw == nil {
		e.Raw, _ = json.Marshal(map[string]any{"event": e.Type, "uid": e.UID, "user": e.User, "login": e.Login, "server_id": e.ServerID, "sid": e.SessionID})
	}
	c.Log = append(c.Log, e)
}

// Events pages the log; the key is the index of the next event.
func (c *Cluster) Events(_ context.Context, from time.Time, startKey string, limit int) ([]teleport.Event, string, error) {
	c.Lock()
	defer c.Unlock()
	if err := c.check(); err != nil {
		return nil, "", err
	}
	start, _ := strconv.Atoi(startKey)
	var out []teleport.Event
	i := start
	for ; i < len(c.Log) && len(out) < limit; i++ {
		if !c.Log[i].Time.Before(from) {
			out = append(out, c.Log[i])
		}
	}
	if i >= len(c.Log) {
		return out, "", nil
	}
	return out, strconv.Itoa(i), nil
}

func (c *Cluster) UserCerts(_ context.Context, req teleport.CertRequest) (teleport.Certs, error) {
	c.Lock()
	defer c.Unlock()
	if err := c.check(); err != nil {
		return teleport.Certs{}, err
	}
	user := req.User
	if user == "" {
		user = c.User
	}
	if user != c.User && c.Impersonable != nil && !slices.Contains(c.Impersonable, user) {
		return teleport.Certs{}, fmt.Errorf("access denied: %s may not impersonate %s", c.User, user)
	}
	logins, ok := c.LoginsOf[user]
	if !ok {
		return teleport.Certs{}, fmt.Errorf("user %q is not found", user)
	}
	pub, _, _, _, err := ssh.ParseAuthorizedKey(req.SSHPublicKey)
	if err != nil {
		return teleport.Certs{}, err
	}
	cert := &ssh.Certificate{Key: pub, CertType: ssh.UserCert, KeyId: user, ValidPrincipals: append(slices.Clone(logins), "-teleport-internal-join"),
		ValidAfter: uint64(time.Now().Add(-time.Minute).Unix()), ValidBefore: uint64(time.Now().Add(req.TTL).Unix()),
		Permissions: ssh.Permissions{Extensions: map[string]string{"permit-pty": ""}}}
	if err := cert.SignCert(rand.Reader, c.userCA); err != nil {
		return teleport.Certs{}, err
	}
	return teleport.Certs{SSH: ssh.MarshalAuthorizedKey(cert), HostCAs: []ssh.PublicKey{c.hostCA.PublicKey()}}, nil
}

// HostCA is the cluster's host authority.
func (c *Cluster) HostCA() ssh.PublicKey { return c.hostCA.PublicKey() }

// Dial connects to an in-process SSH server for node: it presents a host
// certificate for the node's ID and accepts user certificates from the
// cluster's user authority.
func (c *Cluster) Dial(_ context.Context, _ teleport.Certs, _ crypto.Signer, node string) (net.Conn, error) {
	c.Lock()
	defer c.Unlock()
	if err := c.check(); err != nil {
		return nil, err
	}
	if !slices.ContainsFunc(c.NodeList, func(n teleport.Node) bool { return n.ID == node }) {
		return nil, fmt.Errorf("failed connecting to host %s: not found", node)
	}
	hostKey := signer()
	hc := &ssh.Certificate{Key: hostKey.PublicKey(), CertType: ssh.HostCert, KeyId: node, ValidPrincipals: []string{node},
		ValidAfter: uint64(time.Now().Add(-time.Minute).Unix()), ValidBefore: uint64(time.Now().Add(time.Hour).Unix())}
	if err := hc.SignCert(rand.Reader, c.hostCA); err != nil {
		return nil, err
	}
	certSigner, err := ssh.NewCertSigner(hc, hostKey)
	if err != nil {
		return nil, err
	}
	// A loopback connection, not net.Pipe: both SSH ends send their
	// version first, which an unbuffered pipe deadlocks on.
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	go func() {
		defer l.Close()
		if server, err := l.Accept(); err == nil {
			c.serve(server, certSigner, node)
		}
	}()
	return net.Dial("tcp", l.Addr().String())
}

func (c *Cluster) serve(conn net.Conn, host ssh.Signer, node string) {
	checker := &ssh.CertChecker{IsUserAuthority: func(auth ssh.PublicKey) bool { return bytes.Equal(auth.Marshal(), c.userCA.PublicKey().Marshal()) }}
	cfg := &ssh.ServerConfig{PublicKeyCallback: checker.Authenticate}
	cfg.AddHostKey(host)
	sc, chans, reqs, err := ssh.NewServerConn(conn, cfg)
	if err != nil {
		conn.Close()
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		if nc.ChannelType() != "session" {
			nc.Reject(ssh.UnknownChannelType, "only sessions")
			continue
		}
		ch, creqs, err := nc.Accept()
		if err != nil {
			continue
		}
		go c.session(ch, creqs, sc.User()+"@"+node)
	}
}

// session echoes input after a greeting and exits on "exit".
func (c *Cluster) session(ch ssh.Channel, reqs <-chan *ssh.Request, who string) {
	defer ch.Close()
	for req := range reqs {
		switch req.Type {
		case "pty-req", "window-change":
			req.Reply(true, nil)
		case "shell":
			req.Reply(true, nil)
			c.Lock()
			c.Opened = append(c.Opened, who)
			c.Unlock()
			fmt.Fprintf(ch, "logged in as %s\r\n", who)
			go func() {
				buf := make([]byte, 256)
				var line []byte
				for {
					n, err := ch.Read(buf)
					if err != nil {
						return
					}
					ch.Write(buf[:n])
					line = append(line, buf[:n]...)
					if bytes.Contains(line, []byte("exit")) {
						status := make([]byte, 4)
						binary.BigEndian.PutUint32(status, 0)
						ch.SendRequest("exit-status", false, status)
						ch.Close()
						return
					}
				}
			}()
		default:
			req.Reply(false, nil)
		}
	}
	_, _ = io.Copy(io.Discard, ch)
}
