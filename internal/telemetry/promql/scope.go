package promql

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"wemanageit/internal/telemetry/model"
)

// Scope limits what a query may read: the environments (by ID) and tenants
// it may see, and whether instance-level series (no environment) are in
// reach. It is applied to the parsed tree, so query text cannot widen it.
type Scope struct {
	// All skips the environment restriction (administrators).
	All          bool
	Environments []string
	Instance     bool
	// Tenants, when not nil, limits wmi_tenant to these values ("" is the
	// instance tenant).
	Tenants []string
}

// Matchers returns the matchers that enforce the scope.
func (s Scope) Matchers() []*Matcher {
	var ms []*Matcher
	if !s.All {
		vals := append([]string(nil), s.Environments...)
		sort.Strings(vals)
		var alts []string
		for _, v := range vals {
			alts = append(alts, regexp.QuoteMeta(v))
		}
		if s.Instance {
			alts = append(alts, "") // series with no environment
		}
		if len(alts) == 0 {
			// Matches nothing: no label value equals this.
			ms = append(ms, MustMatcher(MatchEqual, model.Environment, "\x00none"))
		} else {
			ms = append(ms, MustMatcher(MatchRegexp, model.Environment, strings.Join(alts, "|")))
		}
	}
	if s.Tenants != nil {
		var alts []string
		for _, t := range s.Tenants {
			alts = append(alts, regexp.QuoteMeta(t))
		}
		if len(alts) == 0 {
			ms = append(ms, MustMatcher(MatchEqual, model.Tenant, "\x00none"))
		} else {
			ms = append(ms, MustMatcher(MatchRegexp, model.Tenant, strings.Join(alts, "|")))
		}
	}
	return ms
}

// Restrict adds the scope's matchers to every selector of e, and refuses
// expressions that would rewrite reserved labels.
func Restrict(e Expr, s Scope) error {
	if err := CheckReserved(e); err != nil {
		return err
	}
	ms := s.Matchers()
	if len(ms) == 0 {
		return nil
	}
	for _, vs := range Selectors(e) {
		vs.Matchers = append(vs.Matchers, ms...)
	}
	return nil
}

// CheckReserved refuses label_replace, label_join and count_values that
// would write a reserved label.
func CheckReserved(e Expr) error {
	var err error
	Walk(e, func(n Expr) bool {
		switch x := n.(type) {
		case *Call:
			if (x.Func.Name == "label_replace" || x.Func.Name == "label_join") && len(x.Args) > 1 {
				if dst := strArg(x.Args[1]); model.Reserved(dst) {
					err = fmt.Errorf("%s() may not write the reserved label %s", x.Func.Name, dst)
					return false
				}
			}
		case *AggregateExpr:
			if x.Op == "count_values" && x.Param != nil {
				if l := strArg(x.Param); model.Reserved(l) {
					err = fmt.Errorf("count_values may not write the reserved label %s", l)
					return false
				}
			}
		}
		return true
	})
	return err
}
