package incidents

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"

	"wemanageit/internal/modules/approvals"
	"wemanageit/internal/platform"
)

// registerPhases adds the routes of the later phases: on-call, paging,
// inbound events, assets, reviews and responder hooks.
func (m *Module) registerPhases(private, public *http.ServeMux) {
	m.registerOnCall(private, public)
	m.registerPolicies(private)
	m.registerContacts(private)
	m.registerProviders(private)
	m.registerPages(private)
	m.registerLinks(public)
	m.registerInbound(private, public)
	m.registerAssets(private)
	m.registerReviews(private)
	m.registerProposals(private)
}

// Hooks the server wires for the responder API and the inventory.
type hooks struct {
	// OpenApproval and CloseApproval are the approvals module's.
	OpenApproval  func(ctx context.Context, q approvals.Request) (approvals.Approval, error)
	CloseApproval func(ctx context.Context, kind, run string)
	// PrepareRun starts an Action or Flow as a person, in a transaction.
	PrepareRun func(ctx context.Context, kind, id string, args map[string]any) (Starter, error)
	// CanRun reports whether a person may run an Action or Flow.
	CanRun func(ctx context.Context, u platform.User, kind, id string) bool
	// AssetsByID reads inventory assets by ID.
	AssetsByID func(ctx context.Context, ids []string) (map[string]Asset, error)
}

// RelatedQuery asks other modules for timeline entries about an
// incident's resources within a window.
type RelatedQuery struct {
	Resources []Resource
	From, To  time.Time
	Sources   []string
}

// TimelineItem is one merged timeline entry.
type TimelineItem struct {
	At      time.Time      `json:"at"`
	Source  string         `json:"source"`
	Kind    string         `json:"kind"`
	Title   string         `json:"title"`
	Actor   string         `json:"actor,omitempty"`
	Outcome string         `json:"outcome,omitempty"`
	Link    string         `json:"link,omitempty"`
	Event   *Event         `json:"event,omitempty"`
	Data    map[string]any `json:"data,omitempty"`
}

// Runbook is a link or runnable item shown on incidents of an asset.
type Runbook struct {
	ID         string   `json:"id"`
	AssetID    string   `json:"assetId"`
	Position   int      `json:"position"`
	Title      string   `json:"title"`
	Kind       string   `json:"kind"`
	URL        string   `json:"url"`
	RefID      string   `json:"refId"`
	AlertTypes []string `json:"alertTypes"`
}

var _ pgx.Tx
