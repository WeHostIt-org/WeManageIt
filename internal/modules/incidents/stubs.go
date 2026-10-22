package incidents

import (
	"context"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
)

// Phase hooks not built yet; each later phase replaces its part of this
// file.

func (m *Module) details(r *http.Request, i *Incident) {}

func (m *Module) registerPhases(private, public *http.ServeMux) {
	m.registerOnCall(private, public)
}

func (m *Module) whoNow(ctx context.Context, policy string) ([]OnCallStep, error) {
	return []OnCallStep{}, nil
}

// ActionItem is a follow-up from a review.
type ActionItem struct {
	ID string `json:"id"`
}

func (m *Module) actionItemsFor(ctx context.Context, r *http.Request, userID string) []ActionItem {
	return []ActionItem{}
}

func (m *Module) background(ctx context.Context) {}

func (m *Module) pagePerson(ctx context.Context, tx pgx.Tx, id, userID, event string, step, round int) error {
	return nil
}

func (m *Module) cancelPages(ctx context.Context, tx pgx.Tx, id string) error { return nil }

func (m *Module) channelPosts(ctx context.Context, tx pgx.Tx, id, event string) error { return nil }

func (m *Module) openReview(ctx context.Context, tx pgx.Tx, id string) error { return nil }

func (m *Module) executionSignal(ctx context.Context, tx pgx.Tx, ref string) (Signal, error) {
	return Signal{}, nil
}

func (m *Module) findingSignal(ctx context.Context, tx pgx.Tx, ref string) (Signal, error) {
	return Signal{}, nil
}

func (m *Module) handleInbound(ctx context.Context, tx pgx.Tx, ref string) error { return nil }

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
