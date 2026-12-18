package iac

import (
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
)

// A cost estimate is optional: when an environment asks for one and the
// runner image has infracost, the plan's container runs
// "infracost breakdown" on the plan's JSON, inside the same sandbox, and
// Core reads the result back (Infracost's JSON format, at most maxCostFile).
// Its pricing settings (an API key, or a self-hosted pricing endpoint) are
// the environment's own variables, so the container's network must reach
// them. Core keeps only totals and the costliest resources.

const (
	maxCostFile      = 4 << 20
	maxCostResources = 20
)

// CostEstimate is a plan's estimated monthly cost.
type CostEstimate struct {
	Currency string `json:"currency"`
	// Monthly is the cost after the plan, Past before it, Diff the change;
	// decimal strings as the estimate gave them.
	Monthly string `json:"monthly"`
	Past    string `json:"past"`
	Diff    string `json:"diff"`
	// Resources are the costliest resources after the plan.
	Resources []CostResource `json:"resources"`
	// Unsupported counts resources the estimate could not price.
	Unsupported int `json:"unsupported"`
}

// CostResource is one resource's estimated monthly cost.
type CostResource struct {
	Name    string `json:"name"`
	Monthly string `json:"monthly"`
}

// parseCost reads Infracost's JSON output.
func parseCost(b []byte) (*CostEstimate, error) {
	var in struct {
		Currency             string  `json:"currency"`
		TotalMonthlyCost     *string `json:"totalMonthlyCost"`
		PastTotalMonthlyCost *string `json:"pastTotalMonthlyCost"`
		DiffTotalMonthlyCost *string `json:"diffTotalMonthlyCost"`
		Projects             []struct {
			Breakdown *struct {
				Resources []struct {
					Name        string  `json:"name"`
					MonthlyCost *string `json:"monthlyCost"`
				} `json:"resources"`
			} `json:"breakdown"`
		} `json:"projects"`
		Summary struct {
			TotalUnsupportedResources *int `json:"totalUnsupportedResources"`
		} `json:"summary"`
	}
	if len(b) == 0 {
		return nil, errors.New("The cost estimate is empty")
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, errors.New("The cost estimate is not Infracost's JSON format")
	}
	if in.TotalMonthlyCost == nil {
		return nil, errors.New("The cost estimate has no total")
	}
	e := &CostEstimate{Currency: clip(strings.ToUpper(in.Currency), 8), Monthly: money(in.TotalMonthlyCost), Past: money(in.PastTotalMonthlyCost),
		Diff: money(in.DiffTotalMonthlyCost), Resources: []CostResource{}}
	if e.Currency == "" {
		e.Currency = "USD"
	}
	if in.Summary.TotalUnsupportedResources != nil {
		e.Unsupported = *in.Summary.TotalUnsupportedResources
	}
	type priced struct {
		CostResource
		v float64
	}
	var all []priced
	for _, p := range in.Projects {
		if p.Breakdown == nil {
			continue
		}
		for _, r := range p.Breakdown.Resources {
			c := money(r.MonthlyCost)
			v, err := strconv.ParseFloat(c, 64)
			if err != nil || v == 0 {
				continue
			}
			all = append(all, priced{CostResource{Name: clip(r.Name, 200), Monthly: c}, v})
			if len(all) > 5000 {
				break
			}
		}
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].v > all[j].v })
	for _, r := range all[:min(maxCostResources, len(all))] {
		e.Resources = append(e.Resources, r.CostResource)
	}
	return e, nil
}

// money keeps a decimal amount, rounded to cents; anything else is "0".
func money(s *string) string {
	if s == nil {
		return "0"
	}
	v, err := strconv.ParseFloat(strings.TrimSpace(*s), 64)
	if err != nil || v != v || v > 1e15 || v < -1e15 {
		return "0"
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}
