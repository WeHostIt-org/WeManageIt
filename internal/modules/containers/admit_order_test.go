package containers

import (
	"context"
	"errors"
	"io"
	"slices"
	"testing"

	"wemanageit/internal/modules/environments"
)

// TestEveryGateRuns: the vulnerability gate, the deploy policies and the
// supply chain rules are all asked, in this order, and each of them can
// refuse by itself.
func TestEveryGateRuns(t *testing.T) {
	for refuse, want := range map[string][]string{
		"":       {"gate", "rules", "supply"},
		"gate":   {"gate"},
		"rules":  {"gate", "rules"},
		"supply": {"gate", "rules", "supply"},
	} {
		asked := []string{}
		ask := func(who string) error {
			asked = append(asked, who)
			if who == refuse {
				return errors.New(who)
			}
			return nil
		}
		m := &Module{
			Gate: func(context.Context, environments.Environment, string, string, io.Writer) error { return ask("gate") },
			Rules: func(_ context.Context, _ environments.Environment, _ string, config map[string]any, _ io.Writer) error {
				if config["Image"] != "web:1" {
					t.Error("the policies did not get the configuration")
				}
				return ask("rules")
			},
			Admit: func(context.Context, environments.Environment, string, string, io.Writer) (string, error) {
				return "sha256:1", ask("supply")
			},
		}
		content, err := m.check(context.Background(), environments.Environment{}, "web", "web:1", map[string]any{"Image": "web:1"}, io.Discard)
		if !slices.Equal(asked, want) || (err != nil) != (refuse != "") || refuse == "" && content != "sha256:1" {
			t.Errorf("%q: asked %v, %q %v", refuse, asked, content, err)
		}
	}
}
