package secanalytics

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"sort"
	"time"

	"wemanageit/internal/modules/firewall"
	"wemanageit/internal/platform"
)

// VulnCounts are a Server's open vulnerability findings, as the
// Vulnerabilities dashboard counts them.
type VulnCounts struct {
	Open         int        `json:"open"`
	P1           int        `json:"p1"`
	P2           int        `json:"p2"`
	KEV          int        `json:"kev"`
	Overdue      int        `json:"overdue"`
	FixAvailable int        `json:"fixAvailable"`
	ScannedAt    *time.Time `json:"scannedAt"`
}

// ServerRisk is one Server on the Assessments page's Risk tab: its
// configuration (from configuration assessment), its vulnerabilities (from
// Vulnerabilities, within that module's access policy) and its exposure
// (from the Firewall's Exposure tab), with a rank that puts what matters
// first.
type ServerRisk struct {
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	// Rank is 0 to 100; Level is act-now (60 or more), soon (30 to 59),
	// watch, or unknown when nothing about the Server was assessed or
	// scanned.
	Rank    int      `json:"rank"`
	Level   string   `json:"level"`
	Reasons []string `json:"reasons"`
	// Config is nil when configuration assessment is off for the Server or
	// has not run.
	Config *Tally `json:"config"`
	// Vulns is nil when the reader may not see the Server's vulnerability
	// data, or it was never scanned.
	Vulns    *VulnCounts    `json:"vulns"`
	Exposure ExposureCounts `json:"exposure"`
}

// ExposureCounts are a Server's exposure findings that still need someone
// (the firewall's Exposure tab).
type ExposureCounts = firewall.ExposureCounts

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// rankServer works out a Server's rank, level and the reasons for them
// (docs/ASSESSMENTS.md, Risk). Vulnerabilities give up to 90 points (25 for
// any known exploited finding, 10 per P1 up to 40, 3 per P2 up to 15, 2 per
// overdue finding up to 10), configuration up to 30 (10 per critical and 5
// per high failing check); an open high exposure finding multiplies the sum
// by 1.5, any other open exposure finding by 1.25. The rank is at most 100.
func rankServer(r *ServerRisk) {
	r.Reasons = []string{}
	points := 0.0
	if v := r.Vulns; v != nil {
		if v.KEV > 0 {
			points += 25
			r.Reasons = append(r.Reasons, plural(v.KEV, "known exploited vulnerability", "known exploited vulnerabilities"))
		}
		points += math.Min(40, float64(10*v.P1)) + math.Min(15, float64(3*v.P2)) + math.Min(10, float64(2*v.Overdue))
		if v.P1 > 0 {
			r.Reasons = append(r.Reasons, plural(v.P1, "P1 vulnerability", "P1 vulnerabilities"))
		}
		if v.P2 > 0 {
			r.Reasons = append(r.Reasons, plural(v.P2, "P2 vulnerability", "P2 vulnerabilities"))
		}
		if v.Overdue > 0 {
			r.Reasons = append(r.Reasons, plural(v.Overdue, "overdue vulnerability", "overdue vulnerabilities"))
		}
	}
	if c := r.Config; c != nil {
		points += math.Min(30, float64(10*c.FailedCritical+5*c.FailedHigh))
		if c.FailedCritical > 0 {
			r.Reasons = append(r.Reasons, plural(c.FailedCritical, "critical configuration check failing", "critical configuration checks failing"))
		}
		if c.FailedHigh > 0 {
			r.Reasons = append(r.Reasons, plural(c.FailedHigh, "high configuration check failing", "high configuration checks failing"))
		}
	}
	switch {
	case r.Exposure.High > 0:
		points *= 1.5
		r.Reasons = append(r.Reasons, plural(r.Exposure.High, "high exposure finding", "high exposure findings"))
	case r.Exposure.Open > 0:
		points *= 1.25
		r.Reasons = append(r.Reasons, plural(r.Exposure.Open, "exposure finding", "exposure findings"))
	}
	r.Rank = int(math.Min(100, math.Round(points)))
	switch {
	case r.Config == nil && r.Vulns == nil:
		r.Level = "unknown"
	case r.Rank >= 60:
		r.Level = "act-now"
	case r.Rank >= 30:
		r.Level = "soon"
	default:
		r.Level = "watch"
	}
}

// assessRisk lists the Servers the reader may read, most at risk first.
func (m *Module) assessRisk(w http.ResponseWriter, r *http.Request) {
	ctx, u := r.Context(), platform.CurrentUser(r)
	sc, err := m.scopeOf(ctx, u)
	if err != nil {
		platform.Error(w, 500, "Could not read the risk by Server")
		return
	}
	out, err := m.serverRisk(ctx, u, sc.Envs)
	if err != nil {
		platform.Error(w, 500, "Could not read the risk by Server")
		return
	}
	platform.JSON(w, 200, out)
}

func (m *Module) serverRisk(ctx context.Context, u platform.User, envs []string) ([]ServerRisk, error) {
	servers, err := m.assessServers(ctx, envs)
	if err != nil {
		return nil, err
	}
	var vulns map[string]VulnCounts
	if m.VulnCounts != nil {
		if vulns, err = m.VulnCounts(ctx, u, envs); err != nil {
			return nil, err
		}
	}
	var exposure map[string]ExposureCounts
	if m.Firewall != nil {
		if exposure, err = m.Firewall.ExposureCounts(ctx, envs); err != nil {
			return nil, err
		}
	}
	out := make([]ServerRisk, 0, len(servers))
	for _, s := range servers {
		r := ServerRisk{EnvironmentID: s.EnvironmentID, Name: s.Name, Exposure: exposure[s.EnvironmentID]}
		if s.Enabled && s.Passed+s.Failed+s.Waived > 0 {
			t := s.Tally
			r.Config = &t
		}
		if v, ok := vulns[s.EnvironmentID]; ok && v.ScannedAt != nil {
			r.Vulns = &v
		}
		rankServer(&r)
		out = append(out, r)
	}
	sort.SliceStable(out, func(i, j int) bool {
		if (out[i].Level == "unknown") != (out[j].Level == "unknown") {
			return out[j].Level == "unknown"
		}
		return out[i].Rank > out[j].Rank
	})
	return out, nil
}
