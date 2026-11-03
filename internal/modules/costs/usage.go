package costs

import (
	"context"
	"regexp"
	"time"
)

// The daily usage rollup reads, from Observe's container metrics (the
// agent labels each series with its Server, wmi_environment, its Compose
// project and container name), how many core-hours and GiB-hours every
// container used on a day, and each Server's capacity.
const (
	cpuExpr  = `sum by (wmi_environment, container_label_com_docker_compose_project, name) (increase(container_cpu_usage_seconds_total[1d]))`
	memExpr  = `sum by (wmi_environment, container_label_com_docker_compose_project, name) (avg_over_time(container_memory_working_set_bytes[1d]))`
	coreExpr = `count by (wmi_environment) (node_cpu_seconds_total{mode="idle"})`
	ramExpr  = `max by (wmi_environment) (node_memory_MemTotal_bytes)`
	// backfill is how many days a first rollup reads back.
	backfill = 35
	gib      = 1 << 30
)

var uuidText = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

// rollup reads every whole day not read yet, up to yesterday, and
// returns how many it stored.
func (m *Module) rollup(ctx context.Context, now time.Time) (int, error) {
	if m.Vector == nil {
		return 0, nil
	}
	today := now.Truncate(24 * time.Hour)
	var last *time.Time
	if err := m.DB.QueryRow(ctx, `SELECT max(day) FROM cost_capacity_daily`).Scan(&last); err != nil {
		return 0, err
	}
	from := today.AddDate(0, 0, -backfill)
	if last != nil && last.AddDate(0, 0, 1).After(from) {
		from = last.UTC().AddDate(0, 0, 1)
	}
	n := 0
	for d := from; d.Before(today); d = d.AddDate(0, 0, 1) {
		if err := m.rollupDay(ctx, d); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}

type usageKey struct{ server, stack, container string }

// rollupDay stores one day's use; a Server with no container metrics that
// day gets a capacity row only, so the day is not read again.
func (m *Module) rollupDay(ctx context.Context, d time.Time) error {
	at := d.AddDate(0, 0, 1)
	use := map[usageKey]*[2]float64{}
	read := func(expr string, i int, f func(float64) float64) error {
		samples, err := m.Vector(ctx, expr, at)
		if err != nil {
			return err
		}
		for _, s := range samples {
			server := s.Labels["wmi_environment"]
			if !uuidText.MatchString(server) || s.Value < 0 {
				continue
			}
			k := usageKey{server, s.Labels["container_label_com_docker_compose_project"], s.Labels["name"]}
			if k.stack == "" {
				k.stack = noStack
			}
			if use[k] == nil {
				use[k] = &[2]float64{}
			}
			use[k][i] += f(s.Value)
		}
		return nil
	}
	if err := read(cpuExpr, 0, func(v float64) float64 { return v / 3600 }); err != nil {
		return err
	}
	if err := read(memExpr, 1, func(v float64) float64 { return v / gib * 24 }); err != nil {
		return err
	}
	capacity := map[string]*[2]float64{}
	for i, expr := range []string{coreExpr, ramExpr} {
		samples, err := m.Vector(ctx, expr, at)
		if err != nil {
			return err
		}
		for _, s := range samples {
			server := s.Labels["wmi_environment"]
			if !uuidText.MatchString(server) {
				continue
			}
			if capacity[server] == nil {
				capacity[server] = &[2]float64{}
			}
			if i == 0 {
				capacity[server][0] = s.Value
			} else {
				capacity[server][1] = s.Value / gib
			}
		}
	}
	tx, err := m.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	for k, v := range use {
		if _, err := tx.Exec(ctx, `INSERT INTO cost_usage_daily(day,server_id,stack,container,cpu_core_hours,mem_gib_hours) VALUES($1,$2,$3,$4,$5,$6)
ON CONFLICT(day,server_id,stack,container) DO UPDATE SET cpu_core_hours=$5,mem_gib_hours=$6`, d, k.server, clipText(k.stack, 200), clipText(k.container, 200), v[0], v[1]); err != nil {
			return err
		}
		if capacity[k.server] == nil {
			capacity[k.server] = &[2]float64{}
		}
	}
	// The day is marked read even when no Server reported, with a row for
	// no Server at all.
	if len(capacity) == 0 {
		capacity["00000000-0000-0000-0000-000000000000"] = &[2]float64{}
	}
	for server, c := range capacity {
		if _, err := tx.Exec(ctx, `INSERT INTO cost_capacity_daily(day,server_id,cpu_cores,mem_gib) VALUES($1,$2,$3,$4)
ON CONFLICT(day,server_id) DO UPDATE SET cpu_cores=$3,mem_gib=$4`, d, server, c[0], c[1]); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}
