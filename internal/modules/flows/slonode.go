package flows

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
)

// --- Get SLO Status -----------------------------------------------------------

type sloNode struct{}

func (sloNode) Spec() NodeSpec {
	return NodeSpec{Type: "wmi.slo", Version: 1, Title: "Get SLO Status", Group: "wmi", Mode: "perItem", PerItem: true, Docs: "flow-nodes/get-slo-status.md",
		Description: "Reads an SLO's error budget: items go out on enough, low or unknown, with where the SLO stands.",
		Parameters: []ParamSpec{
			{Name: "slo", Label: "SLO", Type: "string", Required: true, Description: "Its ID or exact name."},
			{Name: "minimum", Label: "Budget needed", Type: "number", Default: 0, Description: "Percent of the error budget that must be left, 0 to 100."},
		}}
}
func (sloNode) Ports(*Node) ([]string, []string) {
	return mainHandle, []string{"enough", "low", "unknown"}
}
func (sloNode) Check(n *Node, problem func(string, ...any)) {
	required(n, problem, "slo", "say which SLO")
	if v, ok := num(n.Parameters["minimum"]); ok && (v < 0 || v > 100) {
		problem("the budget needed is 0 to 100 percent")
	}
}

type sloStatus struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	ServiceName string  `json:"serviceName"`
	Target      float64 `json:"target"`
	Standing    *struct {
		State            string              `json:"state"`
		Achieved         *float64            `json:"achieved"`
		BudgetRemaining  *float64            `json:"budgetRemaining"`
		RemainingMinutes *float64            `json:"remainingMinutes"`
		BurnRates        map[string]*float64 `json:"burnRates"`
		ExhaustsAt       *string             `json:"exhaustsAt"`
	} `json:"standing"`
}

func (sloNode) Run(ctx context.Context, c *NodeCall) ([][]Item, error) {
	r := c.r
	u, err := r.wmiActor(ctx)
	if err != nil {
		return nil, err
	}
	p, err := c.Params()
	if err != nil {
		return nil, err
	}
	which := strings.TrimSpace(str(p["slo"]))
	if which == "" {
		return nil, fmt.Errorf("say which SLO")
	}
	minimum, _ := num(p["minimum"])
	if minimum < 0 || minimum > 100 {
		return nil, fmt.Errorf("the budget needed is 0 to 100 percent")
	}
	var s sloStatus
	if _, e := uuid.Parse(which); e == nil {
		err = r.api(ctx, u, http.MethodGet, pathOf("api", "observe", "slos", which), nil, &s)
	} else {
		var list []sloStatus
		if err = r.api(ctx, u, http.MethodGet, "/api/observe/slos", nil, &list); err == nil {
			found := 0
			for _, x := range list {
				if x.Name == which {
					s, found = x, found+1
				}
			}
			switch {
			case found == 0:
				err = fmt.Errorf("no SLO is called %q", which)
			case found > 1:
				err = fmt.Errorf("%d SLOs are called %q; use the ID", found, which)
			}
		}
	}
	if err != nil {
		return nil, err
	}
	out := map[string]any{"id": s.ID, "name": s.Name, "service": s.ServiceName, "target": s.Target, "state": "unknown",
		"achieved": nil, "budgetRemaining": nil, "remainingMinutes": nil, "burnRate1h": nil, "exhaustsAt": nil}
	port := 2
	if st := s.Standing; st != nil {
		out["state"] = st.State
		for k, v := range map[string]*float64{"achieved": st.Achieved, "budgetRemaining": st.BudgetRemaining, "remainingMinutes": st.RemainingMinutes, "burnRate1h": st.BurnRates["1h"]} {
			if v != nil {
				out[k] = *v
			}
		}
		if st.ExhaustsAt != nil {
			out["exhaustsAt"] = *st.ExhaustsAt
		}
		if st.BudgetRemaining != nil {
			port = 1
			if *st.BudgetRemaining*100 > minimum {
				port = 0
			}
		}
	}
	item := cloneItem(c.input0()[0])
	item.JSON["slo"] = out
	res := [][]Item{{}, {}, {}}
	res[port] = []Item{item}
	return res, nil
}
