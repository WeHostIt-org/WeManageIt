package rightsizing

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

const (
	mib = 1 << 20
	gib = 1 << 30
)

// Usage is how much of something was used over the window.
type Usage struct {
	P50  float64 `json:"p50"`
	P95  float64 `json:"p95"`
	P99  float64 `json:"p99"`
	Peak float64 `json:"peak"`
}

// usageOf reads the percentiles of samples (the nearest rank).
func usageOf(values []float64) Usage {
	if len(values) == 0 {
		return Usage{}
	}
	s := slices.Clone(values)
	slices.Sort(s)
	at := func(q float64) float64 { return s[max(0, int(math.Ceil(q*float64(len(s))))-1)] }
	return Usage{P50: at(.5), P95: at(.95), P99: at(.99), Peak: s[len(s)-1]}
}

// Limit is a container's CPU (in cores) or memory (in bytes).
type Limit struct {
	Usage Usage `json:"usage"`
	// Limit is what the container may use now: 0 is no limit, and null not
	// known, because the Server's agent does not report it yet.
	Limit       *float64 `json:"limit"`
	Recommended float64  `json:"recommended"`
	// Change is lower, raise, set (there is no limit), keep, or unknown.
	Change string `json:"change"`
}

// change compares a limit with the recommended one. A limit a little above
// it stays: replacing a container for that is not worth it.
func (l *Limit) change() {
	switch {
	case l.Limit == nil:
		l.Change = "unknown"
	case *l.Limit == 0:
		l.Change = "set"
	case l.Recommended > *l.Limit:
		l.Change = "raise"
	case l.Recommended < *l.Limit*.8:
		l.Change = "lower"
	default:
		l.Change = "keep"
	}
}

// Evidence is what a recommendation is based on.
type Evidence struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
	// Coverage is the percentage of the window that has readings.
	Coverage   float64 `json:"coverage"`
	Confidence string  `json:"confidence"` // high, medium, low
}

func evidence(from, to time.Time, got, want int) Evidence {
	e := Evidence{From: from, To: to, Confidence: "low"}
	if want > 0 {
		e.Coverage = math.Round(math.Min(1, float64(got)/float64(want))*1000) / 10
	}
	switch {
	case e.Coverage >= 90:
		e.Confidence = "high"
	case e.Coverage >= 50:
		e.Confidence = "medium"
	}
	return e
}

// Container is a container's recommendation.
type Container struct {
	ServerID string `json:"serverId"`
	Server   string `json:"server"`
	Name     string `json:"name"`
	Stack    string `json:"stack"`
	StackID  string `json:"stackId"`
	Service  string `json:"service"`
	CPU      Limit  `json:"cpu"`
	Memory   Limit  `json:"memory"`
	// Throttled is the percentage of the time slices in which the CPU limit
	// held the container back; OutOfMemory and Restarts are counts over the
	// window. Null is not reported.
	Throttled   *float64 `json:"throttledPercent"`
	OutOfMemory *float64 `json:"outOfMemory"`
	Restarts    *float64 `json:"restarts"`
	Evidence    Evidence `json:"evidence"`
	// Verdict is raise, lower, set, keep, unknown, or wait while there are
	// too few readings.
	Verdict string   `json:"verdict"`
	Reasons []string `json:"reasons"`
	// CanApply is whether the person may ask for it here; Request is the
	// request that is open.
	CanApply bool   `json:"canApply"`
	Request  string `json:"request"`
}

func roundUp(v, step float64) float64 { return math.Ceil(v/step-1e-9) * step }

func counted(n float64, one string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%.0f %ss", n, one)
}

// recommend fills in what a container's use asks for.
func (c *Container) recommend(s Settings) {
	c.CPU.Recommended = math.Max(s.MinCPU, c.CPU.Usage.P99*(1+float64(s.CPUHeadroom)/100))
	// Memory over the limit stops a container, so the peak has to fit too.
	c.Memory.Recommended = math.Max(float64(s.MinMemoryMiB)*mib, math.Max(c.Memory.Usage.P99*(1+float64(s.MemoryHeadroom)/100), c.Memory.Usage.Peak*1.05))
	c.Reasons = []string{}
	say := func(f string, a ...any) { c.Reasons = append(c.Reasons, fmt.Sprintf(f, a...)) }
	if t := c.Throttled; t != nil && *t >= 5 {
		say("The CPU limit held it back %.0f%% of the time.", *t)
		// Held back, it could not show how much it needs.
		if l := c.CPU.Limit; l != nil && *l > 0 {
			c.CPU.Recommended = math.Max(c.CPU.Recommended, *l*1.25)
		}
	}
	if n := c.OutOfMemory; n != nil && *n >= .5 {
		say("It ran out of memory %s.", strings.Replace(counted(math.Round(*n), "time"), "1 time", "once", 1))
		if l := c.Memory.Limit; l != nil && *l > 0 {
			c.Memory.Recommended = math.Max(c.Memory.Recommended, *l*1.5)
		}
	}
	if n := c.Restarts; n != nil && *n >= .5 {
		say("The engine restarted it %s.", strings.Replace(counted(math.Round(*n), "time"), "1 time", "once", 1))
	}
	c.CPU.Recommended = math.Round(roundUp(c.CPU.Recommended, .05)*100) / 100
	c.Memory.Recommended = roundUp(c.Memory.Recommended, 16*mib)
	c.CPU.change()
	c.Memory.change()
	has := func(change string) bool { return c.CPU.Change == change || c.Memory.Change == change }
	switch {
	case c.Evidence.Coverage < float64(s.MinCoverage):
		c.Verdict = "wait"
	case has("raise"):
		c.Verdict = "raise"
	case has("lower"):
		c.Verdict = "lower"
	case has("set"):
		c.Verdict = "set"
	case has("unknown"):
		c.Verdict = "unknown"
	default:
		c.Verdict = "keep"
	}
	switch c.Verdict {
	case "wait":
		say("There are readings for %.0f%% of the window; %d%% are needed.", c.Evidence.Coverage, s.MinCoverage)
	case "unknown":
		say("The Server's agent does not report limits yet. Update it to compare.")
	case "set":
		say("Without a limit it can take what other containers on the Server need.")
	case "lower":
		say("Its limits are well above what it used.")
	}
}

// actionable reports whether there is something to apply.
func (c *Container) actionable() bool {
	return c.Verdict == "raise" || c.Verdict == "lower" || c.Verdict == "set"
}

// target is what applying the recommendation sets: a value that stays keeps
// the limit there is.
func (l Limit) target() float64 {
	if l.Change == "keep" && l.Limit != nil {
		return *l.Limit
	}
	return l.Recommended
}

// Stack adds up a Stack's containers on a Server.
type Stack struct {
	ServerID   string `json:"serverId"`
	Server     string `json:"server"`
	Name       string `json:"name"`
	StackID    string `json:"stackId"`
	Containers int    `json:"containers"`
	// Changes is how many of them have a recommendation, and Unlimited how
	// many run without one of the two limits.
	Changes   int `json:"changes"`
	Unlimited int `json:"unlimited"`
	// The limits there are and the recommended ones, added up.
	CPU               float64 `json:"cpu"`
	Memory            float64 `json:"memory"`
	RecommendedCPU    float64 `json:"recommendedCpu"`
	RecommendedMemory float64 `json:"recommendedMemory"`
	Confidence        string  `json:"confidence"`
}

var ranks = map[string]int{"low": 0, "medium": 1, "high": 2}

func stacksOf(cs []Container) []Stack {
	out := []Stack{}
	at := map[string]int{}
	for _, c := range cs {
		if c.Stack == "" {
			continue
		}
		key := c.ServerID + "/" + c.Stack
		i, ok := at[key]
		if !ok {
			i = len(out)
			at[key] = i
			out = append(out, Stack{ServerID: c.ServerID, Server: c.Server, Name: c.Stack, StackID: c.StackID, Confidence: "high"})
		}
		s := &out[i]
		s.Containers++
		if c.actionable() {
			s.Changes++
		}
		free := false
		if l := c.CPU.Limit; l != nil {
			s.CPU += *l
			free = *l == 0
		}
		if l := c.Memory.Limit; l != nil {
			s.Memory += *l
			free = free || *l == 0
		}
		if free {
			s.Unlimited++
		}
		s.RecommendedCPU += c.CPU.target()
		s.RecommendedMemory += c.Memory.target()
		if ranks[c.Evidence.Confidence] < ranks[s.Confidence] {
			s.Confidence = c.Evidence.Confidence
		}
	}
	for i := range out {
		out[i].CPU, out[i].RecommendedCPU = math.Round(out[i].CPU*100)/100, math.Round(out[i].RecommendedCPU*100)/100
	}
	return out
}

// Money is an amount in the Cost view's currency.
type Money struct {
	Amount   string `json:"amount"`
	Currency string `json:"currency"`
}

// Combine is a Server that has room for another one's work.
type Combine struct {
	ServerID string `json:"serverId"`
	Server   string `json:"server"`
	// What the Server would use afterwards, at the 95th percentile.
	CPUPercent    float64 `json:"cpuPercent"`
	MemoryPercent float64 `json:"memoryPercent"`
}

// Server is a Server's recommendation.
type Server struct {
	ServerID string `json:"serverId"`
	Server   string `json:"server"`
	// Machine is the processor architecture.
	Machine           string   `json:"machine"`
	Cores             float64  `json:"cores"`
	Memory            float64  `json:"memory"`
	CPUUsage          Usage    `json:"cpuUsage"`
	MemoryUsage       Usage    `json:"memoryUsage"`
	RecommendedCores  float64  `json:"recommendedCores"`
	RecommendedMemory float64  `json:"recommendedMemory"`
	Evidence          Evidence `json:"evidence"`
	// Verdict is smaller, larger, keep, or wait.
	Verdict string   `json:"verdict"`
	Combine *Combine `json:"combine"`
	// The Server's cost this month and what the recommended size, or moving
	// its work, is expected to save a month. Null without the View Costs
	// right or without a known cost.
	Cost          *Money `json:"cost"`
	Saving        *Money `json:"saving"`
	CombineSaving *Money `json:"combineSaving"`
}

// sizes are the memory sizes, in GiB, that servers are sold in.
var sizes = []float64{.5, 1, 2, 4, 6, 8, 12, 16, 24, 32, 48, 64, 96, 128, 192, 256, 384, 512, 768, 1024, 1536, 2048}

func sizeFor(bytes float64) float64 {
	for _, g := range sizes {
		if bytes <= g*gib {
			return g * gib
		}
	}
	return roundUp(bytes, 512*gib)
}

func (s *Server) recommend(set Settings) {
	s.RecommendedCores = math.Max(1, math.Ceil(s.CPUUsage.P95/(float64(set.ServerCPU)/100)-1e-9))
	s.RecommendedMemory = sizeFor(s.MemoryUsage.P95 / (float64(set.ServerMemory) / 100))
	// The kernel keeps a little of the memory a server is sold with.
	nominal := sizeFor(s.Memory)
	switch {
	case s.Evidence.Coverage < float64(set.MinCoverage):
		s.Verdict = "wait"
	case s.RecommendedCores > s.Cores || s.RecommendedMemory > nominal:
		s.Verdict = "larger"
		s.RecommendedCores, s.RecommendedMemory = math.Max(s.RecommendedCores, s.Cores), math.Max(s.RecommendedMemory, nominal)
	case s.RecommendedCores <= s.Cores/2 || s.RecommendedMemory <= nominal/2:
		s.Verdict = "smaller"
	default:
		s.Verdict = "keep"
	}
}

// savingShare is the part of the cost the recommended size saves, as if the
// price followed the larger of the two sizes.
func (s Server) savingShare() float64 {
	if s.Verdict != "smaller" || s.Cores <= 0 || s.Memory <= 0 {
		return 0
	}
	return math.Max(0, 1-math.Max(s.RecommendedCores/s.Cores, s.RecommendedMemory/sizeFor(s.Memory)))
}

// combine looks for Servers whose work fits on another one: the least used
// first, onto the fullest that still stays under the target. One that takes
// work is not moved itself.
func combine(list []Server, set Settings) {
	type load struct{ cpu, memory float64 }
	loads, takes, moved := make([]load, len(list)), map[int]bool{}, map[int]bool{}
	order := []int{}
	for i, s := range list {
		loads[i] = load{s.CPUUsage.P95, s.MemoryUsage.P95}
		if s.Verdict == "smaller" || s.Verdict == "keep" {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int {
		switch d := loads[a].memory - loads[b].memory; {
		case d < 0:
			return -1
		case d > 0:
			return 1
		}
		return strings.Compare(list[a].Server, list[b].Server)
	})
	cpuMax, memoryMax := float64(set.ServerCPU)/100, float64(set.ServerMemory)/100
	for _, i := range order {
		if takes[i] {
			continue
		}
		best, fullest := -1, -1.0
		for _, j := range order {
			if j == i || moved[j] || list[j].Machine != list[i].Machine || list[j].Cores <= 0 || list[j].Memory <= 0 {
				continue
			}
			cpu, memory := (loads[i].cpu+loads[j].cpu)/list[j].Cores, (loads[i].memory+loads[j].memory)/list[j].Memory
			if cpu <= cpuMax && memory <= memoryMax && memory > fullest {
				best, fullest = j, memory
			}
		}
		if best < 0 {
			continue
		}
		loads[best].cpu += loads[i].cpu
		loads[best].memory += loads[i].memory
		takes[best], moved[i] = true, true
		list[i].Combine = &Combine{ServerID: list[best].ServerID, Server: list[best].Server}
	}
	for i := range list {
		if c := list[i].Combine; c != nil {
			for j := range list {
				if list[j].ServerID == c.ServerID {
					c.CPUPercent = math.Round(loads[j].cpu / list[j].Cores * 100)
					c.MemoryPercent = math.Round(loads[j].memory / list[j].Memory * 100)
				}
			}
		}
	}
}

// Approval is whether applying a recommendation waits for an Approval.
type Approval struct {
	Required       bool     `json:"required"`
	NoSelfApproval bool     `json:"noSelfApproval"`
	Groups         []string `json:"groups"`
	ExpiresHours   int      `json:"expiresHours"`
}

// Settings are right-sizing's settings.
type Settings struct {
	// WindowDays is how many days of readings count.
	WindowDays int `json:"windowDays"`
	// RefreshHours is how often the recommendations are worked out again.
	RefreshHours int `json:"refreshHours"`
	// The headroom, in percent, added to the 99th percentile.
	CPUHeadroom    int `json:"cpuHeadroom"`
	MemoryHeadroom int `json:"memoryHeadroom"`
	// The least a container is ever recommended.
	MinCPU       float64 `json:"minCpu"`
	MinMemoryMiB int     `json:"minMemoryMiB"`
	// ServerCPU and ServerMemory are how full, in percent, a Server may be
	// at its 95th percentile.
	ServerCPU    int `json:"serverCpu"`
	ServerMemory int `json:"serverMemory"`
	// MinCoverage is the percentage of the window that needs readings
	// before anything is recommended.
	MinCoverage int      `json:"minCoverage"`
	Approval    Approval `json:"approval"`
	Version     int      `json:"version"`
}

func defaults() Settings {
	return Settings{WindowDays: 14, RefreshHours: 6, CPUHeadroom: 25, MemoryHeadroom: 20, MinCPU: .05, MinMemoryMiB: 32,
		ServerCPU: 60, ServerMemory: 75, MinCoverage: 50, Approval: Approval{Required: true, NoSelfApproval: true, Groups: []string{}, ExpiresHours: 72}}
}

func (s *Settings) validate() error {
	between := func(n, lo, hi int) bool { return n >= lo && n <= hi }
	switch {
	case s.WindowDays != 7 && s.WindowDays != 14 && s.WindowDays != 30:
		return errors.New("The window is 7, 14 or 30 days")
	case !between(s.RefreshHours, 1, 168):
		return errors.New("Work the recommendations out every 1 to 168 hours")
	case !between(s.CPUHeadroom, 0, 300) || !between(s.MemoryHeadroom, 0, 300):
		return errors.New("Headroom is 0 to 300 percent")
	case !(s.MinCPU >= .01 && s.MinCPU <= 4):
		return errors.New("The least CPU is 0.01 to 4 cores")
	case !between(s.MinMemoryMiB, 6, 4096):
		return errors.New("The least memory is 6 to 4096 MiB")
	case !between(s.ServerCPU, 10, 95) || !between(s.ServerMemory, 10, 95):
		return errors.New("A Server's target is 10 to 95 percent")
	case !between(s.MinCoverage, 10, 100):
		return errors.New("The readings needed are 10 to 100 percent of the window")
	case !between(s.Approval.ExpiresHours, 1, 720):
		return errors.New("An approval expires after 1 to 720 hours")
	case len(s.Approval.Groups) > 50:
		return errors.New("Choose at most 50 groups")
	}
	groups := []string{}
	for _, g := range s.Approval.Groups {
		if g = strings.TrimSpace(g); g != "" && !slices.Contains(groups, g) {
			groups = append(groups, g)
		}
	}
	s.Approval.Groups = groups
	return nil
}

// limitArgs puts new limits into a container's additional docker run
// options, in place of the ones there. Docker refuses a memory limit above
// the memory and swap limit, so that one moves along; an unlimited one stays.
func limitArgs(args []string, cpus, memory float64) []string {
	out := []string{}
	swap := ""
	for i := 0; i < len(args); i++ {
		name, value, has := strings.Cut(args[i], "=")
		switch name {
		case "--cpus", "--memory", "-m", "--memory-swap":
			if !has && i+1 < len(args) {
				i++
				value = args[i]
			}
			if name == "--memory-swap" {
				swap = value
			}
			continue
		}
		out = append(out, args[i])
	}
	if swap != "-1" {
		swap = fmt.Sprintf("%.0fm", 2*memory/mib)
	}
	return append(out, "--cpus", trimNumber(cpus), "--memory", fmt.Sprintf("%.0fm", memory/mib), "--memory-swap", swap)
}

func trimNumber(v float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}
