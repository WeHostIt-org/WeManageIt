package recovery

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Cost caps for drills on paid targets (WMI-1485). A cloud target pays for
// each drill's ephemeral server: a drill is refused when its estimated
// cost would pass the target's cap per drill or what is left of its cap
// for the month, and stops when its cost so far reaches either.

// destroyMinutes is what the estimate allows for destroying the server.
const destroyMinutes = 15

// hoursPerMonth turns a monthly price into an hourly one, as providers do.
const hoursPerMonth = 730

// maxCostCap is the largest cap, in micros (one million currency units).
const maxCostCap = 1_000_000 * 1_000_000

// parseMicros reads a decimal amount, such as 12.50, in micros.
func parseMicros(s string) (int64, bool) {
	s = strings.TrimSpace(s)
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" || len(whole) > 7 || len(frac) > 6 || strings.Contains(frac, ".") {
		return 0, false
	}
	for _, r := range whole + frac {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	w, _ := strconv.ParseInt(whole, 10, 64)
	f, _ := strconv.ParseInt((frac + "000000")[:6], 10, 64)
	v := w*1_000_000 + f
	return v, v <= maxCostCap
}

// formatMicros writes micros as a decimal with two to six places.
func formatMicros(v int64) string {
	s := fmt.Sprintf("%d.%06d", v/1_000_000, v%1_000_000)
	for strings.HasSuffix(s, "0") && len(s)-strings.Index(s, ".") > 3 {
		s = s[:len(s)-1]
	}
	return s
}

func money(v int64, currency string) string {
	return strings.TrimSpace(formatMicros(v) + " " + currency)
}

// hourlyOf is a monthly price per started hour, rounded up.
func hourlyOf(monthly int64) int64 {
	return (monthly + hoursPerMonth - 1) / hoursPerMonth
}

// billedHours counts every started hour, as providers bill: at least one.
func billedHours(d time.Duration) int64 {
	h := int64((d + time.Hour - 1) / time.Hour)
	return max(h, 1)
}

// monthStart is the start of the calendar month (UTC) of now.
func monthStart(now time.Time) time.Time {
	now = now.UTC()
	return time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
}

// monthCost is what drills on the target cost this calendar month (UTC).
func (m *Module) monthCost(ctx context.Context, t int64, target, exceptRun string) int64 {
	var sum int64
	_ = m.DB.QueryRow(ctx, `SELECT COALESCE(SUM(drill_cost),0)::bigint FROM recovery_runs WHERE tenant_id=$1 AND drill_target::text=$2 AND created_at>=$3 AND id::text<>$4`,
		t, target, monthStart(m.now()), exceptRun).Scan(&sum)
	return sum
}

// costEstimate is the most a drill on a cloud target is expected to cost:
// its server's hourly price for every hour it may prepare and run.
func (m *Module) costEstimate(ctx context.Context, t int64, tg drillTargetRow) (estimate int64, currency, problem string) {
	if m.Ephemeral == nil {
		return 0, "", "Ephemeral cloud servers are not available in this edition"
	}
	monthly, currency, ok := m.Ephemeral.Price(ctx, tg.CloudConnection, tg.CloudType, tg.CloudLocation)
	if !ok || monthly <= 0 {
		return 0, "", "The price of a " + tg.CloudType + " server in " + tg.CloudLocation + " is not known, so a drill's cost cannot be kept under the target's cap; let Cloud read the connection's catalog first"
	}
	// Prepare, run, then clean up (up to the hour cleanup waits) and
	// destroy the server.
	minutes := tg.PrepareMinutes + int(cleanupGiveUp/time.Minute) + destroyMinutes
	if s, err := m.settings(ctx, m.DB, t); err == nil {
		minutes += s.MaxDrillMinutes
	}
	return hourlyOf(monthly) * billedHours(time.Duration(minutes)*time.Minute), currency, ""
}

// costStartProblems refuses a drill on a cloud target whose estimate
// passes either cap, and says what it is expected to cost.
func (m *Module) costStartProblems(ctx context.Context, t int64, tg drillTargetRow) (problems []string, note string) {
	if tg.Kind != TargetCloud {
		return nil, ""
	}
	est, cur, why := m.costEstimate(ctx, t, tg)
	if why != "" {
		return []string{why}, ""
	}
	spent := m.monthCost(ctx, t, tg.ID, "")
	note = fmt.Sprintf("The drill's server is expected to cost at most %s (cap %s per drill); drills on this target cost %s of %s this month",
		money(est, cur), money(tg.DrillCostCap, cur), money(spent, cur), money(tg.MonthlyCostCap, cur))
	if est > tg.DrillCostCap {
		problems = append(problems, fmt.Sprintf("The drill's server could cost up to %s, more than the target's cap of %s per drill", money(est, cur), money(tg.DrillCostCap, cur)))
	}
	if spent+est > tg.MonthlyCostCap {
		problems = append(problems, fmt.Sprintf("The drill could cost up to %s, and drills on this target already cost %s of its %s this month", money(est, cur), money(spent, cur), money(tg.MonthlyCostCap, cur)))
	}
	return problems, note
}

// accrue records what a cloud drill's server cost so far, every started
// hour since the drill started at its hourly price, and answers why the
// drill must stop when it reached a cap.
func (m *Module) accrue(ctx context.Context, t int64, run *runRow, tg drillTargetRow) string {
	if run.envKind(tg) != TargetCloud || run.StartedAt == nil || m.Ephemeral == nil {
		return ""
	}
	var monthly int64
	var cur string
	if run.DrillEnv != "" {
		if st, ok := m.Ephemeral.State(ctx, run.DrillEnv); ok && st.Monthly > 0 {
			monthly, cur = st.Monthly, st.Currency
		}
	}
	if monthly == 0 {
		// Before Cloud knows the server's price, the catalog's stands in;
		// unknown counts the whole cap, which stops the drill.
		var ok bool
		if monthly, cur, ok = m.Ephemeral.Price(ctx, run.envConnection(tg), tg.CloudType, tg.CloudLocation); !ok || monthly <= 0 {
			return "the price of its ephemeral server is not known, so its cost cannot be kept under the cap"
		}
	}
	cost := hourlyOf(monthly) * billedHours(m.now().Sub(*run.StartedAt))
	if cost > run.DrillCost {
		_, _ = m.DB.Exec(ctx, `UPDATE recovery_runs SET drill_cost=GREATEST(drill_cost,$3),drill_currency=$4 WHERE tenant_id=$1 AND id::text=$2`, t, run.ID, cost, cur)
		run.DrillCost, run.DrillCurrency = cost, cur
	}
	switch {
	case run.DrillCost >= tg.DrillCostCap:
		return fmt.Sprintf("its server cost %s so far, which reaches the target's cap of %s per drill", money(run.DrillCost, cur), money(tg.DrillCostCap, cur))
	case run.DrillCost+m.monthCost(ctx, t, tg.ID, run.ID) >= tg.MonthlyCostCap:
		return fmt.Sprintf("drills on the target cost %s this month, which reaches its cap of %s", money(run.DrillCost+m.monthCost(ctx, t, tg.ID, run.ID), cur), money(tg.MonthlyCostCap, cur))
	}
	return ""
}
