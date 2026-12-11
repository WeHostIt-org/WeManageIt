package firewall

import (
	"context"
	"errors"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// cfRecord is a Cloudflare DNS record of type A or AAAA.
type cfRecord struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Type    string `json:"type"`
	Content string `json:"content"`
	Proxied bool   `json:"proxied"`
}

// cloudflareMaxRecords bounds the address records read from one zone.
const cloudflareMaxRecords = 2000

// cfRecords reads a zone's A and AAAA records. A token without DNS Read is
// told apart: the DNS comparison is then unavailable for that zone, and
// everything else still works.
func (m *Module) cfRecords(ctx context.Context, token, zone string) ([]cfRecord, string, error) {
	out := []cfRecord{}
	for _, typ := range []string{"A", "AAAA"} {
		for page := 1; page <= 20 && len(out) < cloudflareMaxRecords; page++ {
			var list []cfRecord
			err := m.cfCall(ctx, token, "GET", "/zones/"+url.PathEscape(zone)+"/dns_records?type="+typ+"&per_page=100&page="+strconv.Itoa(page), nil, &list)
			var cf cfError
			if errors.As(err, &cf) && (cf.Status == 401 || cf.Status == 403) {
				return nil, "The token cannot read DNS records; add DNS Read to compare records with your Servers", nil
			}
			if err != nil {
				return nil, "", err
			}
			for _, r := range list {
				if r, ok := cleanRecord(r); ok && len(out) < cloudflareMaxRecords {
					out = append(out, r)
				}
			}
			if len(list) < 100 {
				break
			}
		}
	}
	return out, "", nil
}

// cleanRecord keeps a well-formed A or AAAA record.
func cleanRecord(r cfRecord) (cfRecord, bool) {
	if r.Type != "A" && r.Type != "AAAA" || r.ID == "" || len(r.ID) > 64 {
		return r, false
	}
	a, err := netip.ParseAddr(strings.TrimSpace(r.Content))
	if err != nil || (r.Type == "A") != a.Unmap().Is4() {
		return r, false
	}
	name := cleanName(r.Name)
	if name == "" {
		return r, false
	}
	return cfRecord{ID: r.ID, Name: name, Type: r.Type, Content: a.Unmap().String(), Proxied: r.Proxied}, true
}

// keepRecords replaces a zone's records.
func (m *Module) keepRecords(ctx context.Context, conn, zone string, list []cfRecord, msg string, now time.Time) error {
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, `UPDATE fw_cloudflare_zones SET dns_message=$3 WHERE connection_id::text=$1 AND zone_id=$2`, conn, zone, clip(msg, 300)); err != nil {
		return err
	}
	if msg != "" {
		// Unreadable: what was read before is no longer known to be true.
		if _, err = tx.Exec(ctx, `DELETE FROM fw_cloudflare_dns WHERE connection_id::text=$1 AND zone_id=$2`, conn, zone); err != nil {
			return err
		}
		return tx.Commit(ctx)
	}
	ids := make([]string, 0, len(list))
	for _, r := range list {
		ids = append(ids, r.ID)
		if _, err = tx.Exec(ctx, `INSERT INTO fw_cloudflare_dns(connection_id,zone_id,record_id,name,type,content,proxied,checked_at) VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8)
 ON CONFLICT(connection_id,record_id) DO UPDATE SET zone_id=EXCLUDED.zone_id,name=EXCLUDED.name,type=EXCLUDED.type,content=EXCLUDED.content,proxied=EXCLUDED.proxied,checked_at=EXCLUDED.checked_at`,
			conn, zone, r.ID, r.Name, r.Type, r.Content, r.Proxied, now); err != nil {
			return err
		}
	}
	if _, err = tx.Exec(ctx, `DELETE FROM fw_cloudflare_dns WHERE connection_id::text=$1 AND zone_id=$2 AND NOT record_id=ANY($3)`, conn, zone, ids); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
