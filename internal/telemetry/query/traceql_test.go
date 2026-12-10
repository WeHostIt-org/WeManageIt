package query

import (
	"encoding/json"
	"strings"
	"testing"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/pgstore"
	"wemanageit/internal/telemetry/traceql"
)

func TestTraceQLScopesToInventory(t *testing.T) {
	q, err := traceql.Parse(`{ resource.wmi_environment = "e1" && resource.compose_project = "shop" && resource.service.name = "web" && span.http.route = "/" }`)
	if err != nil {
		t.Fatal(err)
	}
	var s pgstore.TraceSearch
	ApplyHint(q.Hint(), &s)
	if s.Environment != "e1" || s.Service != "web" || s.Resource["compose_project"] != "shop" || len(s.Resource) != 1 || s.Attrs["http.route"] != "/" {
		t.Errorf("applied %+v", s)
	}
}

func TestTraceFrameCarriesServer(t *testing.T) {
	sp := model.Span{TraceID: "t", SpanID: "s", Service: "web", Resource: map[string]string{"service.name": "web"},
		Labels: model.Labels{{Name: model.Environment, Value: "e1"}}}
	f := TraceFrame("A", []model.Span{sp})
	b, _ := json.Marshal(f)
	if !strings.Contains(string(b), `{"key":"wmi_environment","value":"e1"}`) {
		t.Errorf("serviceTags lack the Server: %s", b)
	}
	if _, ok := sp.Resource[model.Environment]; ok {
		t.Error("the span's own resource was changed")
	}
}
