package grafana

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
)

// PaletteColour is one entry of the Graphite categorical palette that
// imported colours are mapped to (design §10.5, decision 8). The UI draws
// each name with its contrast-checked theme value; Hex is the reference
// used for nearest-colour matching.
type PaletteColour struct {
	Name string `json:"name"`
	Hex  string `json:"hex"`
}

// Palette is the fixed categorical set, in series order.
var Palette = []PaletteColour{
	{"blue", "#3B7DD8"},
	{"green", "#3A9E58"},
	{"yellow", "#E3B925"},
	{"orange", "#E9822F"},
	{"red", "#D93B42"},
	{"purple", "#8E5CCF"},
	{"teal", "#21A0A0"},
	{"gray", "#8A9099"},
}

// TextColour is the theme's text colour: near-black and near-white map to it.
const TextColour = "text"

// IsPaletteName reports whether c is already a palette name.
func IsPaletteName(c string) bool {
	if c == TextColour {
		return true
	}
	for _, p := range Palette {
		if p.Name == c {
			return true
		}
	}
	return false
}

// grafanaNamed is Grafana's named colour table (the classic visualization
// palette and its shades).
var grafanaNamed = map[string]string{
	"green": "#73BF69", "dark-green": "#37872D", "semi-dark-green": "#56A64B", "light-green": "#96D98D", "super-light-green": "#C8F2C2",
	"yellow": "#FADE2A", "dark-yellow": "#E0B400", "semi-dark-yellow": "#F2CC0C", "light-yellow": "#FFEE52", "super-light-yellow": "#FFF899",
	"red": "#F2495C", "dark-red": "#C4162A", "semi-dark-red": "#E02F44", "light-red": "#FF7383", "super-light-red": "#FFA6B0",
	"blue": "#5794F2", "dark-blue": "#1F60C4", "semi-dark-blue": "#3274D9", "light-blue": "#8AB8FF", "super-light-blue": "#C0D8FF",
	"orange": "#FF9830", "dark-orange": "#FA6400", "semi-dark-orange": "#FF780A", "light-orange": "#FFB357", "super-light-orange": "#FFCB7D",
	"purple": "#B877D9", "dark-purple": "#8F3BB8", "semi-dark-purple": "#A352CC", "light-purple": "#CA95E5", "super-light-purple": "#DEB6F2",
	// CSS names seen in dashboards.
	"white": "#FFFFFF", "black": "#000000", "gray": "#808080", "grey": "#808080", "darkgray": "#A9A9A9",
	"teal": "#008080", "cyan": "#00FFFF", "magenta": "#FF00FF", "pink": "#FFC0CB", "brown": "#A52A2A",
	"lime": "#00FF00", "navy": "#000080", "gold": "#FFD700", "violet": "#EE82EE", "indigo": "#4B0082",
}

type rgb struct{ r, g, b float64 }

// parseColour reads #rgb, #rgba, #rrggbb, #rrggbbaa, rgb(), rgba() and named
// colours. Fully transparent colours report ok=false, so they are left alone.
func parseColour(s string) (rgb, bool) {
	s = strings.ToLower(strings.TrimSpace(s))
	if hex, ok := grafanaNamed[s]; ok {
		s = strings.ToLower(hex)
	}
	if strings.HasPrefix(s, "#") {
		h := s[1:]
		if len(h) == 3 || len(h) == 4 {
			var b strings.Builder
			for _, c := range h {
				b.WriteRune(c)
				b.WriteRune(c)
			}
			h = b.String()
		}
		if len(h) != 6 && len(h) != 8 {
			return rgb{}, false
		}
		v, err := strconv.ParseUint(h, 16, 64)
		if err != nil {
			return rgb{}, false
		}
		if len(h) == 8 {
			if v&0xff == 0 {
				return rgb{}, false
			}
			v >>= 8
		}
		return rgb{float64(v >> 16 & 0xff), float64(v >> 8 & 0xff), float64(v & 0xff)}, true
	}
	for _, pre := range []string{"rgba(", "rgb("} {
		if strings.HasPrefix(s, pre) && strings.HasSuffix(s, ")") {
			parts := strings.Split(s[len(pre):len(s)-1], ",")
			if len(parts) < 3 {
				return rgb{}, false
			}
			var c [4]float64
			c[3] = 1
			for i := 0; i < len(parts) && i < 4; i++ {
				p := strings.TrimSpace(parts[i])
				pct := strings.HasSuffix(p, "%")
				f, err := strconv.ParseFloat(strings.TrimSuffix(p, "%"), 64)
				if err != nil {
					return rgb{}, false
				}
				if pct {
					if i == 3 {
						f /= 100
					} else {
						f = f * 255 / 100
					}
				}
				c[i] = f
			}
			if c[3] == 0 {
				return rgb{}, false
			}
			return rgb{c[0], c[1], c[2]}, true
		}
	}
	return rgb{}, false
}

type lab struct{ l, a, b float64 }

func (c rgb) lab() lab {
	lin := func(v float64) float64 {
		v /= 255
		if v <= 0.04045 {
			return v / 12.92
		}
		return math.Pow((v+0.055)/1.055, 2.4)
	}
	r, g, b := lin(c.r), lin(c.g), lin(c.b)
	x := (0.4124*r + 0.3576*g + 0.1805*b) / 0.95047
	y := 0.2126*r + 0.7152*g + 0.0722*b
	z := (0.0193*r + 0.1192*g + 0.9505*b) / 1.08883
	f := func(t float64) float64 {
		if t > 216.0/24389 {
			return math.Cbrt(t)
		}
		return (24389.0/27*t + 16) / 116
	}
	fx, fy, fz := f(x), f(y), f(z)
	return lab{116*fy - 16, 500 * (fx - fy), 200 * (fy - fz)}
}

var paletteLab = func() []lab {
	out := make([]lab, len(Palette))
	for i, p := range Palette {
		c, _ := parseColour(p.Hex)
		out[i] = c.lab()
	}
	return out
}()

// NearestPaletteColour maps any colour Grafana accepts to the nearest palette
// name (CIE Lab distance). Near-black and near-white greys map to "text".
// ok is false for values that are not colours ("transparent", "auto", "").
func NearestPaletteColour(c string) (string, bool) {
	if IsPaletteName(c) {
		return c, true
	}
	col, ok := parseColour(c)
	if !ok {
		return "", false
	}
	l := col.lab()
	chroma := math.Hypot(l.a, l.b)
	if chroma < 12 && (l.l > 90 || l.l < 15) {
		return TextColour, true
	}
	best, bestD := "", math.Inf(1)
	for i, p := range paletteLab {
		// Hue matters more than lightness for a categorical match, so the
		// lightness difference is weighted down.
		d := math.Sqrt(0.25*(l.l-p.l)*(l.l-p.l) + (l.a-p.a)*(l.a-p.a) + (l.b-p.b)*(l.b-p.b))
		if d < bestD {
			best, bestD = Palette[i].Name, d
		}
	}
	return best, true
}

// PaletteHex is a palette name's reference hex (for export to Grafana,
// which does not know "teal", "gray" or "text").
func PaletteHex(name string) string {
	for _, p := range Palette {
		if p.Name == name {
			return p.Hex
		}
	}
	return ""
}

// colourKeys are the JSON keys whose string values are colours in panel
// field config and options: thresholds steps and value mappings use
// "color", fixed colours "fixedColor", geomap styles "fixed", the heatmap
// opacity mode "fill", annotations "iconColor".
var colourKeys = map[string]bool{"color": true, "fixedColor": true, "fixed": true, "fill": true, "iconColor": true, "lineColor": true, "fillColor": true}

// mapColours rewrites every colour in v to the nearest palette entry and
// returns the changes as "old → new", sorted.
func mapColours(v any) (any, []string) {
	changes := map[string]string{}
	var walk func(v any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case map[string]any:
			for k, e := range x {
				if s, ok := e.(string); ok && colourKeys[k] {
					if n, ok := NearestPaletteColour(s); ok && n != s {
						x[k] = n
						changes[s] = n
					}
					continue
				}
				x[k] = walk(e)
			}
			return x
		case []any:
			for i, e := range x {
				x[i] = walk(e)
			}
			return x
		}
		return v
	}
	out := walk(v)
	list := make([]string, 0, len(changes))
	for from, to := range changes {
		list = append(list, fmt.Sprintf("%s → %s", from, to))
	}
	sort.Strings(list)
	return out, list
}
