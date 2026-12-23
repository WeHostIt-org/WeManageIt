package webanalytics

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/agentprotocol"
)

// readLog counts the pages an access log names since the last read. Where
// it got to is kept first: a page lost to a restart is better than one
// counted twice.
func (m *Module) readLog(ctx context.Context, server, path string, sites []Site) error {
	in := agentprotocol.ProxyLogRequest{Path: path, Query: []string{"utm_source", "utm_medium", "utm_campaign"}}
	for _, s := range sites {
		in.Hosts = append(in.Hosts, s.Domains...)
		in.Query = append(in.Query, s.KeepQuery...)
	}
	slices.Sort(in.Hosts)
	slices.Sort(in.Query)
	in.Hosts, in.Query = slices.Compact(in.Hosts), slices.Compact(in.Query)
	if len(in.Hosts) > 500 || len(in.Query) > 500 {
		return m.logState(ctx, server, path, "", agentprotocol.ProxyError, "Too many domains share this access log")
	}
	if err := m.DB.QueryRow(ctx, `SELECT cursor FROM web_analytics_logs WHERE server_id=$1 AND path=$2`, server, path).Scan(&in.Cursor); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	res, err := m.ProxyLog(readCtx, server, in)
	cancel()
	if err != nil {
		return m.logState(ctx, server, path, in.Cursor, agentprotocol.ProxyError, clip(err.Error(), 300))
	}
	if res.State == agentprotocol.ProxyOK && res.Pages == nil {
		return m.logState(ctx, server, path, in.Cursor, agentprotocol.ProxyError, "The server's agent is too old to read page views; update it")
	}
	if res.Cursor == "" {
		res.Cursor = in.Cursor
	}
	message, nameless := res.Message, 0
	for _, p := range res.Pages {
		if p.UserAgent == "" {
			nameless++
		}
	}
	if message == "" && nameless > 0 && nameless == len(res.Pages) {
		message = "The access log leaves out the User-Agent header, so people cannot be told from crawlers and nothing is counted; keep that header in Traefik's access log"
	}
	if err = m.logState(ctx, server, path, res.Cursor, res.State, clip(message, 300)); err != nil {
		return err
	}
	now := m.now().UTC()
	var errs []error
	for _, p := range res.Pages {
		at := p.At
		if at.After(now) || at.IsZero() {
			at = now
		}
		for _, s := range sites {
			if !covers(s.Domains, p.Host) || (s.RespectSignals && p.Signal) {
				continue
			}
			err := m.count(ctx, s, visit{Hit: Hit{Kind: KindView, URL: "https://" + p.Host + "/" + strings.TrimPrefix(p.Path, "/"), Referrer: p.Referrer}, at: at, address: p.Client, agent: p.UserAgent})
			if err != nil && !errors.Is(err, errInvalid) && !errors.Is(err, errFull) {
				errs = append(errs, err)
			}
		}
		if len(errs) > 10 {
			break
		}
	}
	return errors.Join(errs...)
}

func (m *Module) logState(ctx context.Context, server, path, cursor, state, message string) error {
	_, err := m.DB.Exec(ctx, `INSERT INTO web_analytics_logs(server_id,path,cursor,state,message,checked_at) VALUES($1,$2,$3,$4,$5,$6)
 ON CONFLICT(server_id,path) DO UPDATE SET cursor=EXCLUDED.cursor,state=EXCLUDED.state,message=EXCLUDED.message,checked_at=EXCLUDED.checked_at`, server, path, cursor, state, message, m.now())
	return err
}
