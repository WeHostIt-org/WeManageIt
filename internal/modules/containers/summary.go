package containers

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"wemanageit/internal/platform"
)

// Summary is a container's runtime identity for its workspace page: what
// runs, from which image, how healthy it is, what it may use and what it
// is attached to. Unlike an inspection it carries no environment values,
// command line or labels beyond Compose membership, so every role that can
// list containers may read it. Bind-mount host paths are for
// administrators.
type Summary struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Image        string     `json:"image"`
	ImageID      string     `json:"imageId"`
	State        string     `json:"state"`
	Status       string     `json:"status"`
	Health       string     `json:"health,omitempty"`
	Created      time.Time  `json:"created"`
	StartedAt    *time.Time `json:"startedAt,omitempty"`
	FinishedAt   *time.Time `json:"finishedAt,omitempty"`
	ExitCode     int        `json:"exitCode"`
	Error        string     `json:"error,omitempty"`
	RestartCount int        `json:"restartCount"`
	Restart      string     `json:"restartPolicy"`
	// CPULimit is in cores and MemoryLimit in bytes; 0 means no limit.
	CPULimit    float64        `json:"cpuLimit"`
	MemoryLimit int64          `json:"memoryLimit"`
	Project     string         `json:"project,omitempty"`
	Service     string         `json:"service,omitempty"`
	Ports       []SummaryPort  `json:"ports"`
	Networks    []SummaryNet   `json:"networks"`
	Mounts      []SummaryMount `json:"mounts"`
	// Usage is a sample taken now; nil when the container is not running
	// or the engine could not provide one.
	Usage *Usage `json:"usage,omitempty"`
}

type SummaryPort struct {
	Private  int    `json:"private"`
	Public   int    `json:"public,omitempty"`
	HostIP   string `json:"hostIp,omitempty"`
	Protocol string `json:"protocol"`
}

type SummaryNet struct {
	Name string `json:"name"`
	IP   string `json:"ip,omitempty"`
}

type SummaryMount struct {
	Type        string `json:"type"`
	Name        string `json:"name,omitempty"`
	Source      string `json:"source,omitempty"`
	Destination string `json:"destination"`
	ReadOnly    bool   `json:"readOnly"`
}

// Usage is one CPU and memory sample. CPU is a percentage of one core, so
// a container using two full cores reads 200.
type Usage struct {
	At          time.Time `json:"at"`
	CPU         float64   `json:"cpu"`
	MemoryUsed  int64     `json:"memoryUsed"`
	MemoryLimit int64     `json:"memoryLimit"`
}

func (m *Module) summary(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r) {
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "GET", "/containers/"+r.PathValue("container")+"/json", nil)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	s, err := parseSummary(b, platform.CurrentUser(r).Role == "admin")
	if err != nil {
		platform.Error(w, 502, "Invalid engine response")
		return
	}
	if s.State == "running" {
		s.Usage = sample(r.Context(), e, s.ID)
	}
	platform.JSON(w, 200, s)
}

func parseSummary(b []byte, admin bool) (Summary, error) {
	var raw struct {
		ID      string `json:"Id"`
		Name    string
		Created time.Time
		Image   string
		State   struct {
			Status     string
			ExitCode   int
			Error      string
			StartedAt  time.Time
			FinishedAt time.Time
			Health     *struct{ Status string }
		}
		RestartCount int
		Config       struct {
			Image  string
			Labels map[string]string
		}
		HostConfig struct {
			RestartPolicy struct{ Name string }
			NanoCpus      int64
			CpuQuota      int64
			CpuPeriod     int64
			Memory        int64
		}
		NetworkSettings struct {
			Ports    map[string][]struct{ HostIp, HostPort string }
			Networks map[string]struct{ IPAddress string }
		}
		Mounts []struct {
			Type, Name, Source, Destination string
			RW                              bool
		}
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return Summary{}, err
	}
	s := Summary{ID: raw.ID, Name: strings.TrimPrefix(raw.Name, "/"), Image: raw.Config.Image, ImageID: raw.Image,
		State: raw.State.Status, ExitCode: raw.State.ExitCode, Error: raw.State.Error, Created: raw.Created,
		RestartCount: raw.RestartCount, Restart: raw.HostConfig.RestartPolicy.Name, MemoryLimit: raw.HostConfig.Memory,
		Project: raw.Config.Labels["com.docker.compose.project"], Service: raw.Config.Labels["com.docker.compose.service"],
		Ports: []SummaryPort{}, Networks: []SummaryNet{}, Mounts: []SummaryMount{}}
	if raw.State.Health != nil {
		s.Health = raw.State.Health.Status
	}
	if !raw.State.StartedAt.IsZero() && raw.State.StartedAt.Year() > 1 {
		t := raw.State.StartedAt
		s.StartedAt = &t
	}
	if !raw.State.FinishedAt.IsZero() && raw.State.FinishedAt.Year() > 1 {
		t := raw.State.FinishedAt
		s.FinishedAt = &t
	}
	switch {
	case raw.HostConfig.NanoCpus > 0:
		s.CPULimit = float64(raw.HostConfig.NanoCpus) / 1e9
	case raw.HostConfig.CpuQuota > 0 && raw.HostConfig.CpuPeriod > 0:
		s.CPULimit = float64(raw.HostConfig.CpuQuota) / float64(raw.HostConfig.CpuPeriod)
	}
	s.Status = statusText(s)
	for spec, bindings := range raw.NetworkSettings.Ports {
		port, proto, _ := strings.Cut(spec, "/")
		p := SummaryPort{Private: atoi(port), Protocol: proto}
		if len(bindings) == 0 {
			s.Ports = append(s.Ports, p)
		}
		for _, b := range bindings {
			p.Public, p.HostIP = atoi(b.HostPort), b.HostIp
			s.Ports = append(s.Ports, p)
		}
	}
	for name, n := range raw.NetworkSettings.Networks {
		s.Networks = append(s.Networks, SummaryNet{Name: name, IP: n.IPAddress})
	}
	for _, mount := range raw.Mounts {
		sm := SummaryMount{Type: mount.Type, Name: mount.Name, Destination: mount.Destination, ReadOnly: !mount.RW}
		if mount.Type == "bind" && admin {
			sm.Source = mount.Source
		}
		s.Mounts = append(s.Mounts, sm)
	}
	sortSummary(&s)
	return s, nil
}

func statusText(s Summary) string {
	switch s.State {
	case "running":
		if s.Health != "" {
			return "Running · " + s.Health
		}
		return "Running"
	case "exited":
		return "Exited with code " + itoa(s.ExitCode)
	default:
		return strings.ToUpper(s.State[:min(1, len(s.State))]) + s.State[min(1, len(s.State)):]
	}
}

// sample reads one CPU and memory measurement. The engine waits about a
// second between its two CPU readings; a failure leaves usage unknown.
func sample(ctx context.Context, e *Engine, id string) *Usage {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	b, err := e.Call(ctx, "GET", "/containers/"+id+"/stats?stream=false", nil)
	if err != nil {
		return nil
	}
	return usageFrom(b)
}

// usageFrom computes a sample from an engine stats answer, or nil.
func usageFrom(b []byte) *Usage {
	var st struct {
		Read     time.Time
		CPUStats struct {
			CPUUsage struct {
				TotalUsage uint64 `json:"total_usage"`
			} `json:"cpu_usage"`
			SystemUsage uint64 `json:"system_cpu_usage"`
			OnlineCPUs  int    `json:"online_cpus"`
		} `json:"cpu_stats"`
		PreCPUStats struct {
			CPUUsage struct {
				TotalUsage uint64 `json:"total_usage"`
			} `json:"cpu_usage"`
			SystemUsage uint64 `json:"system_cpu_usage"`
		} `json:"precpu_stats"`
		MemoryStats struct {
			Usage int64            `json:"usage"`
			Limit int64            `json:"limit"`
			Stats map[string]int64 `json:"stats"`
		} `json:"memory_stats"`
	}
	if json.Unmarshal(b, &st) != nil {
		return nil
	}
	u := &Usage{At: st.Read, MemoryLimit: st.MemoryStats.Limit}
	if u.At.IsZero() || u.At.Year() < 2000 {
		u.At = time.Now().UTC()
	}
	// As docker stats does: cache that can be reclaimed is not in use.
	u.MemoryUsed = st.MemoryStats.Usage - st.MemoryStats.Stats["inactive_file"]
	if u.MemoryUsed < 0 {
		u.MemoryUsed = st.MemoryStats.Usage
	}
	cpu := float64(st.CPUStats.CPUUsage.TotalUsage) - float64(st.PreCPUStats.CPUUsage.TotalUsage)
	system := float64(st.CPUStats.SystemUsage) - float64(st.PreCPUStats.SystemUsage)
	cores := st.CPUStats.OnlineCPUs
	if cores == 0 {
		cores = 1
	}
	if cpu > 0 && system > 0 {
		u.CPU = cpu / system * float64(cores) * 100
	}
	return u
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)
	return n
}

func itoa(n int) string { return strconv.Itoa(n) }

// sortSummary orders ports, networks and mounts so the page is stable.
func sortSummary(s *Summary) {
	sort.Slice(s.Ports, func(i, j int) bool {
		a, b := s.Ports[i], s.Ports[j]
		if a.Private != b.Private {
			return a.Private < b.Private
		}
		return a.Public < b.Public
	})
	sort.Slice(s.Networks, func(i, j int) bool { return s.Networks[i].Name < s.Networks[j].Name })
	sort.Slice(s.Mounts, func(i, j int) bool { return s.Mounts[i].Destination < s.Mounts[j].Destination })
}
