package costs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"regexp"
	"sort"
	"time"

	"wemanageit/internal/telemetry/guard"
)

// The ECB's euro reference rates: the daily file, and the last 90 days
// for the first read.
const (
	ecbDaily = "https://www.ecb.europa.eu/stats/eurofxref/eurofxref-daily.xml"
	ecb90    = "https://www.ecb.europa.eu/stats/eurofxref/eurofxref-hist-90d.xml"
)

var (
	ecbDay  = regexp.MustCompile(`<Cube\s+time=['"](\d{4}-\d{2}-\d{2})['"]\s*>`)
	ecbRate = regexp.MustCompile(`<Cube\s+currency=['"]([A-Z]{3})['"]\s+rate=['"]([0-9]+(?:\.[0-9]+)?)['"]\s*/>`)
)

// dayRates are one day's rates, units of each currency per euro.
type dayRates struct {
	Day   string
	Rates map[string]string
}

// parseECB reads the ECB's XML: <Cube time="…"> holding <Cube
// currency="USD" rate="1.08"/> per currency, one or many days.
func parseECB(xml string) ([]dayRates, error) {
	idx := ecbDay.FindAllStringSubmatchIndex(xml, -1)
	if len(idx) == 0 {
		return nil, errors.New("the rates feed named no day")
	}
	var out []dayRates
	for i, at := range idx {
		end := len(xml)
		if i+1 < len(idx) {
			end = idx[i+1][0]
		}
		d := dayRates{Day: xml[at[2]:at[3]], Rates: map[string]string{}}
		for _, m := range ecbRate.FindAllStringSubmatch(xml[at[1]:end], -1) {
			d.Rates[m[1]] = m[2]
		}
		if len(d.Rates) > 0 {
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return nil, errors.New("the rates feed listed no rates")
	}
	return out, nil
}

// fetchRates reads the ECB feed through the outbound guard (public
// addresses only) and stores the days not stored yet.
func (m *Module) fetchRates(ctx context.Context) error {
	var have int
	if err := m.DB.QueryRow(ctx, `SELECT count(DISTINCT day) FROM cost_rates`).Scan(&have); err != nil {
		return err
	}
	url := ecbDaily
	if have < 20 {
		url = ecb90
	}
	get := m.Get
	if get == nil {
		client := guard.Client(guard.Options{Timeout: 30 * time.Second})
		get = func(ctx context.Context, url string) (string, error) {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return "", err
			}
			res, err := client.Do(req)
			if err != nil {
				return "", err
			}
			defer res.Body.Close()
			if res.StatusCode != 200 {
				return "", fmt.Errorf("the rates feed answered %d", res.StatusCode)
			}
			b, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
			return string(b), err
		}
	}
	body, err := get(ctx, url)
	if err != nil {
		return err
	}
	days, err := parseECB(body)
	if err != nil {
		return err
	}
	for _, d := range days {
		for cur, rate := range d.Rates {
			if _, err := m.DB.Exec(ctx, `INSERT INTO cost_rates(day,currency,per_eur) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, d.Day, cur, rate); err != nil {
				return err
			}
		}
	}
	return nil
}

// Rates convert amounts into one currency for a month: units of each
// currency per euro, and what they are (ECB rates of a day, or a month's
// average).
type Rates struct {
	PerEUR map[string]*big.Rat
	Note   string
}

// Override is a rate an administrator set: PerEUR units of Currency per
// euro from From (a date) until a later override of the same currency.
type Override struct {
	Currency string `json:"currency"`
	PerEUR   string `json:"perEur"`
	From     string `json:"from"`
}

// ratesFor builds the rates of a month: a closed month's average of its
// daily rates, the current month's latest rates. Overrides replace ECB
// rates from their date.
func (m *Module) ratesFor(ctx context.Context, month time.Time, now time.Time, overrides []Override) (Rates, error) {
	start := month
	end := month.AddDate(0, 1, -1)
	current := !now.Before(start) && now.Before(month.AddDate(0, 1, 0))
	if current {
		end = now.UTC().Truncate(24 * time.Hour)
	}
	rows, err := m.DB.Query(ctx, `SELECT day::text,currency,per_eur::text FROM cost_rates WHERE day <= $1 AND day >= $2 ORDER BY day`,
		end, start.AddDate(0, 0, -40))
	if err != nil {
		return Rates{}, err
	}
	ecb := map[string]map[string]*big.Rat{} // day → currency → rate
	var days []string
	for rows.Next() {
		var day, cur, rate string
		if err := rows.Scan(&day, &cur, &rate); err != nil {
			rows.Close()
			return Rates{}, err
		}
		r, ok := new(big.Rat).SetString(rate)
		if !ok || r.Sign() <= 0 {
			continue
		}
		if ecb[day] == nil {
			ecb[day] = map[string]*big.Rat{}
			days = append(days, day)
		}
		ecb[day][cur] = r
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return Rates{}, err
	}
	// Without stored rates near the month (a fresh instance reading an old
	// month), the latest stored day stands in.
	if len(days) == 0 {
		var day string
		if err := m.DB.QueryRow(ctx, `SELECT COALESCE(max(day)::text,'') FROM cost_rates`).Scan(&day); err != nil {
			return Rates{}, err
		}
		if day != "" {
			r, err := m.DB.Query(ctx, `SELECT currency,per_eur::text FROM cost_rates WHERE day=$1`, day)
			if err != nil {
				return Rates{}, err
			}
			ecb[day] = map[string]*big.Rat{}
			for r.Next() {
				var cur, rate string
				if r.Scan(&cur, &rate) == nil {
					if v, ok := new(big.Rat).SetString(rate); ok && v.Sign() > 0 {
						ecb[day][cur] = v
					}
				}
			}
			r.Close()
			days = append(days, day)
		}
	}
	return resolveRates(ecb, days, overrides, start, end, current), nil
}

// resolveRates picks each currency's rate for every day from start to
// end (the last ECB day on or before it, or an override from its date),
// then averages them, or for the current month takes the last.
func resolveRates(ecb map[string]map[string]*big.Rat, days []string, overrides []Override, start, end time.Time, current bool) Rates {
	sort.Strings(days)
	ovs := append([]Override(nil), overrides...)
	sort.Slice(ovs, func(i, j int) bool { return ovs[i].From < ovs[j].From })
	at := func(day string) map[string]*big.Rat {
		out := map[string]*big.Rat{}
		i := sort.SearchStrings(days, day)
		if i < len(days) && days[i] == day {
			i++
		}
		if i > 0 {
			for c, r := range ecb[days[i-1]] {
				out[c] = r
			}
		} else if len(days) > 0 {
			for c, r := range ecb[days[0]] {
				out[c] = r
			}
		}
		for _, o := range ovs {
			if o.From <= day {
				if r, ok := new(big.Rat).SetString(o.PerEUR); ok && r.Sign() > 0 {
					out[o.Currency] = r
				}
			}
		}
		return out
	}
	out := Rates{PerEUR: map[string]*big.Rat{"EUR": big.NewRat(1, 1)}}
	if current {
		day := end.Format("2006-01-02")
		for c, r := range at(day) {
			out.PerEUR[c] = r
		}
		latest := ""
		for _, d := range days {
			if d <= day {
				latest = d
			}
		}
		out.Note = "ECB rates of " + latest
		if latest == "" {
			out.Note = "No ECB rates yet"
		}
		return out
	}
	sums, counts := map[string]*big.Rat{}, map[string]int64{}
	for d := start; !d.After(end); d = d.AddDate(0, 0, 1) {
		for c, r := range at(d.Format("2006-01-02")) {
			if sums[c] == nil {
				sums[c] = new(big.Rat)
			}
			sums[c].Add(sums[c], r)
			counts[c]++
		}
	}
	for c, s := range sums {
		out.PerEUR[c] = s.Quo(s, big.NewRat(counts[c], 1))
	}
	out.PerEUR["EUR"] = big.NewRat(1, 1)
	out.Note = "Average ECB rates of " + start.Format("January 2006")
	if len(days) == 0 {
		out.Note = "No ECB rates yet"
	}
	return out
}

// convert changes n micros of from into to; false when either currency
// has no rate.
func (r Rates) convert(n int64, from, to string) (int64, bool) {
	if from == to {
		return n, true
	}
	f, ok1 := r.PerEUR[from]
	t, ok2 := r.PerEUR[to]
	if !ok1 || !ok2 {
		return 0, false
	}
	return scaleMicros(n, t, f), true
}
