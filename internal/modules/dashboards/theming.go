package dashboards

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Panel actions run an existing Action from a panel's button, as the
// viewer, after a confirmation that names it (docs/DASHBOARDS.md). The
// panel holds only a reference; running goes through the Actions API with
// the viewer's own rights. Public dashboards and snapshots never show them.

var actionIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

func checkActions(v any) error {
	if v == nil {
		return nil
	}
	list, ok := v.([]any)
	if !ok || len(list) > 10 {
		return errors.New("actions must be a list of up to 10 entries")
	}
	for _, it := range list {
		obj, ok := it.(map[string]any)
		if !ok {
			return errors.New("each action must be an object")
		}
		c := config(obj)
		if err := checkAll(c.allow("title", "action", "arguments", "target"), ignore(c.text("title", 100)), ignore(c.text("target", 200))); err != nil {
			return fmt.Errorf("action: %w", err)
		}
		id, _ := obj["action"].(string)
		if !actionIDPattern.MatchString(id) {
			return errors.New("each action names an Action by its ID")
		}
		if a, ok := obj["arguments"]; ok && a != nil {
			if _, ok := a.(map[string]any); !ok {
				return errors.New("action arguments must be an object")
			}
		}
	}
	return nil
}

// Colour overrides: palette names or #rrggbb. When a panel sets both its
// background and text colours, they must have WCAG AA contrast (4.5:1).

var hexColour = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

// paletteNames are the named colours the web palette resolves per theme.
var paletteNames = map[string]bool{"text": true, "red": true, "orange": true, "yellow": true, "green": true, "blue": true,
	"purple": true, "teal": true, "gray": true, "grey": true, "transparent": true}

func checkColour(field, s string) error {
	if s == "" || hexColour.MatchString(s) || paletteNames[strings.ToLower(s)] {
		return nil
	}
	return fmt.Errorf("%s must be a palette colour name or #rrggbb", field)
}

func checkStyle(v any) error {
	if v == nil {
		return nil
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return errors.New("style must be an object")
	}
	c := config(obj)
	if err := c.allow("background", "text", "border", "backgroundImage"); err != nil {
		return err
	}
	vals := map[string]string{}
	for _, k := range []string{"background", "text", "border"} {
		s, err := c.text(k, 20)
		if err != nil {
			return err
		}
		if err := checkColour("style."+k, s); err != nil {
			return err
		}
		vals[k] = s
	}
	// Backgrounds are a gradient keyword, not an address: no image loads.
	if s, err := c.text("backgroundImage", 40); err != nil {
		return err
	} else if s != "" && s != "gradient" && s != "none" {
		return errors.New("style.backgroundImage is gradient or none")
	}
	if hexColour.MatchString(vals["background"]) && hexColour.MatchString(vals["text"]) {
		if r := ContrastRatio(vals["background"], vals["text"]); r < 4.5 {
			return fmt.Errorf("the panel's text and background colours have contrast %.1f:1; at least 4.5:1 is needed", r)
		}
	}
	return nil
}

// ContrastRatio is the WCAG contrast ratio of two #rrggbb colours.
func ContrastRatio(a, b string) float64 {
	la, lb := luminance(a), luminance(b)
	if la < lb {
		la, lb = lb, la
	}
	return (la + 0.05) / (lb + 0.05)
}

func luminance(hex string) float64 {
	ch := func(i int) float64 {
		n, _ := strconv.ParseUint(hex[1+2*i:3+2*i], 16, 8)
		c := float64(n) / 255
		if c <= 0.03928 {
			return c / 12.92
		}
		return math.Pow((c+0.055)/1.055, 2.4)
	}
	return 0.2126*ch(0) + 0.7152*ch(1) + 0.0722*ch(2)
}

// checkPalette checks a dashboard's palette in its look: up to 12 series
// colours, each a palette name or #rrggbb, and the custom units.
func checkLook(look map[string]any) error {
	if look == nil {
		return nil
	}
	if v, ok := look["palette"]; ok && v != nil {
		list, ok := v.([]any)
		if !ok || len(list) > 12 {
			return errors.New("look.palette must be a list of up to 12 colours")
		}
		for _, it := range list {
			s, _ := it.(string)
			if s == "" || checkColour("look.palette", s) != nil || s == "transparent" {
				return errors.New("look.palette holds palette colour names or #rrggbb")
			}
		}
	}
	if v, ok := look["units"]; ok && v != nil {
		list, ok := v.([]any)
		if !ok || len(list) > 50 {
			return errors.New("look.units must be a list of up to 50 units")
		}
		for _, it := range list {
			u, ok := it.(map[string]any)
			if !ok {
				return errors.New("each custom unit must be an object")
			}
			if err := CheckCustomUnit(u); err != nil {
				return err
			}
		}
	}
	return nil
}

var unitIDPattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// CheckCustomUnit checks a custom unit: an ID, a name, and how values are
// shown: a fixed prefix or suffix, an optional scale factor, and steps
// (each a factor and a symbol, such as 1000 "k"). No code is accepted.
func CheckCustomUnit(u map[string]any) error {
	c := config(u)
	if err := c.allow("id", "name", "prefix", "suffix", "factor", "decimals", "steps"); err != nil {
		return err
	}
	id, _ := u["id"].(string)
	if !unitIDPattern.MatchString(id) {
		return errors.New("a custom unit's ID is lower-case letters, digits, - and _, up to 32")
	}
	if err := checkAll(ignore(c.text("name", 60)), ignore(c.text("prefix", 12)), ignore(c.text("suffix", 12)),
		ignore(c.number("decimals", 0, 10, 0))); err != nil {
		return err
	}
	if f, ok := u["factor"]; ok && f != nil {
		n, ok := f.(float64)
		if !ok || n == 0 || math.IsInf(n, 0) || math.IsNaN(n) {
			return errors.New("a custom unit's factor is a non-zero number")
		}
	}
	if s, ok := u["steps"]; ok && s != nil {
		list, ok := s.([]any)
		if !ok || len(list) > 10 {
			return errors.New("a custom unit has up to 10 steps")
		}
		for _, it := range list {
			st, ok := it.(map[string]any)
			if !ok {
				return errors.New("each step is {factor, symbol}")
			}
			if f, _ := st["factor"].(float64); f <= 0 {
				return errors.New("a step's factor is a positive number")
			}
			if sym, _ := st["symbol"].(string); len(sym) > 12 {
				return errors.New("a step's symbol holds up to 12 characters")
			}
		}
	}
	return nil
}

// checkQuickRanges checks a dashboard's own quick ranges for the time
// picker: up to 30 of {display, from, to}, in the picker's relative form.
func checkQuickRanges(v any) error {
	if v == nil {
		return nil
	}
	list, ok := v.([]any)
	if !ok || len(list) > 30 {
		return errors.New("quickRanges must be a list of up to 30 ranges")
	}
	for _, it := range list {
		obj, ok := it.(map[string]any)
		if !ok {
			return errors.New("each quick range is {display, from, to}")
		}
		c := config(obj)
		if err := c.allow("display", "from", "to"); err != nil {
			return err
		}
		for _, k := range []string{"display", "from", "to"} {
			s, err := c.text(k, 64)
			if err != nil {
				return err
			}
			if s == "" {
				return fmt.Errorf("each quick range needs %s", k)
			}
		}
	}
	return nil
}
