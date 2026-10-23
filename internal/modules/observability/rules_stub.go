package observability

import (
	"context"
	"net/http"
)

// Temporary until rules.go and evaluator.go land; delete this file then.
func (m *Module) registerRules(mux *http.ServeMux) {}

func (m *Module) evaluate(ctx context.Context) {}
