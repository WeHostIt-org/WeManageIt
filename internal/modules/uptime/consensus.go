package uptime

// Consensus (docs/design/status-monitoring.md §7.3): a monitor checked
// from several vantage points is down only when its quorum of fresh
// answers says so. Stale or offline agents are no answer, never up or down.
//
// Agents never overrule Core on their own: when Core's check fails, the
// monitor stays down unless at least two agents say up and they are a
// majority of the answers (Core counted). One agent, compromised or simply
// wrong, cannot hide an outage.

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
	// Disputed names the agents that said up but were too few to overrule
	// Core's failed check.
	Disputed []string
}

// MinOverrule is how many agents must say up to overrule Core's failed
// check; they must also be a majority of the answers.
const MinOverrule = 2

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
//	down  quorum says up,      up, Core's path failing (uptime_path)
//	      ≥ 2 agents up and
//	      a majority of answers
//	down  quorum says up, but  down, disputed by those agents
//	      fewer agents agree
//	down  quorum says down     down, verified by the agreeing points
//	down  no answers           down, not verified
//	—     (degraded) down      down, verified by agents
//	—     (degraded) up        up only as above, else unknown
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
	upAgents := []string{}
	for _, p := range agents {
		if p.Up {
			upAgents = append(upAgents, p.Name)
		}
	}
	switch {
	case quorumDown(points, quorum):
		v.Status = Down
	case core != nil && (len(upAgents) < MinOverrule || len(upAgents)*2 <= len(points)):
		// Core's check failed and too few agents say otherwise.
		if degraded {
			return Verdict{Status: Unknown}
		}
		v.Status, v.Disputed = Down, upAgents
	default:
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
