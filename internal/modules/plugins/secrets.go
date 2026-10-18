package plugins

import (
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"
)

// Secrets (API 5): a handler returns {secret: {label, value}}, such as a
// new setup key or an OAuth client secret, and the browser shows it once
// with Copy. Core checks its shape and records that it was shown, never
// its value.

const maxSecret = 16 << 10

// checkSecret checks the secret in a handler's result, if any, and returns
// its label.
func checkSecret(raw json.RawMessage) (string, error) {
	var out map[string]json.RawMessage
	if json.Unmarshal(raw, &out) != nil || out["secret"] == nil || string(out["secret"]) == "null" {
		return "", nil
	}
	var s struct {
		Label string `json:"label"`
		Value string `json:"value"`
	}
	d := json.NewDecoder(strings.NewReader(string(out["secret"])))
	d.DisallowUnknownFields()
	if d.Decode(&s) != nil {
		return "", errors.New("The handler's secret must be {label, value}")
	}
	label := strings.Join(strings.Fields(s.Label), " ")
	switch {
	case label == "" || utf8.RuneCountInString(label) > 80:
		return "", errors.New("The handler's secret needs a label of up to 80 characters")
	case s.Value == "" || len(s.Value) > maxSecret:
		return "", errors.New("The handler's secret needs a value of up to 16 KiB")
	}
	return label, nil
}
