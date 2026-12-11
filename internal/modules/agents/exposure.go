package agents

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/netip"
	"strings"
	"time"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// ExposureListen reads what a server listens on and its interface
// addresses through its agent, read-only.
func (m *Module) ExposureListen(ctx context.Context, id string, in agentprotocol.ExposureListenRequest) (agentprotocol.ExposureListen, error) {
	var res agentprotocol.ExposureListen
	body, err := json.Marshal(in)
	if err != nil {
		return res, err
	}
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.ExposureListenTask, Body: body})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return res, ErrAgentPredatesExposure
		}
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 4<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}

// ExposureScan runs an external scan from a vantage server's agent. The
// agent refuses it unless started with -exposure-scanner, and keeps its own
// caps; Core sends only targets it verified.
func (m *Module) ExposureScan(ctx context.Context, id string, in agentprotocol.ExposureScanRequest) (agentprotocol.ExposureScanResult, error) {
	var res agentprotocol.ExposureScanResult
	body, err := json.Marshal(in)
	if err != nil {
		return res, err
	}
	ctx, cancel := context.WithTimeout(ctx, (agentprotocol.MaxScanSeconds+30)*time.Second)
	defer cancel()
	response, err := m.stream(ctx, id, agentprotocol.Task{Kind: agentprotocol.ExposureScanTask, Body: body, Deadline: time.Now().Add((agentprotocol.MaxScanSeconds + 20) * time.Second)})
	if err != nil {
		if strings.Contains(err.Error(), "Unknown agent operation") {
			return res, ErrAgentPredatesExposure
		}
		return res, err
	}
	defer response.Body.Close()
	if err := json.NewDecoder(io.LimitReader(response.Body, 8<<20)).Decode(&res); err != nil {
		return res, errors.New("The agent answered in a form Core does not read")
	}
	return res, nil
}

// ErrAgentPredatesExposure is an agent too old for exposure reads and
// scans.
var ErrAgentPredatesExposure = errors.New("This Server's agent predates exposure reads; upgrade it")

// peerAddress is the address an agent's request came from when it reached
// Core's own TLS directly: no forwarding headers, and HTTPS ended at Core
// (mtls or tls). Behind a reverse proxy the connecting address is the
// proxy's, which proves nothing about the server, so it is not kept.
func peerAddress(r *http.Request, transport string) (string, bool) {
	if transport != "mtls" && transport != "tls" || platform.Forwarded(r) {
		return "", false
	}
	host := r.RemoteAddr
	if ap, err := netip.ParseAddrPort(host); err == nil {
		return ap.Addr().Unmap().String(), true
	}
	if a, err := netip.ParseAddr(host); err == nil {
		return a.Unmap().String(), true
	}
	return "", false
}

// PeerAddresses are the addresses each agent last connected from directly,
// with when, for agents seen in the last window (Firewall Exposure's
// ownership proof: a TCP handshake from that address reached Core).
func (m *Module) PeerAddresses(ctx context.Context, window time.Duration) (map[string]PeerAddress, error) {
	rows, err := m.DB.Query(ctx, `SELECT id::text,host(peer_address),peer_seen FROM agents WHERE peer_address IS NOT NULL AND NOT revoked AND peer_seen > $1`, time.Now().Add(-window))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]PeerAddress{}
	for rows.Next() {
		var id string
		var p PeerAddress
		if rows.Scan(&id, &p.Address, &p.Seen) == nil {
			out[id] = p
		}
	}
	return out, rows.Err()
}

// PeerAddress is where an agent connected from, and when.
type PeerAddress struct {
	Address string
	Seen    time.Time
}
