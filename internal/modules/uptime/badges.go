package uptime

import (
	"context"
	"fmt"
	"html"
	"math"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Badges are Uptime Kuma's: the same paths, query parameters, defaults and
// colours, drawn as shields.io-style SVG.

const (
	badgeNA          = "#999"
	badgeUp          = "#66c20a"
	badgeWarn        = "#eed202"
	badgeDown        = "#c2290a"
	badgePending     = "#f8a306"
	badgeMaintenance = "#1747f5"
	badgePing        = "blue"
)

var badgeKinds = []string{"status", "uptime", "ping", "avg-response", "cert-exp", "response"}

// Badge is a rendered badge's content.
type Badge struct {
	Label, Message    string
	Color, LabelColor string
	Style             string
}

var namedColors = map[string]string{
	"brightgreen": "#4c1", "green": "#97ca00", "yellow": "#dfb317", "yellowgreen": "#a4a61d", "orange": "#fe7d37", "red": "#e05d44",
	"blue": "#007ec6", "grey": "#555", "gray": "#555", "lightgrey": "#9f9f9f", "lightgray": "#9f9f9f", "success": "#4c1",
	"important": "#fe7d37", "critical": "#e05d44", "informational": "#007ec6", "inactive": "#9f9f9f",
}

var hexColor = regexp.MustCompile(`^#?([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

// badgeColor turns a colour parameter into #rgb or #rrggbb, or def.
func badgeColor(c, def string) string {
	c = strings.TrimSpace(c)
	if v, ok := namedColors[strings.ToLower(c)]; ok {
		return v
	}
	if hexColor.MatchString(c) {
		return "#" + strings.ToLower(strings.TrimPrefix(c, "#"))
	}
	if def == "" {
		return ""
	}
	return badgeColor(def, "")
}

// light reports whether a colour is light enough to need dark text.
func light(c string) bool {
	h := strings.TrimPrefix(c, "#")
	if len(h) == 3 {
		h = string([]byte{h[0], h[0], h[1], h[1], h[2], h[2]})
	}
	v, err := strconv.ParseUint(h, 16, 32)
	if err != nil || len(h) != 6 {
		return false
	}
	r, g, b := float64(v>>16&0xff), float64(v>>8&0xff), float64(v&0xff)
	return (r*299+g*587+b*114)/1000 >= 170
}

// percentageToColor is Kuma's colour for an uptime share: a hue from red
// (10°) to green (90°) at 90 % saturation and 40 % lightness.
func percentageToColor(p float64) string {
	h := (p*80 + 10) / 360
	s, l := 0.9, 0.4
	q := l * (1 + s)
	if l >= 0.5 {
		q = l + s - l*s
	}
	pp := 2*l - q
	conv := func(t float64) int {
		if t < 0 {
			t++
		}
		if t > 1 {
			t--
		}
		var v float64
		switch {
		case t < 1.0/6:
			v = pp + (q-pp)*6*t
		case t < 0.5:
			v = q
		case t < 2.0/3:
			v = pp + (q-pp)*(2.0/3-t)*6
		default:
			v = pp
		}
		return int(math.Round(v * 255))
	}
	return fmt.Sprintf("#%02x%02x%02x", conv(h+1.0/3), conv(h), conv(h-1.0/3))
}

// Character widths of Verdana at 11 px, which shields.io measures with.
var verdana = func() map[rune]float64 {
	w := map[rune]float64{' ': 3.87, '!': 4.33, '"': 5.05, '#': 9, '$': 6.99, '%': 11.84, '&': 7.99, '\'': 2.95, '(': 4.99, ')': 4.99,
		'*': 6.99, '+': 9, ',': 4, '-': 4.99, '.': 4, '/': 4.99, ':': 4.99, ';': 4.99, '<': 9, '=': 9, '>': 9, '?': 5.99, '@': 11,
		'[': 4.99, '\\': 4.99, ']': 4.99, '^': 9, '_': 6.99, '`': 6.99, '{': 6.98, '|': 4.99, '}': 6.98, '~': 9,
		'a': 6.61, 'b': 6.85, 'c': 5.73, 'd': 6.85, 'e': 6.55, 'f': 3.87, 'g': 6.85, 'h': 6.96, 'i': 3.02, 'j': 3.79, 'k': 6.51, 'l': 3.02,
		'm': 10.7, 'n': 6.96, 'o': 6.68, 'p': 6.85, 'q': 6.85, 'r': 4.69, 's': 5.73, 't': 4.33, 'u': 6.96, 'v': 6.51, 'w': 9, 'x': 6.51,
		'y': 6.51, 'z': 5.78, 'A': 7.52, 'B': 7.54, 'C': 7.68, 'D': 8.48, 'E': 6.96, 'F': 6.32, 'G': 8.53, 'H': 8.27, 'I': 4.62, 'J': 5,
		'K': 7.62, 'L': 6.12, 'M': 9.27, 'N': 8.23, 'O': 8.66, 'P': 6.63, 'Q': 8.66, 'R': 7.65, 'S': 7.52, 'T': 6.78, 'U': 8.05, 'V': 7.52,
		'W': 10.88, 'X': 7.54, 'Y': 6.77, 'Z': 7.54}
	for c := '0'; c <= '9'; c++ {
		w[c] = 6.99
	}
	return w
}()

// textWidth estimates a string's width in pixels at 11 px Verdana.
func textWidth(s string) float64 {
	var t float64
	for _, c := range s {
		switch v, ok := verdana[c]; {
		case ok:
			t += v
		case c >= 0x2E80:
			t += 11
		default:
			t += 7.5
		}
	}
	return t
}

func f1(v float64) string { return strconv.FormatFloat(math.Round(v*10)/10, 'f', -1, 64) }

// RenderBadge draws a badge in one of shields.io's styles: flat (default),
// flat-square, plastic, for-the-badge or social.
func RenderBadge(b Badge) string {
	if b.Color == "" {
		b.Color = badgeNA
	}
	if b.LabelColor == "" {
		b.LabelColor = "#555"
	}
	label, msg := b.Label, b.Message
	if b.Style == "for-the-badge" {
		label, msg = strings.ToUpper(label), strings.ToUpper(msg)
	}
	title := html.EscapeString(strings.TrimPrefix(label+": "+msg, ": "))
	esc := html.EscapeString
	h, pad, scale, size, spacing := 20.0, 5.0, 1.0, "11", ""
	switch b.Style {
	case "plastic":
		h = 18
	case "for-the-badge":
		h, pad, scale, size, spacing = 28, 9, 1.1, "10", ` letter-spacing="1"`
	}
	lw := 0.0
	if label != "" {
		lw = math.Round(textWidth(label)*scale + 2*pad)
	}
	mw := math.Round(textWidth(msg)*scale + 2*pad)
	w := lw + mw
	ty := f1(h/2 + 4)
	if b.Style == "plastic" {
		ty = "13"
	} else if b.Style == "for-the-badge" {
		ty = "18"
	}
	var s strings.Builder
	fmt.Fprintf(&s, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="%s" role="img" aria-label="%s"><title>%s</title>`, f1(w), f1(h), title, title)
	text := func(x float64, t, color string, bold bool) {
		weight := ""
		if bold {
			weight = ` font-weight="bold"`
		}
		ink, shadow := "#fff", "#010101"
		if light(color) {
			ink, shadow = "#333", "#ccc"
		}
		if b.Style == "flat" || b.Style == "plastic" || b.Style == "" {
			fmt.Fprintf(&s, `<text x="%s" y="%s" fill="%s" fill-opacity=".3"%s>%s</text>`, f1(x), f1(mustFloat(ty)+1), shadow, weight, esc(t))
		}
		fmt.Fprintf(&s, `<text x="%s" y="%s" fill="%s"%s>%s</text>`, f1(x), ty, ink, weight, esc(t))
	}
	if b.Style == "social" {
		lw = math.Round(textWidth(label) + 2*pad)
		if label == "" {
			lw = 0
		}
		mw = math.Round(textWidth(msg) + 2*pad)
		w = lw + mw + 1
		s.Reset()
		fmt.Fprintf(&s, `<svg xmlns="http://www.w3.org/2000/svg" width="%s" height="20" role="img" aria-label="%s"><title>%s</title>`, f1(w+1), title, title)
		s.WriteString(`<linearGradient id="a" x2="0" y2="100%"><stop offset="0" stop-color="#fcfcfc" stop-opacity="0"/><stop offset="1" stop-opacity=".1"/></linearGradient>`)
		if lw > 0 {
			fmt.Fprintf(&s, `<rect x=".5" y=".5" width="%s" height="19" rx="2" fill="#fcfcfc" stroke="#d5d5d5"/><rect x=".5" y=".5" width="%s" height="19" rx="2" fill="url(#a)"/>`, f1(lw), f1(lw))
		}
		fmt.Fprintf(&s, `<rect x="%s" y=".5" width="%s" height="19" rx="2" fill="#fafafa" stroke="#d5d5d5"/>`, f1(lw+1.5), f1(mw-1))
		s.WriteString(`<g text-anchor="middle" font-family="Helvetica Neue,Helvetica,Arial,sans-serif" font-size="11" fill="#333">`)
		if lw > 0 {
			fmt.Fprintf(&s, `<text x="%s" y="14" font-weight="bold">%s</text>`, f1(lw/2+0.5), esc(label))
		}
		fmt.Fprintf(&s, `<text x="%s" y="14">%s</text></g></svg>`, f1(lw+1.5+(mw-1)/2), esc(msg))
		return s.String()
	}
	switch b.Style {
	case "flat-square", "for-the-badge":
		fmt.Fprintf(&s, `<g shape-rendering="crispEdges"><rect width="%s" height="%s" fill="%s"/><rect x="%s" width="%s" height="%s" fill="%s"/></g>`,
			f1(lw), f1(h), b.LabelColor, f1(lw), f1(mw), f1(h), b.Color)
	case "plastic":
		fmt.Fprintf(&s, `<linearGradient id="s" x2="0" y2="100%%"><stop offset="0" stop-color="#fff" stop-opacity=".7"/><stop offset=".1" stop-color="#aaa" stop-opacity=".1"/><stop offset=".9" stop-color="#000" stop-opacity=".3"/><stop offset="1" stop-color="#000" stop-opacity=".5"/></linearGradient>`+
			`<clipPath id="r"><rect width="%s" height="%s" rx="4" fill="#fff"/></clipPath><g clip-path="url(#r)"><rect width="%s" height="%s" fill="%s"/><rect x="%s" width="%s" height="%s" fill="%s"/><rect width="%s" height="%s" fill="url(#s)"/></g>`,
			f1(w), f1(h), f1(lw), f1(h), b.LabelColor, f1(lw), f1(mw), f1(h), b.Color, f1(w), f1(h))
	default:
		fmt.Fprintf(&s, `<linearGradient id="s" x2="0" y2="100%%"><stop offset="0" stop-color="#bbb" stop-opacity=".1"/><stop offset="1" stop-opacity=".1"/></linearGradient>`+
			`<clipPath id="r"><rect width="%s" height="%s" rx="3" fill="#fff"/></clipPath><g clip-path="url(#r)"><rect width="%s" height="%s" fill="%s"/><rect x="%s" width="%s" height="%s" fill="%s"/><rect width="%s" height="%s" fill="url(#s)"/></g>`,
			f1(w), f1(h), f1(lw), f1(h), b.LabelColor, f1(lw), f1(mw), f1(h), b.Color, f1(w), f1(h))
	}
	fmt.Fprintf(&s, `<g text-anchor="middle" font-family="Verdana,Geneva,DejaVu Sans,sans-serif" text-rendering="geometricPrecision" font-size="%s"%s>`, size, spacing)
	if label != "" {
		text(lw/2, label, b.LabelColor, false)
	}
	text(lw+mw/2, msg, b.Color, b.Style == "for-the-badge")
	s.WriteString(`</g></svg>`)
	return s.String()
}

func mustFloat(s string) float64 {
	v, _ := strconv.ParseFloat(s, 64)
	return v
}

// filterAndJoin joins the non-empty parts, as Kuma does.
func filterAndJoin(parts ...string) string {
	var b strings.Builder
	for _, p := range parts {
		b.WriteString(p)
	}
	return b.String()
}

// badgeDuration reads a badge duration: hours (24, 720), or with a unit
// (24h, 30d, 1y). label is how Kuma's default labels show it.
func badgeDuration(s string, labelSuffix *string) (time.Duration, string, bool) {
	if s == "" {
		s = "24"
	}
	n, unit := s, "h"
	if last := s[len(s)-1]; last == 'h' || last == 'd' || last == 'y' {
		n, unit = s[:len(s)-1], string(last)
	}
	v, err := strconv.Atoi(n)
	if err != nil || v <= 0 {
		return 0, "", false
	}
	hours := map[string]int{"h": 1, "d": 24, "y": 24 * 365}[unit] * v
	if hours > 24*365*5 {
		return 0, "", false
	}
	label := s
	if unit == "h" && n == s {
		label = s + *labelSuffix
	} else if *labelSuffix != "h" {
		label = s + *labelSuffix
	}
	return time.Duration(hours) * time.Hour, label, true
}

// uptimeOver is a monitor's uptime and average response time over d,
// from minute, hour or day statistics.
func (m *Module) uptimeOver(ctx context.Context, id string, d time.Duration) (*float64, *float64) {
	period := "d"
	switch {
	case d <= 24*time.Hour:
		period = "m"
	case d <= 90*24*time.Hour:
		period = "h"
	}
	var up, down, lsum, ln *int64
	_ = m.DB.QueryRow(ctx, `SELECT sum(up),sum(down),sum(latency_sum),sum(latency_n) FROM uptime_stats WHERE monitor_id=$1 AND period=$2 AND bucket>$3`,
		id, period, m.now().Add(-d)).Scan(&up, &down, &lsum, &ln)
	var avg *float64
	if lsum != nil && ln != nil && *ln > 0 {
		a := float64(*lsum) / float64(*ln)
		avg = &a
	}
	return ratio(up, down), avg
}

// toPrecision is JavaScript's Number.prototype.toPrecision for 0–1000.
func toPrecision(v float64, digits int) string {
	if v == 0 {
		return strconv.FormatFloat(0, 'f', digits-1, 64)
	}
	whole := int(math.Floor(math.Log10(math.Abs(v)))) + 1
	return strconv.FormatFloat(v, 'f', max(0, digits-whole), 64)
}

func (m *Module) badge(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	id, kind := r.PathValue("id"), r.PathValue("kind")
	get := func(name, def string) string {
		if v, ok := q[name]; ok && len(v) > 0 {
			return v[0]
		}
		return def
	}
	has := func(name string) bool { _, ok := q[name]; return ok }
	valid := false
	for _, k := range badgeKinds {
		valid = valid || k == kind
	}
	h := publicHeaders("image/svg+xml; charset=utf-8", 60)
	h["Access-Control-Allow-Origin"] = "*"
	h["Cross-Origin-Resource-Policy"] = "cross-origin"
	h["Content-Security-Policy"] = "default-src 'none'; style-src 'unsafe-inline'; sandbox"
	if !valid || r.PathValue("duration") != "" && kind != "uptime" && kind != "ping" && kind != "avg-response" {
		h["Cache-Control"] = "no-store"
		write(w, r, 404, h, []byte(RenderBadge(Badge{Message: "Not found", Color: badgeNA, Style: get("style", "flat")})))
		return
	}
	style := get("style", "flat")
	switch style {
	case "flat", "flat-square", "plastic", "for-the-badge", "social":
	default:
		style = "flat"
	}
	b := Badge{Style: style, LabelColor: badgeColor(get("labelColor", ""), "")}
	ctx := r.Context()
	if !uuidPattern.MatchString(id) || !m.onPublishedPage(ctx, id) {
		// Kuma's answer for monitors that are not on a public page.
		b.Message, b.Color = "N/A", badgeNA
		write(w, r, 200, h, []byte(RenderBadge(b)))
		return
	}
	mon, err := m.one(ctx, id)
	if err != nil {
		b.Message, b.Color = "N/A", badgeNA
		write(w, r, 200, h, []byte(RenderBadge(b)))
		return
	}
	label, labelPrefix, prefix := get("label", ""), get("labelPrefix", ""), get("prefix", "")
	value := get("value", "")
	switch kind {
	case "status":
		b.Label = "Status"
		if has("label") {
			b.Label = label
		}
		state := map[string]int{"down": Down, "up": Up, "pending": Pending, "maintenance": Maintenance}
		s, ok := state[mon.State.Status]
		if !ok {
			s = -1
		}
		if v, err := strconv.Atoi(value); err == nil {
			s = v
		}
		switch s {
		case Up:
			b.Message, b.Color = get("upLabel", "Up"), badgeColor(get("upColor", ""), badgeUp)
		case Down:
			b.Message, b.Color = get("downLabel", "Down"), badgeColor(get("downColor", ""), badgeDown)
		case Pending:
			b.Message, b.Color = get("pendingLabel", "Pending"), badgeColor(get("pendingColor", ""), badgePending)
		case Maintenance:
			b.Message, b.Color = get("maintenanceLabel", "Maintenance"), badgeColor(get("maintenanceColor", ""), badgeMaintenance)
		default:
			b.Message, b.Color = "N/A", badgeNA
		}
	case "uptime", "ping", "avg-response":
		labelSuffix := get("labelSuffix", "h")
		d, dlabel, ok := badgeDuration(r.PathValue("duration"), &labelSuffix)
		if !ok {
			h["Cache-Control"] = "no-store"
			write(w, r, 400, h, []byte(RenderBadge(Badge{Message: "Bad duration", Color: badgeNA, Style: style})))
			return
		}
		up, avg := m.uptimeOver(ctx, id, d)
		if kind == "uptime" {
			if v, err := strconv.ParseFloat(value, 64); err == nil {
				up = &v
			}
			b.Label = filterAndJoin(labelPrefix, "Uptime ("+dlabel+")")
			if has("label") {
				b.Label = filterAndJoin(labelPrefix, label)
			}
			if up == nil {
				b.Message, b.Color = "N/A", badgeNA
				break
			}
			b.Message = filterAndJoin(prefix, toPrecision(*up*100, 4), get("suffix", "%"))
			b.Color = badgeColor(get("color", ""), percentageToColor(*up))
			break
		}
		if v, err := strconv.ParseFloat(value, 64); err == nil {
			avg = &v
		}
		def := "Avg. Ping (" + dlabel + ")"
		if kind == "avg-response" {
			def = "Avg. Response (" + dlabel + ")"
		}
		b.Label = filterAndJoin(labelPrefix, def)
		if has("label") {
			b.Label = filterAndJoin(labelPrefix, label)
		}
		if avg == nil {
			b.Message, b.Color = "N/A", badgeNA
			break
		}
		b.Message = filterAndJoin(prefix, strconv.Itoa(int(math.Round(*avg))), get("suffix", "ms"))
		b.Color = badgeColor(get("color", ""), badgePing)
	case "response":
		b.Label = filterAndJoin(labelPrefix, "Response", get("labelSuffix", ""))
		if has("label") {
			b.Label = filterAndJoin(labelPrefix, label, get("labelSuffix", ""))
		}
		ping := mon.State.LatencyMs
		if v, err := strconv.Atoi(value); err == nil {
			ping = &v
		}
		if ping == nil {
			b.Message, b.Color = "N/A", badgeNA
			break
		}
		b.Message = filterAndJoin(prefix, strconv.Itoa(*ping), get("suffix", "ms"))
		b.Color = badgeColor(get("color", ""), badgePing)
	case "cert-exp":
		b.Label = filterAndJoin(labelPrefix, "Cert Exp.", get("labelSuffix", ""))
		if has("label") {
			b.Label = filterAndJoin(labelPrefix, label, get("labelSuffix", ""))
		}
		c := mon.State.Cert
		days := 0
		known := c != nil && !c.NotAfter.IsZero() && c.Valid
		if known {
			days = certDays(c.NotAfter, m.now())
		}
		if v, err := strconv.Atoi(value); err == nil {
			days, known = v, true
		}
		if !known {
			b.Message, b.Color = "No/Bad Cert", badgeNA
			break
		}
		warnDays, err1 := strconv.Atoi(get("warnDays", "14"))
		downDays, err2 := strconv.Atoi(get("downDays", "7"))
		if err1 != nil {
			warnDays = 14
		}
		if err2 != nil {
			downDays = 7
		}
		b.Message = filterAndJoin(prefix, strconv.Itoa(days), get("suffix", " days"))
		switch {
		case days <= downDays:
			b.Color = badgeColor(get("downColor", ""), badgeDown)
		case days <= warnDays:
			b.Color = badgeColor(get("warnColor", ""), badgeWarn)
		default:
			b.Color = badgeColor(get("upColor", ""), badgeUp)
		}
	}
	write(w, r, 200, h, []byte(RenderBadge(b)))
}
