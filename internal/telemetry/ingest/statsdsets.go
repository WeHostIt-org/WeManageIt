package ingest

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// The gateway's StatsD receiver has no sets, so it relays what it gets to a
// second small container, Vector, which counts each set's different values
// over a flush interval and serves the counts for the gateway to read. The
// other types are dropped there: the gateway keeps them itself.

const (
	// setsMaxSeries and setsMaxValues bound what the counter remembers in
	// one flush interval, whatever a sender does.
	setsMaxSeries = 10_000
	setsMaxValues = 500_000
)

// setsScript counts sets. TEMPLATES holds {pattern, name, labels}, where a
// name or label value is a list of texts and capture numbers.
const setsScript = `
local sets, series, values = {}, 0, 0
local function expand(parts, caps)
  local out = {}
  for i, p in ipairs(parts) do
    if type(p) == "number" then out[i] = caps[p] or "" else out[i] = p end
  end
  return table.concat(out)
end
local function clean(name)
  name = name:gsub("[^%w_:]", "_"):gsub("_+", "_"):gsub("^_", ""):gsub("_$", "")
  if name == "" then return "_" end
  if name:match("^%d") then return "_" .. name end
  return name
end
local function map(name)
  for _, t in ipairs(TEMPLATES) do
    local caps = { name:match(t[1]) }
    if caps[1] ~= nil then
      local labels = {}
      for k, v in pairs(t[3]) do labels[k] = expand(v, caps) end
      return clean(expand(t[2], caps)), labels
    end
  end
  return clean(name), {}
end
function count(event, emit)
  local m = event.metric
  if m.set == nil then return end
  local name, labels = map(m.name)
  for k, v in pairs(m.tags or {}) do
    if type(v) == "string" and v ~= "" then labels[clean(k):gsub(":", "_")] = v end
  end
  local keys = {}
  for k in pairs(labels) do keys[#keys + 1] = k end
  table.sort(keys)
  local id = name
  for _, k in ipairs(keys) do id = id .. "\0" .. k .. "\0" .. labels[k] end
  local s = sets[id]
  if s == nil then
    if series >= MAX_SERIES then return end
    series = series + 1
    s = { name = name, labels = labels, seen = {}, n = 0 }
    sets[id] = s
  end
  for _, v in ipairs(m.set.values) do
    if s.seen[v] == nil and values < MAX_VALUES then
      s.seen[v] = true
      s.n = s.n + 1
      values = values + 1
    end
  end
end
function flush(emit)
  for _, s in pairs(sets) do
    emit({ metric = { name = s.name, tags = s.labels, kind = "absolute", gauge = { value = s.n } } })
  end
  sets, series, values = {}, 0, 0
end
`

var templateCapture = regexp.MustCompile(`\$\{(\d+)\}|\$(\d+)`)

// luaText quotes s for the script: every byte outside plain text is
// escaped, so a template can neither end the string nor the script, and $
// is not read by Vector's own variable expansion.
func luaText(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || strings.IndexByte(" _-:./^()[]*%", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, `\%03d`, c)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// luaParts splits a template's name or label value into texts and captures.
func luaParts(s string) string {
	var parts []string
	at := 0
	for _, m := range templateCapture.FindAllStringSubmatchIndex(s, -1) {
		if m[0] > at {
			parts = append(parts, luaText(s[at:m[0]]))
		}
		n := m[2:4]
		if n[0] < 0 {
			n = m[4:6]
		}
		i, _ := strconv.Atoi(s[n[0]:n[1]])
		parts = append(parts, strconv.Itoa(i))
		at = m[1]
	}
	if at < len(s) {
		parts = append(parts, luaText(s[at:]))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// luaPattern is a template's glob as a Lua pattern.
func luaPattern(glob string) string {
	var b strings.Builder
	b.WriteByte('^')
	for i := 0; i < len(glob); i++ {
		switch c := glob[i]; {
		case c == '*':
			b.WriteString("([^.]*)")
		case c == '.' || c == '-':
			b.WriteString("%" + string(c))
		default:
			b.WriteByte(c)
		}
	}
	b.WriteByte('$')
	return b.String()
}

// SetsConfig renders the set counter's configuration (Vector, TOML) for a
// listener's templates and flush interval: StatsD arrives on listen, the
// counts are served on web.
func SetsConfig(ts []Template, flushSeconds int, listen, web string) string {
	var t strings.Builder
	t.WriteString("{")
	for _, x := range ts {
		fmt.Fprintf(&t, "\n  { %s, %s, {", luaText(luaPattern(x.Match)), luaParts(x.Name))
		keys := make([]string, 0, len(x.Labels))
		for k := range x.Labels {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			fmt.Fprintf(&t, " [%s] = %s,", luaText(k), luaParts(x.Labels[k]))
		}
		t.WriteString(" } },")
	}
	t.WriteString("\n}")
	script := strings.NewReplacer("TEMPLATES", "templates", "MAX_SERIES", strconv.Itoa(setsMaxSeries), "MAX_VALUES", strconv.Itoa(setsMaxValues)).Replace(setsScript)
	// Vector reads $ in its configuration as a variable; $$ is a plain $.
	script = strings.ReplaceAll("local templates = "+t.String()+script, "$", "$$")
	return fmt.Sprintf(`[sources.statsd]
type = "statsd"
mode = "udp"
address = %q
sanitize = false

[transforms.sets]
type = "lua"
version = "2"
inputs = ["statsd"]
hooks.process = "count"
source = '''
%s'''

[[transforms.sets.timers]]
interval_seconds = %d
handler = "flush"

[sinks.counts]
type = "prometheus_exporter"
inputs = ["sets"]
address = %q
flush_period_secs = %d
`, listen, script, flushSeconds, web, 2*flushSeconds)
}
