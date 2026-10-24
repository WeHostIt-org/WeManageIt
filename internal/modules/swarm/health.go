package swarm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"wemanageit/internal/platform"
)

// ManagerHealth is whether Core can reach one configured manager.
type ManagerHealth struct {
	EnvironmentID string `json:"environmentId"`
	Name          string `json:"name"`
	Reachable     bool   `json:"reachable"`
	Error         string `json:"error,omitempty"`
	NodeID        string `json:"nodeId,omitempty"`
	Leader        bool   `json:"leader"`
}

// NodeCounts summarise the Swarm's nodes.
type NodeCounts struct {
	Total             int `json:"total"`
	Ready             int `json:"ready"`
	Down              int `json:"down"`
	Drained           int `json:"drained"`
	Paused            int `json:"paused"`
	Managers          int `json:"managers"`
	ManagersReachable int `json:"managersReachable"`
}

// TaskCounts are summed over services from Docker's service status.
type TaskCounts struct {
	Desired   int `json:"desired"`
	Running   int `json:"running"`
	Completed int `json:"completed"`
}

// Health is a Swarm's state as read now.
type Health struct {
	State     string          `json:"state"`
	Summary   string          `json:"summary"`
	Problems  []string        `json:"problems"`
	ClusterID string          `json:"clusterId"`
	Via       string          `json:"via"`
	Managers  []ManagerHealth `json:"managers"`
	Nodes     NodeCounts      `json:"nodes"`
	// Quorum is false when no more than half the managers are reachable;
	// the Swarm then cannot be changed.
	Quorum           bool       `json:"quorum"`
	Services         int        `json:"services"`
	ServicesDegraded int        `json:"servicesDegraded"`
	Tasks            TaskCounts `json:"tasks"`
	EngineVersion    string     `json:"engineVersion"`
	CheckedAt        time.Time  `json:"checkedAt"`
}

// rawNode is Docker's node object.
type rawNode struct {
	ID      string
	Version struct{ Index int }
	Spec    struct {
		Name         string
		Labels       map[string]string
		Role         string
		Availability string
	}
	Description struct {
		Hostname  string
		Platform  struct{ Architecture, OS string }
		Resources struct {
			NanoCPUs    int64
			MemoryBytes int64
		}
		Engine struct {
			EngineVersion string
			Labels        map[string]string
		}
	}
	Status struct {
		State   string
		Message string
		Addr    string
	}
	ManagerStatus *struct {
		Leader       bool
		Reachability string
		Addr         string
	}
	CreatedAt string
	UpdatedAt string
}

// rawServiceStatus is the part of a service the health check reads.
type rawServiceStatus struct {
	ID   string
	Spec struct {
		Name string
		Mode struct {
			Replicated    *struct{ Replicas *int }
			Global        *struct{}
			ReplicatedJob *struct{}
			GlobalJob     *struct{}
		}
	}
	ServiceStatus *struct {
		RunningTasks   int
		DesiredTasks   int
		CompletedTasks int
	}
	UpdateStatus *struct {
		State   string
		Message string
	}
}

func (s rawServiceStatus) job() bool {
	return s.Spec.Mode.ReplicatedJob != nil || s.Spec.Mode.GlobalJob != nil
}

// Check reads a Swarm's health now, records it and raises or resolves its
// alert.
func (m *Module) Check(ctx context.Context, id string) (Health, error) {
	s, err := m.Get(ctx, id)
	if err != nil {
		return Health{}, err
	}
	h := Health{ClusterID: s.ClusterID, Problems: []string{}, Managers: []ManagerHealth{}, CheckedAt: m.now().UTC()}
	var conn *Conn
	for _, mgr := range s.Managers {
		mh := ManagerHealth{EnvironmentID: mgr.EnvironmentID, Name: mgr.Name}
		e, _, info, err := m.probe(ctx, mgr.EnvironmentID)
		switch {
		case err != nil:
			mh.Error = err.Error()
		case managerProblem(mgr.Name, info) != "":
			mh.Error = managerProblem(mgr.Name, info)
			e.Close()
		case info.Cluster.ID != s.ClusterID:
			mh.Error = mgr.Name + " now belongs to a different Swarm"
			e.Close()
		default:
			mh.Reachable, mh.NodeID = true, info.NodeID
			if conn == nil {
				conn = &Conn{Engine: e, Swarm: s, Manager: mgr, NodeID: info.NodeID}
			} else {
				e.Close()
			}
		}
		if !mh.Reachable {
			h.Problems = append(h.Problems, "Manager server "+mh.Error)
		}
		h.Managers = append(h.Managers, mh)
	}
	if conn == nil {
		h.State, h.Summary = "down", "No manager server is reachable"
		if len(s.Managers) == 0 {
			h.Summary = "No manager servers are configured"
		}
		return h, m.record(ctx, s, h)
	}
	defer conn.Close()
	h.Via, h.EngineVersion = conn.Manager.Name, conn.Version
	var nodes []rawNode
	if err = call(ctx, conn.Engine, "GET", "/nodes", nil, &nodes); err != nil {
		// A manager that answers but cannot list nodes has lost its leader.
		h.State, h.Summary = "down", "The Swarm has no leader: "+err.Error()
		h.Problems = append(h.Problems, h.Summary)
		return h, m.record(ctx, s, h)
	}
	sort.Slice(nodes, func(i, j int) bool { return nodes[i].Description.Hostname < nodes[j].Description.Hostname })
	for _, n := range nodes {
		h.Nodes.Total++
		switch n.Spec.Availability {
		case "drain":
			h.Nodes.Drained++
		case "pause":
			h.Nodes.Paused++
		}
		if n.Status.State == "ready" {
			h.Nodes.Ready++
		} else {
			h.Nodes.Down++
			if n.Spec.Availability != "drain" {
				h.Problems = append(h.Problems, fmt.Sprintf("Node %s is %s", n.Description.Hostname, n.Status.State))
			}
		}
		if n.ManagerStatus != nil {
			h.Nodes.Managers++
			if n.ManagerStatus.Reachability == "reachable" {
				h.Nodes.ManagersReachable++
			} else {
				h.Problems = append(h.Problems, fmt.Sprintf("Manager node %s is %s", n.Description.Hostname, n.ManagerStatus.Reachability))
			}
			for i := range h.Managers {
				if h.Managers[i].NodeID == n.ID {
					h.Managers[i].Leader = n.ManagerStatus.Leader
				}
			}
		}
	}
	h.Quorum = h.Nodes.ManagersReachable*2 > h.Nodes.Managers
	var services []rawServiceStatus
	if err = call(ctx, conn.Engine, "GET", "/services?status=true", nil, &services); err != nil {
		h.Problems = append(h.Problems, "Services could not be read: "+err.Error())
	}
	sort.Slice(services, func(i, j int) bool { return services[i].Spec.Name < services[j].Spec.Name })
	for _, svc := range services {
		h.Services++
		if svc.ServiceStatus == nil {
			continue
		}
		st := svc.ServiceStatus
		h.Tasks.Desired += st.DesiredTasks
		h.Tasks.Running += st.RunningTasks
		h.Tasks.Completed += st.CompletedTasks
		if !svc.job() && st.RunningTasks < st.DesiredTasks {
			h.ServicesDegraded++
			h.Problems = append(h.Problems, fmt.Sprintf("Service %s has %d of %d tasks running", svc.Spec.Name, st.RunningTasks, st.DesiredTasks))
		}
		if svc.UpdateStatus != nil && (svc.UpdateStatus.State == "paused" || svc.UpdateStatus.State == "rollback_paused") {
			h.Problems = append(h.Problems, "Service "+svc.Spec.Name+" update is paused: "+svc.UpdateStatus.Message)
		}
	}
	switch {
	case !h.Quorum:
		h.State = "down"
		h.Summary = fmt.Sprintf("Managers have lost quorum: %d of %d reachable", h.Nodes.ManagersReachable, h.Nodes.Managers)
	case len(h.Problems) > 0:
		h.State = "degraded"
		h.Summary = h.Problems[0]
		if len(h.Problems) > 1 {
			h.Summary += fmt.Sprintf(" (and %d more)", len(h.Problems)-1)
		}
	default:
		h.State = "healthy"
		h.Summary = fmt.Sprintf("%d nodes ready, %d services running as desired", h.Nodes.Ready, h.Services)
	}
	return h, m.record(ctx, s, h)
}

// record stores the state and keeps the Swarm's alert in step with it:
// degraded is a warning and down is critical, until it is healthy again.
func (m *Module) record(ctx context.Context, s Swarm, h Health) error {
	if _, err := m.DB.Exec(ctx, `UPDATE swarms SET health=$2,health_summary=$3,checked_at=$4 WHERE id=$1`, s.ID, h.State, h.Summary, h.CheckedAt); err != nil {
		return err
	}
	if m.Alert == nil {
		return nil
	}
	key := "swarm:" + s.ID
	switch h.State {
	case "healthy":
		return m.Alert(ctx, key, s.ID, s.Name, "", "", "Swarm "+s.Name+" is healthy again", false)
	case "degraded":
		return m.Alert(ctx, key, s.ID, s.Name, "warning", "Swarm "+s.Name+" is degraded", strings.Join(h.Problems, "\n"), true)
	case "down":
		message := h.Summary
		if len(h.Problems) > 0 {
			message += "\n" + strings.Join(h.Problems, "\n")
		}
		return m.Alert(ctx, key, s.ID, s.Name, "critical", "Swarm "+s.Name+" is down", message, true)
	}
	return nil
}

func (m *Module) health(w http.ResponseWriter, r *http.Request) {
	h, err := m.Check(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		platform.Error(w, 404, "Swarm not found")
	case err != nil && h.State == "":
		platform.Error(w, 500, "Could not check the Swarm")
	default:
		logError("record health", err)
		if s, err := m.Get(r.Context(), r.PathValue("id")); err == nil {
			h.hideServers(s.hiddenManagers(platform.Reaching(r, "read")))
		}
		platform.JSON(w, 200, h)
	}
}

// hideServers leaves out the hidden manager servers (see Swarm.hideServers)
// and their names from the problems and summary.
func (h *Health) hideServers(hidden []Manager) {
	if len(hidden) == 0 {
		return
	}
	gone := map[string]bool{}
	for _, mgr := range hidden {
		gone[mgr.EnvironmentID] = true
	}
	kept := []ManagerHealth{}
	for _, mh := range h.Managers {
		if !gone[mh.EnvironmentID] {
			kept = append(kept, mh)
		}
	}
	h.Managers = kept
	for i := range h.Problems {
		h.Problems[i] = conceal(h.Problems[i], hidden)
	}
	h.Summary, h.Via = conceal(h.Summary, hidden), conceal(h.Via, hidden)
}

// Run checks every Swarm on an interval.
func (m *Module) Run(ctx context.Context, interval time.Duration) {
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		m.CheckAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// CheckAll checks every Swarm once.
func (m *Module) CheckAll(ctx context.Context) {
	list, err := m.load(ctx, m.DB, "")
	if err != nil {
		logError("list", err)
		return
	}
	for _, s := range list {
		check, cancel := context.WithTimeout(ctx, 45*time.Second)
		_, err := m.Check(check, s.ID)
		cancel()
		logError("check "+s.Name, err)
	}
}
