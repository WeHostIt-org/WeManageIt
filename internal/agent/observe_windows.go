package agent

import (
	"strconv"
	"time"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"wemanageit/internal/hoststats"
)

// windowsMetrics adds what Windows counts under node_exporter's names, so
// the same charts and alerts work: processor time (all processors
// together), start time, processors and each network card's traffic.
func windowsMetrics(at time.Time) []metric {
	out := []metric{}
	if t, err := hoststats.CPU(); err == nil {
		for mode, v := range map[string]time.Duration{"user": t.User, "system": t.System, "idle": t.Idle} {
			out = append(out, m1("node_cpu_seconds_total", v.Seconds(), "cpu", "0", "mode", mode))
		}
	}
	out = append(out, m1("node_boot_time_seconds", float64(at.Add(-windows.DurationSinceBoot()).Unix())))
	nics, err := networkInterfaces()
	if err != nil {
		return out
	}
	for _, i := range nics {
		row := windows.MibIfRow2{InterfaceIndex: uint32(i.Index)}
		if windows.GetIfEntry2Ex(windows.MibIfEntryNormal, &row) != nil || row.Type == windows.IF_TYPE_SOFTWARE_LOOPBACK {
			continue
		}
		l := []string{"device", i.Name}
		out = append(out,
			m1("node_network_receive_bytes_total", float64(row.InOctets), l...),
			m1("node_network_receive_packets_total", float64(row.InUcastPkts+row.InNUcastPkts), l...),
			m1("node_network_receive_errs_total", float64(row.InErrors), l...),
			m1("node_network_receive_drop_total", float64(row.InDiscards), l...),
			m1("node_network_transmit_bytes_total", float64(row.OutOctets), l...),
			m1("node_network_transmit_packets_total", float64(row.OutUcastPkts+row.OutNUcastPkts), l...),
			m1("node_network_transmit_errs_total", float64(row.OutErrors), l...),
			m1("node_network_transmit_drop_total", float64(row.OutDiscards), l...))
	}
	return out
}

// windowsRelease is the version and build, such as 10.0.20348.2966.
func windowsRelease() string {
	v := windows.RtlGetVersion()
	out := strconv.FormatUint(uint64(v.MajorVersion), 10) + "." + strconv.FormatUint(uint64(v.MinorVersion), 10) + "." + strconv.FormatUint(uint64(v.BuildNumber), 10)
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE|registry.WOW64_64KEY); err == nil {
		defer k.Close()
		if ubr, _, err := k.GetIntegerValue("UBR"); err == nil {
			out += "." + strconv.FormatUint(uint64(uint32(ubr)), 10)
		}
	}
	return out
}
