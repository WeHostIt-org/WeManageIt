package work

// Customer context (plugin API 24, WMI-1873): a billing or support plugin
// tells agents what it knows about whoever raised a service desk request,
// and names the inventory assets a new request is about, which are linked
// to it. An administrator grants a plugin this in Work Settings (Plugins
// with Customer Context), and the project's plugin switch is on. The plugin
// gets the customer's name, address and organisation and the request's
// summary, never the description, comments or fields.

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/platform"
)

// maxCustomerAssets bounds the assets one plugin links to a new request.
const maxCustomerAssets = 10

// customerContextTime bounds naming a new request's assets.
const customerContextTime = 30 * time.Second

var identifierPattern = regexp.MustCompile(`^[a-z][a-z0-9-]{0,39}:[^\s]{1,300}$`)

// CustomerView is what a plugin tells an agent about a request's customer.
type CustomerView struct {
	Blocks json.RawMessage `json:"blocks"`
}

// customerIdentity is who raised a request. Address is empty unless
// somebody else vouches for it: a person may type any address into their
// own account, and a plugin would answer it with another customer's
// services.
type customerIdentity struct {
	name, address, org string
	// unconfirmed says the account has an address only its owner typed.
	unconfirmed bool
}

func (m *Module) customerIdentity(ctx context.Context, issueID, userID string) (customerIdentity, error) {
	var c customerIdentity
	err := m.DB.QueryRow(ctx, `SELECT COALESCE(NULLIF(to_jsonb(u)->>'display_name',''),u.username),COALESCE(to_jsonb(u)->>'email',''),
 COALESCE(to_jsonb(u)->>'email','')<>'' AND lower(COALESCE(to_jsonb(u)->>'email',''))=lower(COALESCE(to_jsonb(u)->>'email_self','')),
 COALESCE((SELECT o.name FROM work_issues i JOIN work_orgs o ON o.id=i.org_id AND o.tenant_id=i.tenant_id WHERE i.tenant_id=$1 AND i.id::text=$3),'')
 FROM users u WHERE u.id::text=$2`, tenantOf(ctx), userID, issueID).Scan(&c.name, &c.address, &c.unconfirmed, &c.org)
	if c.unconfirmed {
		c.address = ""
	}
	return c, err
}

func (c customerIdentity) args(p projectRow, key, summary string) map[string]any {
	return map[string]any{"customer": map[string]any{"email": c.address, "name": c.name, "organisation": c.org},
		"summary": summary, "issueKey": key, "projectKey": p.Key}
}

// customerPlugin draws what one plugin knows about a request's customer,
// for an agent who may edit the request.
func (m *Module) customerPlugin(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	v := m.viewer(r)
	x, p, can, err := m.issue(ctx, v, r.PathValue("issue"))
	if err != nil {
		fail(w, err, "Issue")
		return
	}
	if !can["edit"] {
		platform.Error(w, 403, "You may not edit this issue")
		return
	}
	var summary string
	var request bool
	if err := m.DB.QueryRow(ctx, `SELECT summary,request_type_id IS NOT NULL FROM work_issues WHERE tenant_id=$1 AND id::text=$2`, tenantOf(ctx), x.id).Scan(&summary, &request); err != nil {
		fail(w, err, "Issue")
		return
	}
	plugin := r.PathValue("plugin")
	if !request || m.PluginCall == nil || !slices.Contains(m.extensionsFor(ctx, p, "customerContext"), plugin) {
		fail(w, errExtensionOff, "Customer")
		return
	}
	c, err := m.customerIdentity(ctx, x.id, x.reporterID)
	if err != nil || c.address == "" {
		msg := "This account has no email address to look the customer up by"
		if c.unconfirmed {
			msg = "The customer set this address themselves, so it is not looked up. An administrator confirms it by saving it under Users"
		}
		platform.Error(w, 409, msg)
		return
	}
	if err := m.allow(ctx, v.UserID, "customer-plugin:"+plugin, pluginCallsPerMinute); err != nil {
		fail(w, err, "Customer")
		return
	}
	raw, err := m.PluginCall(ctx, r, plugin, "customer", "", c.args(p, x.key, summary))
	if err != nil {
		platform.Error(w, 409, Cut(err.Error(), 300))
		return
	}
	var out CustomerView
	if json.Unmarshal(raw, &out) != nil || len(out.Blocks) == 0 || out.Blocks[0] != '[' {
		out.Blocks = json.RawMessage(`[]`)
	}
	platform.JSON(w, 200, out)
}

// linkCustomerAssets asks every plugin granted customer context which
// inventory assets a new request is about, and links those. A plugin that
// fails leaves the request as it is.
func (m *Module) linkCustomerAssets(ctx context.Context, p projectRow, issueID, key, summary, reporterID string) {
	if m.PluginCall == nil || m.FindAssets == nil {
		return
	}
	plugins := m.extensionsFor(ctx, p, "customerContext")
	if len(plugins) == 0 {
		return
	}
	c, err := m.customerIdentity(ctx, issueID, reporterID)
	if err != nil || c.address == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, customerContextTime)
	defer cancel()
	for _, plugin := range plugins {
		raw, err := m.PluginCall(ctx, nil, plugin, "customer", "", c.args(p, key, summary))
		if err != nil {
			slog.Warn("a plugin named no assets for a request", "plugin", plugin, "issue", key, "error", err)
			continue
		}
		var res struct {
			Assets []string `json:"assets"`
		}
		_ = json.Unmarshal(raw, &res)
		idents := []string{}
		for _, a := range res.Assets {
			if identifierPattern.MatchString(a) && !slices.Contains(idents, a) && len(idents) < maxCustomerAssets {
				idents = append(idents, a)
			}
		}
		if len(idents) == 0 {
			continue
		}
		actor := Viewer{Name: "plugin:" + plugin}
		if err := pgx.BeginFunc(ctx, m.DB, func(tx pgx.Tx) error {
			for _, id := range m.FindAssets(ctx, idents) {
				tag, err := tx.Exec(ctx, `INSERT INTO work_refs(tenant_id,issue_id,kind,ref,title,url,created_by) VALUES($1,$2,'asset',$3,'','',$4) ON CONFLICT DO NOTHING`,
					tenantOf(ctx), issueID, id, actor.Name)
				if err != nil {
					return err
				}
				if tag.RowsAffected() == 0 {
					continue
				}
				if err := historyTx(ctx, tx, issueID, actor, "asset", "", id); err != nil {
					return err
				}
			}
			return nil
		}); err != nil {
			slog.Warn("a request's assets were not linked", "plugin", plugin, "issue", key, "error", err)
		}
	}
}

// customerPlugins are the plugins an agent may ask about a request's
// customer.
func (m *Module) customerPlugins(ctx context.Context, p projectRow, can Can) []string {
	if !can["edit"] || m.PluginCall == nil {
		return []string{}
	}
	return m.extensionsFor(ctx, p, "customerContext")
}
