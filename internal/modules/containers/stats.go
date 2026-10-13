package containers

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"wemanageit/internal/platform"
)

// Stats is one sample of a running container's resource use, as docker
// stats shows it: CPU as a percentage of one core, memory without
// reclaimable cache, cumulative network and block I/O, and processes.
type Stats struct {
	At            time.Time      `json:"at"`
	CPU           float64        `json:"cpu"`
	MemoryUsed    int64          `json:"memoryUsed"`
	MemoryLimit   int64          `json:"memoryLimit"`
	MemoryPercent float64        `json:"memoryPercent"`
	NetworkRx     int64          `json:"networkRx"`
	NetworkTx     int64          `json:"networkTx"`
	Networks      []NetworkStats `json:"networks"`
	BlockRead     int64          `json:"blockRead"`
	BlockWrite    int64          `json:"blockWrite"`
	PIDs          int64          `json:"pids"`
}

// NetworkStats are one interface's cumulative counters.
type NetworkStats struct {
	Name      string `json:"name"`
	RxBytes   int64  `json:"rxBytes"`
	TxBytes   int64  `json:"txBytes"`
	RxPackets int64  `json:"rxPackets"`
	TxPackets int64  `json:"txPackets"`
	RxErrors  int64  `json:"rxErrors"`
	TxErrors  int64  `json:"txErrors"`
	RxDropped int64  `json:"rxDropped"`
	TxDropped int64  `json:"txDropped"`
}

// ContainerStats is a sample of one container in an engine-wide view.
type ContainerStats struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Image string `json:"image"`
	Stats *Stats `json:"stats"`
	// Error says why a running container has no sample.
	Error string `json:"error,omitempty"`
}

// statsFrom reads an engine stats answer (Docker or Podman).
func statsFrom(b []byte) (*Stats, bool) {
	u := usageFrom(b)
	if u == nil {
		return nil, false
	}
	var st struct {
		Networks map[string]struct {
			RxBytes   int64 `json:"rx_bytes"`
			TxBytes   int64 `json:"tx_bytes"`
			RxPackets int64 `json:"rx_packets"`
			TxPackets int64 `json:"tx_packets"`
			RxErrors  int64 `json:"rx_errors"`
			TxErrors  int64 `json:"tx_errors"`
			RxDropped int64 `json:"rx_dropped"`
			TxDropped int64 `json:"tx_dropped"`
		} `json:"networks"`
		Blkio struct {
			Recursive []struct {
				Op    string `json:"op"`
				Value int64  `json:"value"`
			} `json:"io_service_bytes_recursive"`
		} `json:"blkio_stats"`
		PIDs struct {
			Current int64 `json:"current"`
		} `json:"pids_stats"`
	}
	if json.Unmarshal(b, &st) != nil {
		return nil, false
	}
	s := &Stats{At: u.At, CPU: u.CPU, MemoryUsed: u.MemoryUsed, MemoryLimit: u.MemoryLimit, Networks: []NetworkStats{}, PIDs: st.PIDs.Current}
	if u.MemoryLimit > 0 {
		s.MemoryPercent = float64(u.MemoryUsed) / float64(u.MemoryLimit) * 100
	}
	for name, n := range st.Networks {
		s.Networks = append(s.Networks, NetworkStats{Name: name, RxBytes: n.RxBytes, TxBytes: n.TxBytes, RxPackets: n.RxPackets, TxPackets: n.TxPackets,
			RxErrors: n.RxErrors, TxErrors: n.TxErrors, RxDropped: n.RxDropped, TxDropped: n.TxDropped})
		s.NetworkRx += n.RxBytes
		s.NetworkTx += n.TxBytes
	}
	sort.Slice(s.Networks, func(i, j int) bool { return s.Networks[i].Name < s.Networks[j].Name })
	for _, e := range st.Blkio.Recursive {
		// cgroup v1 reports Read and Write; v2 reports read and write.
		switch strings.ToLower(e.Op) {
		case "read":
			s.BlockRead += e.Value
		case "write":
			s.BlockWrite += e.Value
		}
	}
	return s, true
}

// readStats takes one sample. The engine waits about a second between its
// two CPU readings.
func readStats(ctx context.Context, e *Engine, id string) (*Stats, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	b, err := e.Call(ctx, "GET", "/containers/"+id+"/stats?stream=false", nil)
	if err != nil {
		return nil, err
	}
	s, ok := statsFrom(b)
	if !ok {
		return nil, &EngineError{Status: 502, Message: "unreadable statistics"}
	}
	return s, nil
}

// stats samples one container. Everyone who can list containers may read
// it, as with the summary.
func (m *Module) stats(w http.ResponseWriter, r *http.Request) {
	if !validID(w, r) {
		return
	}
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	s, err := readStats(r.Context(), e, r.PathValue("container"))
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	platform.JSON(w, 200, s)
}

// allStats samples every running container on an engine, eight at a time,
// like docker stats. A container whose sample fails is listed with the
// reason instead of being left out.
func (m *Module) allStats(w http.ResponseWriter, r *http.Request) {
	e := m.engine(w, r)
	if e == nil {
		return
	}
	defer e.Close()
	b, err := e.Call(r.Context(), "GET", "/containers/json", nil)
	if err != nil {
		platform.Error(w, 502, err.Error())
		return
	}
	var list []struct {
		ID    string   `json:"Id"`
		Names []string `json:"Names"`
		Image string   `json:"Image"`
	}
	if err = json.Unmarshal(b, &list); err != nil {
		platform.Error(w, 502, "Unreadable container list")
		return
	}
	out := make([]ContainerStats, len(list))
	slots := make(chan struct{}, 8)
	var wg sync.WaitGroup
	for i, c := range list {
		name := c.ID
		if len(c.Names) > 0 {
			name = strings.TrimPrefix(c.Names[0], "/")
		}
		out[i] = ContainerStats{ID: c.ID, Name: name, Image: c.Image}
		wg.Add(1)
		go func(i int, id string) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			s, err := readStats(r.Context(), e, id)
			if err != nil {
				out[i].Error = err.Error()
				return
			}
			out[i].Stats = s
		}(i, c.ID)
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	platform.JSON(w, 200, out)
}
