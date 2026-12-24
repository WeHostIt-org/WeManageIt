package uptime

// Service levels on public status pages. A page names the SLOs it shows,
// and an SLO is shown only while its own owner marks it as public; the
// page and its badge then tell its name, target and result, nothing more.

import (
	"context"
	"net/http"
	"slices"
	"strconv"
)

// PublicSLO is what a status page may tell about an SLO.
type PublicSLO struct {
	Name   string
	Window string
	Target float64
	// Achieved is nil before there is anything to measure.
	Achieved *float64
}

type sloView struct {
	Name, Achieved, Target, Window string
	// State is met, missed or unknown; Chip is the chip's colour state.
	State, Chip, Words string
}

// sloPercent writes a ratio with the digits a service level needs, never
// rounded up to 100%.
func sloPercent(v float64) string {
	s := strconv.FormatFloat(float64(int64(v*1e6+1e-4))/1e4, 'f', -1, 64)
	return s + "%"
}

func sloViews(list []PublicSLO) []sloView {
	out := make([]sloView, 0, len(list))
	for _, s := range list {
		v := sloView{Name: s.Name, Window: s.Window, Target: strconv.FormatFloat(s.Target*100, 'g', 7, 64) + "%", Achieved: "No data yet", State: "unknown", Chip: "unknown", Words: "Unknown"}
		if s.Achieved != nil {
			v.Achieved, v.State, v.Chip, v.Words = sloPercent(*s.Achieved), "met", "up", "Met"
			if *s.Achieved < s.Target {
				v.State, v.Chip, v.Words = "missed", "down", "Missed"
			}
		}
		out = append(out, v)
	}
	return out
}

// pageSLOs reads the SLOs a page shows, in the page's order.
func (m *Module) pageSLOs(ctx context.Context, p Page) []PublicSLO {
	if m.SLOs == nil || len(p.Options.SLOs) == 0 {
		return nil
	}
	found := m.SLOs(ctx, p.Options.SLOs)
	out := []PublicSLO{}
	for _, id := range p.Options.SLOs {
		if s, ok := found[id]; ok {
			out = append(out, s)
		}
	}
	return out
}

// pageShowsSLO reports whether page id already names an SLO, so that a
// page can still be saved after one stopped being public.
func (m *Module) pageShowsSLO(ctx context.Context, id, slo string) bool {
	if !uuidPattern.MatchString(id) {
		return false
	}
	p, err := m.loadPage(ctx, "id=$1", id)
	return err == nil && slices.Contains(p.Options.SLOs, slo)
}

// sloBadge draws an SLO of a published page as a badge.
func (m *Module) sloBadge(w http.ResponseWriter, r *http.Request) {
	h := publicHeaders("image/svg+xml; charset=utf-8", 60)
	h["Access-Control-Allow-Origin"] = "*"
	h["Cross-Origin-Resource-Policy"] = "cross-origin"
	h["Content-Security-Policy"] = "default-src 'none'; style-src 'unsafe-inline'; sandbox"
	id := r.PathValue("id")
	b := Badge{Style: "flat", Message: "N/A", Color: badgeNA}
	if style := r.URL.Query().Get("style"); slices.Contains([]string{"flat-square", "plastic", "for-the-badge", "social"}, style) {
		b.Style = style
	}
	var shown bool
	if uuidPattern.MatchString(id) && m.SLOs != nil {
		_ = m.DB.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM uptime_pages WHERE published AND options->'slos' ? $1)`, id).Scan(&shown)
	}
	if shown {
		if s, ok := m.SLOs(r.Context(), []string{id})[id]; ok {
			v := sloViews([]PublicSLO{s})[0]
			b.Label, b.Message = s.Name, v.Achieved
			switch v.State {
			case "met":
				b.Color = badgeUp
			case "missed":
				b.Color = badgeDown
			}
		}
	}
	write(w, r, 200, h, []byte(RenderBadge(b)))
}
