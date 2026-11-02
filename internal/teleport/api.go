package teleport

import (
	"context"
	"crypto"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"errors"
	"net"
	"strings"
	"time"

	"github.com/gravitational/teleport/api/client"
	"github.com/gravitational/teleport/api/client/proto"
	"github.com/gravitational/teleport/api/client/proxy"
	"github.com/gravitational/teleport/api/client/webclient"
	"github.com/gravitational/teleport/api/identityfile"
	"github.com/gravitational/teleport/api/types"
	"golang.org/x/crypto/ssh"
)

// Connect opens a cluster at proxyAddr (host:port of Teleport's web proxy)
// as the identity in identity (an identity file: tbot's output or tctl
// auth sign --format=file). The identity is kept only in memory.
func Connect(ctx context.Context, proxyAddr, identity string) (Cluster, error) {
	id, err := identityfile.FromString(identity)
	if err != nil {
		return nil, errors.New("This is not a Teleport identity file")
	}
	user, err := identityUser(id.Certs.TLS)
	if err != nil {
		return nil, err
	}
	expires, _ := id.Expiry()
	findCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	found, err := webclient.Find(&webclient.Config{Context: findCtx, ProxyAddr: proxyAddr, Timeout: 15 * time.Second})
	if err != nil {
		return nil, errors.New("Could not reach the Teleport proxy at " + proxyAddr + ": " + err.Error())
	}
	clt, err := client.New(ctx, client.Config{Addrs: []string{proxyAddr}, Credentials: []client.Credentials{client.LoadIdentityFileFromString(identity)}, DialInBackground: true})
	if err != nil {
		return nil, err
	}
	c := &apiCluster{clt: clt, proxy: proxyAddr, cluster: found.ClusterName, version: found.ServerVersion, user: user, expires: expires,
		tlsRouting: found.Proxy.TLSRoutingEnabled, sshAddr: found.Proxy.SSH.SSHPublicAddr}
	if c.sshAddr == "" {
		host, _, _ := net.SplitHostPort(proxyAddr)
		c.sshAddr = net.JoinHostPort(host, "3023")
	}
	return c, nil
}

// identityUser is the Teleport user a TLS identity certificate names.
func identityUser(tlsPEM []byte) (string, error) {
	block, _ := pem.Decode(tlsPEM)
	if block == nil {
		return "", errors.New("The identity file has no TLS certificate")
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return "", errors.New("The identity file's TLS certificate is invalid")
	}
	return cert.Subject.CommonName, nil
}

type apiCluster struct {
	clt                    *client.Client
	proxy, sshAddr         string
	cluster, version, user string
	expires                time.Time
	tlsRouting             bool
}

func (c *apiCluster) Close() error { return c.clt.Close() }

func (c *apiCluster) Ping(ctx context.Context) (Info, error) {
	p, err := c.clt.Ping(ctx)
	if err != nil {
		return Info{}, err
	}
	return Info{Cluster: p.ClusterName, Version: p.ServerVersion, User: c.user, Expires: c.expires}, nil
}

func (c *apiCluster) Nodes(ctx context.Context) ([]Node, error) {
	servers, err := client.GetAllResources[types.Server](ctx, c.clt, &proto.ListResourcesRequest{ResourceType: types.KindNode, Limit: 500})
	if err != nil {
		return nil, err
	}
	out := make([]Node, 0, len(servers))
	for _, s := range servers {
		out = append(out, Node{ID: s.GetName(), Hostname: s.GetHostname(), Addr: s.GetAddr(), Version: s.GetTeleportVersion(), SubKind: s.GetSubKind(), Labels: s.GetAllLabels()})
	}
	return out, nil
}

func requestState(s types.RequestState) string {
	switch s {
	case types.RequestState_PENDING:
		return "pending"
	case types.RequestState_APPROVED:
		return "approved"
	case types.RequestState_DENIED:
		return "denied"
	case types.RequestState_PROMOTED:
		return "promoted"
	}
	return "none"
}

func (c *apiCluster) AccessRequests(ctx context.Context) ([]AccessRequest, error) {
	list, err := c.clt.GetAccessRequests(ctx, types.AccessRequestFilter{})
	if err != nil {
		return nil, err
	}
	out := make([]AccessRequest, 0, len(list))
	for _, r := range list {
		a := AccessRequest{ID: r.GetName(), User: r.GetUser(), State: requestState(r.GetState()), Roles: r.GetRoles(), Reason: r.GetRequestReason(),
			SuggestedReviewers: r.GetSuggestedReviewers(), Created: r.GetCreationTime(), Expires: r.Expiry(), AccessUntil: r.GetAccessExpiry(), ResolveReason: r.GetResolveReason()}
		for _, id := range r.GetRequestedResourceIDs() {
			a.Resources = append(a.Resources, id.Kind+"/"+id.Name)
		}
		if reviews := r.GetReviews(); len(reviews) > 0 {
			a.Reviewer = reviews[len(reviews)-1].Author
		}
		if v := r.GetResolveAnnotations()["wemanageit/approver"]; len(v) > 0 && a.Reviewer == "" {
			a.Reviewer = v[0]
		}
		out = append(out, a)
	}
	return out, nil
}

func (c *apiCluster) SetRequestState(ctx context.Context, id string, approve bool, reason string, annotations map[string][]string) error {
	state := types.RequestState_DENIED
	if approve {
		state = types.RequestState_APPROVED
	}
	return c.clt.SetAccessRequestState(ctx, types.AccessRequestUpdate{RequestID: id, State: state, Reason: reason, Annotations: annotations})
}

func (c *apiCluster) Events(ctx context.Context, from time.Time, startKey string, limit int) ([]Event, string, error) {
	list, next, err := c.clt.SearchEvents(ctx, from.UTC(), time.Now().UTC(), "default", nil, limit, types.EventOrderAscending, startKey, "")
	if err != nil {
		return nil, "", err
	}
	out := make([]Event, 0, len(list))
	for _, e := range list {
		raw, err := json.Marshal(e)
		if err != nil {
			continue
		}
		out = append(out, DecodeEvent(raw, e.GetID(), e.GetType(), e.GetCode(), e.GetTime()))
	}
	return out, next, nil
}

// DecodeEvent reads the fields Core uses from an event's JSON.
func DecodeEvent(raw json.RawMessage, uid, typ, code string, at time.Time) Event {
	var f struct {
		UID          string `json:"uid"`
		User         string `json:"user"`
		Login        string `json:"login"`
		ServerID     string `json:"server_id"`
		ServerHost   string `json:"server_hostname"`
		SID          string `json:"sid"`
		Impersonator string `json:"impersonator"`
		Success      *bool  `json:"success"`
	}
	_ = json.Unmarshal(raw, &f)
	if uid == "" {
		uid = f.UID
	}
	return Event{UID: uid, Type: typ, Code: code, Time: at, User: f.User, Login: f.Login, ServerID: f.ServerID, ServerHost: f.ServerHost,
		SessionID: f.SID, Impersonator: f.Impersonator, Success: f.Success, Raw: raw}
}

func (c *apiCluster) UserCerts(ctx context.Context, req CertRequest) (Certs, error) {
	if req.User == "" {
		req.User = c.user
	}
	certs, err := c.clt.GenerateUserCerts(ctx, proto.UserCertsRequest{SSHPublicKey: req.SSHPublicKey, TLSPublicKey: req.TLSPublicKey, Username: req.User,
		Expires: time.Now().Add(req.TTL), RouteToCluster: c.cluster, NodeName: req.Node, Usage: proto.UserCertsRequest_All})
	if err != nil {
		return Certs{}, err
	}
	out := Certs{SSH: certs.SSH, TLS: certs.TLS, TLSCAs: certs.TLSCACerts}
	for _, line := range certs.SSHCACerts {
		out.HostCAs = append(out.HostCAs, hostCAKeys(line)...)
	}
	return out, nil
}

// hostCAKeys reads SSH authority keys given as authorized_keys or
// known_hosts ("@cert-authority …") lines.
func hostCAKeys(raw []byte) []ssh.PublicKey {
	var out []ssh.PublicKey
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "@cert-authority") {
			if _, _, key, _, _, err := ssh.ParseKnownHosts([]byte(line)); err == nil {
				out = append(out, key)
			}
			continue
		}
		if key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(line)); err == nil {
			out = append(out, key)
		}
	}
	return out
}

func (c *apiCluster) Dial(ctx context.Context, certs Certs, key crypto.Signer, node string) (net.Conn, error) {
	block, _ := pem.Decode(certs.TLS)
	if block == nil {
		return nil, errors.New("Teleport returned no TLS certificate")
	}
	pool := x509.NewCertPool()
	for _, ca := range certs.TLSCAs {
		pool.AppendCertsFromPEM(ca)
	}
	host, _, _ := net.SplitHostPort(c.proxy)
	tlsCert := tls.Certificate{Certificate: [][]byte{block.Bytes}, PrivateKey: key}
	addr := c.proxy
	if !c.tlsRouting {
		addr = c.sshAddr
	}
	pc, err := proxy.NewClient(ctx, proxy.ClientConfig{ProxyAddress: addr, TLSRoutingEnabled: c.tlsRouting,
		TLSConfigFunc: func(string) (*tls.Config, error) {
			return &tls.Config{Certificates: []tls.Certificate{tlsCert}, RootCAs: pool, ServerName: host, MinVersion: tls.VersionTLS12}, nil
		}})
	if err != nil {
		return nil, err
	}
	conn, _, err := pc.DialHost(ctx, net.JoinHostPort(node, "0"), c.cluster, nil)
	if err != nil {
		pc.Close()
		return nil, err
	}
	return &proxiedConn{Conn: conn, proxy: pc}, nil
}

// proxiedConn closes the proxy client with the connection.
type proxiedConn struct {
	net.Conn
	proxy *proxy.Client
}

func (p *proxiedConn) Close() error {
	err := p.Conn.Close()
	p.proxy.Close()
	return err
}
