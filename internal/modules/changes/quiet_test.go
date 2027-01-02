package changes

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestParseQuiet(t *testing.T) {
	now := time.Date(2027, 4, 9, 12, 0, 0, 0, time.UTC)
	one := `{"id":"a","title":"Winter Relay","from":"2027-04-09T18:00:00Z","to":"2027-04-11T20:00:00Z"}`
	list, err := parseQuiet(json.RawMessage(`[`+one+`]`), now)
	if err != nil || len(list) != 1 || list[0].Now {
		t.Fatal(list, err)
	}
	if list, err = parseQuiet(json.RawMessage(`[]`), now); err != nil || len(list) != 0 {
		t.Fatal(list, err)
	}
	many := make([]string, maxQuiet+1)
	for i := range many {
		many[i] = strings.Replace(one, `"a"`, fmt.Sprintf(`"a%d"`, i), 1)
	}
	for name, raw := range map[string]string{
		"null": `null`, "an object": `{}`, "twice": `[` + one + `,` + one + `]`, "too many": `[` + strings.Join(many, ",") + `]`,
		"no id":      `[` + strings.Replace(one, `"a"`, `""`, 1) + `]`,
		"no title":   `[` + strings.Replace(one, `Winter Relay`, ` `, 1) + `]`,
		"backwards":  `[` + strings.Replace(one, `2027-04-11`, `2027-04-08`, 1) + `]`,
		"too long":   `[` + strings.Replace(one, `2027-04-11`, `2027-06-11`, 1) + `]`,
		"far ahead":  `[` + strings.ReplaceAll(one, `2027`, `2029`) + `]`,
		"not a time": `[` + strings.Replace(one, `2027-04-11T20:00:00Z`, `soon`, 1) + `]`,
	} {
		if _, err := parseQuiet(json.RawMessage(raw), now); err == nil {
			t.Errorf("%s is accepted", name)
		}
	}
}

func TestQuietWindow(t *testing.T) {
	at := func(d, h int) time.Time { return time.Date(2027, 4, d, h, 0, 0, 0, time.UTC) }
	rule := QuietRule{LeadMinutes: 120, HoldHours: 6}
	q := quietTime{From: at(9, 18), To: at(11, 20)}
	for _, c := range []struct {
		name     string
		live     bool
		now      time.Time
		from, to time.Time
		ok       bool
	}{
		{"ahead", false, at(9, 10), at(9, 16), at(11, 20), true},
		{"over", false, at(11, 20), at(9, 16), at(11, 20), false},
		{"on, as planned", true, at(10, 0), at(9, 16), at(11, 20), true},
		{"runs late", true, at(11, 21), at(9, 16), at(12, 4), true},
		{"starts early", true, at(9, 10), at(9, 10), at(11, 20), true},
	} {
		q.Now = c.live
		if from, to, ok := q.window(rule, c.now); !from.Equal(c.from) || !to.Equal(c.to) || ok != c.ok {
			t.Errorf("%s: %s to %s, %v", c.name, from, to, ok)
		}
	}
}
