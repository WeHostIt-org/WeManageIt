// Package sqlsource holds what the SQL data source kinds (PostgreSQL,
// MySQL / MariaDB, Microsoft SQL Server, ClickHouse, SQLite) share:
// Grafana's time macros for each dialect, the single statement check, the
// row limit and the conversion of rows to table and time series frames.
package sqlsource

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// Dialect is a SQL flavour.
type Dialect int

const (
	Postgres Dialect = iota
	MySQL
	MSSQL
	ClickHouse
	SQLite
)

func (d Dialect) String() string {
	switch d {
	case MySQL:
		return "mysql"
	case MSSQL:
		return "mssql"
	case ClickHouse:
		return "clickhouse"
	case SQLite:
		return "sqlite"
	}
	return "postgres"
}

// FillMode says how missing time buckets are filled.
type FillMode int

const (
	FillNone FillMode = iota
	FillNull
	FillPrevious
	FillValue
)

// Fill is the fill option of $__timeGroup / $__unixEpochGroup.
type Fill struct {
	Mode     FillMode
	Value    float64
	Interval time.Duration
}

// MacroContext is what macros expand against.
type MacroContext struct {
	Dialect  Dialect
	From, To time.Time
	// Interval is the panel interval ($__interval).
	Interval time.Duration
}

// Expansion is the result of Expand.
type Expansion struct {
	SQL  string
	Fill Fill
}

// Expand replaces the $__ macros in sql.
func Expand(sql string, mc MacroContext) (Expansion, error) {
	e := &expander{mc: mc}
	out, err := e.expand(sql)
	if err != nil {
		return Expansion{}, err
	}
	return Expansion{SQL: out, Fill: e.fill}, nil
}

type expander struct {
	mc   MacroContext
	fill Fill
}

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

func (e *expander) expand(s string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(s); {
		if !strings.HasPrefix(s[i:], "$__") {
			b.WriteByte(s[i])
			i++
			continue
		}
		j := i + 3
		for j < len(s) && isIdent(s[j]) {
			j++
		}
		name := s[i+3 : j]
		var args []string
		hasArgs := false
		end := j
		if j < len(s) && s[j] == '(' {
			close, err := matchParen(s, j)
			if err != nil {
				return "", fmt.Errorf("macro $__%s: %v", name, err)
			}
			hasArgs = true
			args = splitArgs(s[j+1 : close])
			end = close + 1
			for k, a := range args {
				x, err := e.expand(a)
				if err != nil {
					return "", err
				}
				args[k] = strings.TrimSpace(x)
			}
			if len(args) == 1 && args[0] == "" {
				args = nil
			}
		}
		out, err := e.macro(name, args, hasArgs)
		if err != nil {
			return "", err
		}
		b.WriteString(out)
		i = end
	}
	return b.String(), nil
}

// matchParen returns the index of the parenthesis closing the one at open,
// skipping quoted text.
func matchParen(s string, open int) (int, error) {
	depth := 0
	for i := open; i < len(s); i++ {
		switch c := s[i]; c {
		case '\'', '"', '`':
			k := i + 1
			for k < len(s) && s[k] != c {
				if s[k] == '\\' {
					k++
				}
				k++
			}
			i = k
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i, nil
			}
		}
	}
	return 0, fmt.Errorf("missing closing parenthesis")
}

// splitArgs splits on commas outside parentheses and quotes.
func splitArgs(s string) []string {
	var out []string
	depth, start := 0, 0
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\'', '"', '`':
			k := i + 1
			for k < len(s) && s[k] != c {
				if s[k] == '\\' {
					k++
				}
				k++
			}
			i = k
		case '(':
			depth++
		case ')':
			depth--
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

func (e *expander) need(name string, args []string, min, max int) error {
	if len(args) < min || len(args) > max {
		if min == max {
			return fmt.Errorf("macro $__%s needs %d argument(s), got %d", name, min, len(args))
		}
		return fmt.Errorf("macro $__%s needs %d to %d arguments, got %d", name, min, max, len(args))
	}
	return nil
}

func (e *expander) macro(name string, args []string, hasArgs bool) (string, error) {
	mc := e.mc
	from, to := mc.From.UTC(), mc.To.UTC()
	switch name {
	case "interval":
		return FormatInterval(mc.Interval), nil
	case "interval_ms":
		return strconv.FormatInt(mc.Interval.Milliseconds(), 10), nil
	case "timeFrom", "timeTo":
		if err := e.need(name, args, 0, 0); err != nil {
			return "", err
		}
		t := from
		if name == "timeTo" {
			t = to
		}
		return e.timeLiteral(t), nil
	case "unixEpochFrom":
		if err := e.need(name, args, 0, 0); err != nil {
			return "", err
		}
		return strconv.FormatInt(from.Unix(), 10), nil
	case "unixEpochTo":
		if err := e.need(name, args, 0, 0); err != nil {
			return "", err
		}
		return strconv.FormatInt(to.Unix(), 10), nil
	case "timeFilter":
		if err := e.need(name, args, 1, 1); err != nil {
			return "", err
		}
		switch mc.Dialect {
		case ClickHouse:
			return fmt.Sprintf("%s >= %s AND %s <= %s", args[0], e.timeLiteral(from), args[0], e.timeLiteral(to)), nil
		case SQLite:
			// datetime() reads ISO text and normalizes it, so text in either
			// "T" or space form compares correctly.
			return fmt.Sprintf("datetime(%s) BETWEEN %s AND %s", args[0], e.timeLiteral(from), e.timeLiteral(to)), nil
		}
		return fmt.Sprintf("%s BETWEEN %s AND %s", args[0], e.timeLiteral(from), e.timeLiteral(to)), nil
	case "timeFilter_ms", "dateFilter", "fromTime", "toTime", "fromTime_ms", "toTime_ms", "timeInterval", "timeInterval_ms", "interval_s", "dateTimeFilter":
		if mc.Dialect != ClickHouse {
			return "", fmt.Errorf("unknown macro $__%s", name)
		}
		return e.clickhouse(name, args)
	case "unixEpochGroupSeconds":
		// The SQLite plugin's form: $__unixEpochGroupSeconds(col, seconds).
		if err := e.need(name, args, 2, 3); err != nil {
			return "", err
		}
		return e.macro("unixEpochGroup", args, true)
	case "unixEpochFilter":
		if err := e.need(name, args, 1, 1); err != nil {
			return "", err
		}
		return fmt.Sprintf("%s >= %d AND %s <= %d", args[0], from.Unix(), args[0], to.Unix()), nil
	case "timeGroup", "timeGroupAlias", "unixEpochGroup", "unixEpochGroupAlias":
		if err := e.need(name, args, 2, 3); err != nil {
			return "", err
		}
		iv, err := ParseInterval(args[1])
		if err != nil {
			return "", fmt.Errorf("macro $__%s: %v", name, err)
		}
		secs := int64(math.Round(iv.Seconds()))
		if secs < 1 {
			secs = 1
		}
		if len(args) == 3 {
			f, err := parseFill(args[2])
			if err != nil {
				return "", fmt.Errorf("macro $__%s: %v", name, err)
			}
			f.Interval = time.Duration(secs) * time.Second
			e.fill = f
		}
		col := args[0]
		var out string
		epoch := strings.HasPrefix(name, "unixEpoch")
		switch {
		case epoch && mc.Dialect == MySQL:
			out = fmt.Sprintf("%s DIV %d * %d", col, secs, secs)
		case epoch && mc.Dialect == MSSQL:
			out = fmt.Sprintf("FLOOR(%s/%d)*%d", col, secs, secs)
		case epoch && mc.Dialect == ClickHouse:
			out = fmt.Sprintf("intDiv(%s, %d) * %d", col, secs, secs)
		case epoch && mc.Dialect == SQLite:
			out = fmt.Sprintf("(CAST(%s AS INTEGER) / %d) * %d", col, secs, secs)
		case epoch:
			out = fmt.Sprintf("floor(%s/%d)*%d", col, secs, secs)
		case mc.Dialect == MySQL:
			out = fmt.Sprintf("UNIX_TIMESTAMP(%s) DIV %d * %d", col, secs, secs)
		case mc.Dialect == MSSQL:
			out = fmt.Sprintf("FLOOR(DATEDIFF_BIG(second, '1970-01-01', %s)/%d)*%d", col, secs, secs)
		case mc.Dialect == ClickHouse:
			out = fmt.Sprintf("intDiv(toUInt32(%s), %d) * %d", col, secs, secs)
		case mc.Dialect == SQLite:
			out = fmt.Sprintf("(CAST(strftime('%%s', %s) AS INTEGER) / %d) * %d", col, secs, secs)
		default:
			out = fmt.Sprintf("floor(extract(epoch from %s)/%d)*%d", col, secs, secs)
		}
		if strings.HasSuffix(name, "Alias") {
			switch mc.Dialect {
			case MySQL, MSSQL, ClickHouse:
				out += " AS time"
			default:
				out += ` AS "time"`
			}
		}
		return out, nil
	}
	return "", fmt.Errorf("unknown macro $__%s", name)
}

// clickhouse expands the macros of ClickHouse's own Grafana plugin.
func (e *expander) clickhouse(name string, args []string) (string, error) {
	from, to := e.mc.From.UTC(), e.mc.To.UTC()
	secs := int64(math.Round(e.mc.Interval.Seconds()))
	if secs < 1 {
		secs = 1
	}
	ms := func(t time.Time) string {
		return "fromUnixTimestamp64Milli(" + strconv.FormatInt(t.UnixMilli(), 10) + ")"
	}
	switch name {
	case "fromTime", "toTime", "fromTime_ms", "toTime_ms", "interval_s":
		if err := e.need(name, args, 0, 0); err != nil {
			return "", err
		}
	default:
		if err := e.need(name, args, 1, 1); err != nil {
			return "", err
		}
	}
	switch name {
	case "fromTime":
		return e.timeLiteral(from), nil
	case "toTime":
		return e.timeLiteral(to), nil
	case "fromTime_ms":
		return ms(from), nil
	case "toTime_ms":
		return ms(to), nil
	case "interval_s":
		return strconv.FormatInt(secs, 10), nil
	case "timeFilter_ms":
		return fmt.Sprintf("%s >= %s AND %s <= %s", args[0], ms(from), args[0], ms(to)), nil
	case "dateFilter":
		return fmt.Sprintf("%s >= toDate('%s') AND %s <= toDate('%s')", args[0], from.Format("2006-01-02"), args[0], to.Format("2006-01-02")), nil
	case "dateTimeFilter":
		return fmt.Sprintf("(%s >= toDate('%s') AND %s <= toDate('%s')) AND (%s >= %s AND %s <= %s)", args[0], from.Format("2006-01-02"), args[0], to.Format("2006-01-02"),
			args[0], e.timeLiteral(from), args[0], e.timeLiteral(to)), nil
	case "timeInterval":
		return fmt.Sprintf("toStartOfInterval(toDateTime(%s), INTERVAL %d second)", args[0], secs), nil
	case "timeInterval_ms":
		return fmt.Sprintf("toStartOfInterval(toDateTime64(%s, 3), INTERVAL %d millisecond)", args[0], max(1, e.mc.Interval.Milliseconds())), nil
	}
	return "", fmt.Errorf("unknown macro $__%s", name)
}

func (e *expander) timeLiteral(t time.Time) string {
	switch e.mc.Dialect {
	case MySQL:
		return "FROM_UNIXTIME(" + strconv.FormatInt(t.Unix(), 10) + ")"
	case ClickHouse:
		return "toDateTime(" + strconv.FormatInt(t.Unix(), 10) + ")"
	case SQLite:
		return "'" + t.UTC().Format("2006-01-02 15:04:05") + "'"
	case MSSQL:
		return "'" + t.UTC().Format("2006-01-02T15:04:05.000Z") + "'"
	}
	return "'" + t.UTC().Format(time.RFC3339Nano) + "'"
}

func parseFill(s string) (Fill, error) {
	s = strings.TrimSpace(s)
	switch strings.ToLower(s) {
	case "null":
		return Fill{Mode: FillNull}, nil
	case "previous":
		return Fill{Mode: FillPrevious}, nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return Fill{}, fmt.Errorf("fill must be NULL, previous or a number, not %q", s)
	}
	return Fill{Mode: FillValue, Value: v}, nil
}

// ParseInterval reads an interval such as '5m', 5m, 30s, 1h, 1d, 500ms or
// a bare number of seconds.
func ParseInterval(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	s = strings.Trim(s, `'"`)
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, fmt.Errorf("the interval is empty")
	}
	if f, err := strconv.ParseFloat(s, 64); err == nil {
		if f <= 0 {
			return 0, fmt.Errorf("the interval must be positive")
		}
		return time.Duration(f * float64(time.Second)), nil
	}
	mult := map[string]time.Duration{"d": 24 * time.Hour, "w": 7 * 24 * time.Hour, "y": 365 * 24 * time.Hour}
	for suf, m := range mult {
		if strings.HasSuffix(s, suf) {
			n, err := strconv.ParseFloat(strings.TrimSuffix(s, suf), 64)
			if err == nil && n > 0 {
				return time.Duration(n * float64(m)), nil
			}
		}
	}
	d, err := time.ParseDuration(s)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%q is not a valid interval", s)
	}
	return d, nil
}

// FormatInterval renders a duration the way Grafana writes $__interval:
// 1h, 5m, 30s or 500ms.
func FormatInterval(d time.Duration) string {
	switch {
	case d <= 0:
		return "1s"
	case d%(24*time.Hour) == 0:
		return strconv.FormatInt(int64(d/(24*time.Hour)), 10) + "d"
	case d%time.Hour == 0:
		return strconv.FormatInt(int64(d/time.Hour), 10) + "h"
	case d%time.Minute == 0:
		return strconv.FormatInt(int64(d/time.Minute), 10) + "m"
	case d%time.Second == 0:
		return strconv.FormatInt(int64(d/time.Second), 10) + "s"
	}
	return strconv.FormatInt(d.Milliseconds(), 10) + "ms"
}
