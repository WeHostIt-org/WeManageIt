package cloud

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Money is kept in micros (millionths) of a currency unit, as Cost does.

// parseMicros reads a decimal such as "4.5100" into micros.
func parseMicros(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 30 {
		return 0, errors.New("not an amount")
	}
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	whole, frac, _ := strings.Cut(s, ".")
	if whole == "" {
		whole = "0"
	}
	if len(frac) > 6 {
		frac = frac[:6]
	}
	frac += strings.Repeat("0", 6-len(frac))
	w, err := strconv.ParseInt(whole, 10, 64)
	if err != nil || w > 1e12 {
		return 0, errors.New("not an amount")
	}
	f, err := strconv.ParseInt(frac, 10, 64)
	if err != nil {
		return 0, errors.New("not an amount")
	}
	v := w*1_000_000 + f
	if neg {
		v = -v
	}
	return v, nil
}

// formatMicros writes micros with two decimals.
func formatMicros(v int64) string {
	neg := v < 0
	if neg {
		v = -v
	}
	cents := (v + 5000) / 10000
	s := fmt.Sprintf("%d.%02d", cents/100, cents%100)
	if neg {
		return "-" + s
	}
	return s
}

// formatSmall writes a unit price with four decimals.
func formatSmall(v int64) string {
	n := (v + 50) / 100
	return fmt.Sprintf("%d.%04d", n/10000, n%10000)
}
