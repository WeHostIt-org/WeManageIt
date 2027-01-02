// Package hoststats reads aggregate CPU, memory and filesystem usage on the
// agent's host, Linux or Windows, for Core's monitoring collector.
package hoststats

type Disk struct {
	Mount  string `json:"mount"`
	Device string `json:"device"`
	FSType string `json:"fsType"`
	Total  int64  `json:"total"`
	Used   int64  `json:"used"`
}
type Sample struct {
	CPUPercent  float64 `json:"cpuPercent"`
	MemoryTotal int64   `json:"memoryTotal"`
	MemoryUsed  int64   `json:"memoryUsed"`
	DiskTotal   int64   `json:"diskTotal"`
	DiskUsed    int64   `json:"diskUsed"`
	Disks       []Disk  `json:"disks"`
}
