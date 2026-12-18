package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
	"wemanageit/internal/secretscan"
)

// helperRead is what a helper read for a person.
type helperRead struct {
	parts   []helpPart
	sources []HelpSource
	skipped []string
	// logs is where the logs it read live, decided again when it is sent.
	logs logTarget
}

// helperParts reads what a helper needs as the person: the page's text
// (masked for secrets), each source through the person's own access
// (decided first where the source names a page and capability), logs as
// every log read for AI, and Knowledge passages they may open (none from
// restricted spaces for a cloud model). The help preview and evaluations
// share it.
func (m *Module) helperParts(ctx context.Context, u platform.User, h helperDef, node string, hin helperInput, local bool) (helperRead, error) {
	var out helperRead
	out.sources = []HelpSource{}
	if hin.Text != "" {
		out.parts = append(out.parts, helpPart{ID: "page", Title: orName(h.TextTitle, "From the page"), Text: secretscan.Mask(hin.Text, true)})
		out.sources = append(out.sources, HelpSource{Title: orName(h.TextTitle, "From the page"), Ref: "page " + node})
	}
	principal := platform.AIPrincipal{Kind: "assistant", ID: "helper", UserID: u.ID, Client: assistantClient, Tier: "read"}
	for _, s := range h.Sources(hin) {
		if m.AssistantRead == nil {
			return out, statusError{501, "Helpers cannot read in this edition"}
		}
		// Every source is decided at its own page with the capability that
		// reads it; a source whose page is not known is not read.
		snode, scap := s.node, s.capability
		if snode == "" {
			var known bool
			if snode, scap, known = sourcePlace(s.path); !known {
				out.skipped = append(out.skipped, s.title)
				continue
			}
		}
		if d := m.Decide(ctx, Question{UserID: u.ID, Node: snode, Capability: scap}); !d.Allowed {
			if s.required {
				return out, statusError{403, s.title + ": " + d.Reason}
			}
			out.skipped = append(out.skipped, s.title)
			continue
		}
		text, err := m.AssistantRead(ctx, u.ID, principal, s.method, s.path, s.body)
		if err != nil {
			if s.required {
				return out, statusError{403, "Could not read " + strings.ToLower(s.title[:1]) + s.title[1:] + " as you: " + clip(err.Error(), 200)}
			}
			out.skipped = append(out.skipped, s.title)
			continue
		}
		// Restricted Docs spaces never go to a cloud model, wherever their
		// pages appear (search results, Docs search).
		if !local && (strings.HasPrefix(s.path, "/api/search") || strings.HasPrefix(s.path, "/api/docs")) {
			kept, ok := dropRestricted(text, m.restrictedPages(ctx))
			if !ok {
				if s.required {
					return out, statusError{403, s.title + " names restricted Docs pages, which never go to a cloud model"}
				}
				out.skipped = append(out.skipped, s.title)
				continue
			}
			text = kept
		}
		text = secretscan.Mask(text, true)
		out.parts = append(out.parts, helpPart{ID: s.id, Title: s.title, Text: text})
		out.sources = append(out.sources, HelpSource{Title: s.title, Ref: s.method + " " + s.path})
	}
	if h.Logs != nil {
		if l := h.Logs(hin); l != nil {
			if text, title, target, ok := m.helperLogs(ctx, u, l); ok {
				out.parts = append(out.parts, helpPart{ID: "logs", Title: "Error logs", Text: text})
				out.sources = append(out.sources, HelpSource{Title: title, Ref: "logs " + target.Kind})
				out.logs = target
			} else {
				out.skipped = append(out.skipped, "Error logs")
			}
		}
	}
	if h.UsesKnowledge {
		q := hin.Query
		if q == "" && hin.Item != nil {
			q = hin.Item.Name
		}
		if q != "" {
			hits, _ := m.knowledgeSearch(ctx, u, q, maxKnowledgePassages, !local)
			if len(hits) > 0 {
				var b strings.Builder
				for _, k := range hits {
					fmt.Fprintf(&b, "[%s] %s\n%s\n\n", k.Ref, k.Title, k.Text)
					out.sources = append(out.sources, HelpSource{Title: k.Title, Ref: "knowledge " + k.Ref})
				}
				out.parts = append(out.parts, helpPart{ID: "knowledge", Title: "From the Knowledge store", Text: strings.TrimSpace(b.String())})
			}
		}
	}
	if len(out.parts) == 0 {
		return out, statusError{404, "Nothing you may read was found for this helper"}
	}
	slices.Sort(out.skipped)
	return out, nil
}

// helperLogs reads a helper's logs when the policy and rules allow it,
// with the same bounds, count and audit as Error Help. It answers false,
// reading nothing, when they do not.
func (m *Module) helperLogs(ctx context.Context, u platform.User, l *HelpLogs) (string, string, logTarget, bool) {
	p, err := m.policy(ctx, nil)
	if err != nil || !p.ContainerLogs || checkLogs(l) != nil {
		return "", "", logTarget{}, false
	}
	target, err := m.resolveLogs(ctx, u, l)
	if err != nil {
		return "", "", logTarget{}, false
	}
	if err := m.helpAllowed(ctx, u.ID, "logs", logNode(target.Kind), nil, target); err != nil {
		return "", "", logTarget{}, false
	}
	text, title, err := m.readLogsForAI(ctx, u, p, l, target)
	if err != nil {
		return "", "", logTarget{}, false
	}
	return text, title, target, true
}

// canonicalItems are the item kinds read first, so a rule decides on the
// item's one true ID whatever spelling a request used (INC-7, inc-7, the
// incident's UUID or 7 are one incident, keyed by its number like its
// page). path reads it as the person; field is its canonical ID.
var canonicalItems = map[string]struct{ path, field string }{
	"incident":  {"/api/incidents/", "number"},
	"approval":  {"/api/approvals/", "id"},
	"action":    {"/api/actions/", "id"},
	"execution": {"/api/jobs/", "id"},
	"runbook":   {"/api/runbooks/", "id"},
	"flow":      {"/api/flows/", "id"},
}

// canonicalItem reads an item as the person and answers it keyed by its
// canonical ID, or an error when it cannot be read. Kinds not listed are
// answered as they are.
func (m *Module) canonicalItem(ctx context.Context, u platform.User, item *PageItem) (*PageItem, error) {
	if item == nil {
		return nil, nil
	}
	c, ok := canonicalItems[item.Kind]
	if !ok {
		return item, nil
	}
	if m.AssistantRead == nil {
		return nil, statusError{501, "Helpers cannot read in this edition"}
	}
	principal := platform.AIPrincipal{Kind: "assistant", ID: "helper", UserID: u.ID, Client: assistantClient, Tier: "read"}
	text, err := m.AssistantRead(ctx, u.ID, principal, "GET", c.path+esc(item.ID), nil)
	if err != nil {
		return nil, statusError{403, "Could not read the " + item.Kind + " as you"}
	}
	var v map[string]any
	if json.Unmarshal([]byte(text), &v) != nil {
		return nil, statusError{502, "Could not read the " + item.Kind}
	}
	var id string
	switch x := v[c.field].(type) {
	case string:
		id = x
	case float64:
		id = strconv.FormatInt(int64(x), 10)
	}
	if id == "" || !helperItemRef.MatchString(id) {
		return nil, statusError{502, "Could not read the " + item.Kind + "'s ID"}
	}
	return &PageItem{Kind: item.Kind, ID: id, Name: item.Name}, nil
}
