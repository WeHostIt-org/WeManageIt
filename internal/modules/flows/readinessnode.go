package flows

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

// --- Get Readiness ------------------------------------------------------------

type readinessNode struct{}

func (readinessNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.readiness", Version: 1, Title: "Get Readiness", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/get-readiness.md",
		Description: "Reads a service's readiness scorecard: items go out on ready, not ready or unknown, with the score, the level and what is missing.",
		Parameters: []ParamSpec{
			{Name: "service", Label: "Service", Type: "string", Required: true, Description: "Its ID or exact name."},
			{Name: "minimum", Label: "Score needed", Type: "number", Default: 0, Description: "0 to 100."},
			{Name: "level", Label: "Level needed", Type: "string", Description: "The name of a level; empty asks for none."},
		}}
}
func (readinessNode) Ports(*Node) ([]string, []string) {
	return mainHandle, []string{"ready", "notReady", "unknown"}
}
func (readinessNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "service", "say which service")
	if v, ok := num(n.Parameters["minimum"]); ok && (v < 0 || v > 100) {
		problem("the score needed is 0 to 100")
	}
}

type readinessCard struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	OwnerName   string  `json:"ownerName"`
	Tier        int     `json:"tier"`
	Score       int     `json:"score"`
	Rank        int     `json:"rank"`
	CollectedAt *string `json:"collectedAt"`
	Level       *struct {
		Name string `json:"name"`
	} `json:"level"`
	Checks []struct {
		Key   string `json:"key"`
		Name  string `json:"name"`
		State string `json:"state"`
	} `json:"checks"`
	Shortfalls []struct {
		Rule string `json:"rule"`
	} `json:"shortfalls"`
}

func (readinessNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	which := strings.TrimSpace(str(p["service"]))
	if which == "" {
		return nil, fmt.Errorf("say which service")
	}
	minimum, _ := num(p["minimum"])
	if minimum < 0 || minimum > 100 {
		return nil, fmt.Errorf("the score needed is 0 to 100")
	}
	rank := 0
	if level := strings.TrimSpace(str(p["level"])); level != "" {
		var catalog struct {
			Levels []struct {
				Name string `json:"name"`
			} `json:"levels"`
		}
		if err := r.api(ctx, u, http.MethodGet, "/api/readiness/checks", nil, &catalog); err != nil {
			return nil, err
		}
		for i, l := range catalog.Levels {
			if strings.EqualFold(l.Name, level) {
				rank = i + 1
			}
		}
		if rank == 0 {
			return nil, fmt.Errorf("no level is called %q", level)
		}
	}
	var s readinessCard
	if _, e := uuid.Parse(which); e == nil {
		err = r.api(ctx, u, http.MethodGet, pathOf("api", "readiness", "services", which), nil, &s)
	} else {
		var list []readinessCard
		if err = r.api(ctx, u, http.MethodGet, "/api/readiness/services", nil, &list); err == nil {
			found := 0
			for _, x := range list {
				if x.Name == which {
					s, found = x, found+1
				}
			}
			switch {
			case found == 0:
				err = fmt.Errorf("no service with a scorecard is called %q", which)
			case found > 1:
				err = fmt.Errorf("%d services are called %q; use the ID", found, which)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	missing, rules, applies := []any{}, []any{}, 0
	for _, x := range s.Checks {
		switch x.State {
		case "fail", "unknown":
			missing = append(missing, map[string]any{"key": x.Key, "name": x.Name, "state": x.State})
			applies++
		case "pass", "hidden":
			applies++
		}
	}
	for _, x := range s.Shortfalls {
		rules = append(rules, x.Rule)
	}
	out := map[string]any{"id": s.ID, "name": s.Name, "team": s.OwnerName, "tier": s.Tier, "score": s.Score, "level": nil, "missing": missing, "belowRules": rules, "collectedAt": nil}
	if s.Level != nil {
		out["level"] = s.Level.Name
	}
	if s.CollectedAt != nil {
		out["collectedAt"] = *s.CollectedAt
	}
	port := 2
	if s.CollectedAt != nil && applies > 0 {
		port = 1
		if float64(s.Score) >= minimum && s.Rank >= rank {
			port = 0
		}
	}
	item := cloneItem(c.input0()[0])
	item.JSON["readiness"] = out
	res := [][]Item{{}, {}, {}}
	res[port] = []Item{item}
	return res, nil
}
