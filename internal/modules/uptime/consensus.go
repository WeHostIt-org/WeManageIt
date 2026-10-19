package uptime

// Consensus (docs/design/status-monitoring.md §7.3): a monitor checked
// from several vantage points is down only when its quorum of fresh
// answers says so. Stale or offline agents are no answer, never up or down.

// Unknown is a verdict with no answer to decide on.
const Unknown = -1

// Point is one vantage point's fresh answer.
type Point struct {
	Name string
	Up   bool
}

// Verdict is what the vantage points decided.
type Verdict struct {
	// Status is Up, Down or Unknown.
	Status int
	// Path is set when Core's own check failed but the quorum says up:
	// Core's path to the service is failing (an uptime_path warning).
	Path bool
	// Verified is set when agents answered; Agree names the vantage points
	// that agree with the verdict, Of how many answered.
	Verified bool
	Agree    []string
	Of       int
}

// Quorums.
const (
	QuorumAll      = "all"
	QuorumMajority = "majority"
	QuorumAny      = "any"
)

// quorumDown says whether the failing points are enough for down: all of
// them, more than half, or any one.
func quorumDown(points []Point, quorum string) bool {
	fails := 0
	for _, p := range points {
		if !p.Up {
			fails++
		}
	}
	switch quorum {
	case QuorumAny:
		return fails >= 1
	case QuorumMajority:
		return fails*2 > len(points)
	}
	return len(points) > 0 && fails == len(points)
}

// Decide applies the consensus table. core is Core's own check, or nil
// when Core does not check the monitor (agents only); agents are the fresh
// answers. degraded is Core's network degraded mode, in which Core's own
// failures do not count.
//
//	Core  agents (fresh)       result
//	up    any                  up
//	down  quorum says up       up, Core's path failing (uptime_path)
//	down  quorum says down     down, verified by the agreeing points
//	down  no answers           down, not verified
//	—     (degraded) down      down, verified by agents
//	—     (degraded) none      unknown
//	none  (agents only) none   unknown
func Decide(core *Point, agents []Point, quorum string, degraded bool) Verdict {
	if core != nil && core.Up {
		return Verdict{Status: Up}
	}
	if len(agents) == 0 {
		if core == nil || degraded {
			return Verdict{Status: Unknown}
		}
		return Verdict{Status: Down}
	}
	points := agents
	if core != nil && !degraded {
		points = append([]Point{*core}, agents...)
	}
	v := Verdict{Verified: true, Of: len(points)}
	if quorumDown(points, quorum) {
		v.Status = Down
	} else {
		v.Status = Up
		v.Path = core != nil && !degraded
	}
	for _, p := range points {
		if p.Up == (v.Status == Up) {
			v.Agree = append(v.Agree, p.Name)
		}
	}
	return v
}
