package readiness

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

func itoa(n int) string { return strconv.Itoa(n) }

// flowAnswers reads what a Flow check's run ended with:
//
//	{"results": {"<service id>": true, "<service id>": {"pass": false, "detail": "…"}}}
//
// The map may also be the result itself. Anything about another service, or
// of another shape, is left out: the service then reads as unknown. The
// detail is the Flow author's text, shown as plain text and cut short.
func flowAnswers(result json.RawMessage, services []Service) (map[string]Answer, error) {
	if len(result) > 4<<20 {
		return nil, errors.New("The Flow's result is too large")
	}
	var outer map[string]json.RawMessage
	if json.Unmarshal(result, &outer) != nil {
		return nil, errors.New("The Flow did not end with an object of results by service ID")
	}
	if inner, ok := outer["results"]; ok {
		outer = nil
		if json.Unmarshal(inner, &outer) != nil {
			return nil, errors.New("The Flow's results are not an object by service ID")
		}
	}
	out := map[string]Answer{}
	for _, s := range services {
		raw, ok := outer[s.Facts.ID]
		if !ok {
			continue
		}
		var pass bool
		var x struct {
			Pass   *bool  `json:"pass"`
			Detail string `json:"detail"`
		}
		if json.Unmarshal(raw, &pass) != nil {
			if json.Unmarshal(raw, &x) != nil || x.Pass == nil {
				continue
			}
			pass = *x.Pass
		}
		a := Answer{State: Fail, Detail: clip(strings.Join(strings.Fields(x.Detail), " "), 200)}
		if pass {
			a.State = Pass
		}
		if a.Detail == "" {
			a.Detail = map[bool]string{true: "The Flow answered pass", false: "The Flow answered fail"}[pass]
		}
		out[s.Facts.ID] = a
	}
	return out, nil
}
