package server

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"wemanageit/internal/modules/agents"
	"wemanageit/internal/modules/ai"
)

// aiServerAddresses tells AI Local Models whether a Server is the host
// Core runs on (its Docker endpoint is a local socket) and which addresses
// WeManageIt knows it has: the address its agent last connected from, the
// interface addresses its agent reported (host management's exposure
// checks), and the address in its Docker endpoint. A typed address never
// counts.
func aiServerAddresses(db *pgxpool.Pool, agentModule *agents.Module) func(ctx context.Context, environmentID string) (bool, []netip.Addr, error) {
	return func(ctx context.Context, environmentID string) (bool, []netip.Addr, error) {
		var endpoint string
		err := db.QueryRow(ctx, `SELECT endpoint FROM environments WHERE id::text=$1`, environmentID).Scan(&endpoint)
		if errors.Is(err, pgx.ErrNoRows) {
			return false, nil, ai.StatusError(404, "No such Server")
		}
		if err != nil {
			return false, nil, ai.StatusError(500, "Could not read the Server")
		}
		if strings.HasPrefix(endpoint, "unix://") || strings.HasPrefix(endpoint, "npipe://") {
			return true, nil, nil
		}
		var out []netip.Addr
		add := func(s string) {
			if a, err := netip.ParseAddr(s); err == nil {
				out = append(out, a.Unmap().WithZone(""))
			}
		}
		if agent, ok := strings.CutPrefix(endpoint, "agent://"); ok {
			if peers, err := agentModule.PeerAddresses(ctx, 24*time.Hour); err == nil {
				add(peers[agent].Address)
			}
			var raw []byte
			// The exposure table belongs to the Firewall module, which
			// another edition may leave out.
			var exists bool
			if db.QueryRow(ctx, `SELECT to_regclass('fw_exposure_hosts') IS NOT NULL`).Scan(&exists) == nil && exists {
				_ = db.QueryRow(ctx, `SELECT addresses FROM fw_exposure_hosts WHERE environment_id::text=$1`, environmentID).Scan(&raw)
				var list []struct{ Address string }
				_ = json.Unmarshal(raw, &list)
				for _, a := range list {
					add(a.Address)
				}
			}
		} else if u, err := url.Parse(endpoint); err == nil && u.Host != "" {
			host, _, err := net.SplitHostPort(u.Host)
			if err != nil {
				host = u.Host
			}
			add(strings.Trim(host, "[]"))
		}
		return false, out, nil
	}
}
