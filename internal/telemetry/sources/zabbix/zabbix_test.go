package zabbix

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"wemanageit/internal/telemetry/model"
	"wemanageit/internal/telemetry/sources"
	"wemanageit/internal/telemetry/sources/internal/sourcetest"
)

const token = "zbx-token-0123456789"

type call struct {
	Method string         `json:"method"`
	Params map[string]any `json:"params"`
	auth   string
}

// fake is a Zabbix API: it records each call and answers from handlers.
type fake struct {
	t     *testing.T
	mu    sync.Mutex
	calls []call
	reply map[string]func(p map[string]any) any
}

func (f *fake) server(path string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != path {
			f.t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if ct := r.Header.Get("Content-Type"); ct != "application/json-rpc" {
			f.t.Errorf("content type %q", ct)
		}
		var body struct {
			JSONRPC string         `json:"jsonrpc"`
			Method  string         `json:"method"`
			Params  map[string]any `json:"params"`
			ID      any            `json:"id"`
			Auth    any            `json:"auth"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			f.t.Errorf("bad body: %v", err)
		}
		if body.JSONRPC != "2.0" || body.ID == nil || body.Auth != nil {
			f.t.Errorf("bad envelope %+v", body)
		}
		raw, _ := json.Marshal(body.Params)
		if strings.Contains(string(raw), token) {
			f.t.Error("the token travelled in the body")
		}
		f.mu.Lock()
		f.calls = append(f.calls, call{Method: body.Method, Params: body.Params, auth: r.Header.Get("Authorization")})
		f.mu.Unlock()
		h, ok := f.reply[body.Method]
		if !ok {
			_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": body.ID,
				"error": map[string]any{"code": -32602, "message": "Invalid params.", "data": "No permissions to call \"" + body.Method + "\"."}})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "result": h(body.Params), "id": body.ID})
	}))
}

func (f *fake) methods() []string {
	out := make([]string, len(f.calls))
	for i, c := range f.calls {
		out[i] = c.Method
	}
	return out
}

func (f *fake) find(method string) call {
	for _, c := range f.calls {
		if c.Method == method {
			return c
		}
	}
	f.t.Fatalf("no %s call in %v", method, f.methods())
	return call{}
}

func fixed(v string) func(map[string]any) any {
	return func(map[string]any) any {
		var out any
		if err := json.Unmarshal([]byte(v), &out); err != nil {
			panic(err)
		}
		return out
	}
}

func inventory() map[string]func(map[string]any) any {
	return map[string]func(map[string]any) any{
		"apiinfo.version": fixed(`"7.0.5"`),
		"hostgroup.get":   fixed(`[{"groupid":"2","name":"Linux servers"},{"groupid":"4","name":"Zabbix servers"},{"groupid":"7","name":"Databases"}]`),
		"host.get": fixed(`[{"hostid":"10084","host":"zabbix-server","name":"Zabbix server"},
			{"hostid":"10101","host":"web-01","name":"Web 01"},{"hostid":"10102","host":"web-02","name":"Web 02"}]`),
		"item.get": fixed(`[
			{"itemid":"1001","name":"CPU utilization","key_":"system.cpu.util","value_type":"0","units":"%","hostid":"10101","tags":[{"tag":"component","value":"cpu"}]},
			{"itemid":"1002","name":"CPU utilization","key_":"system.cpu.util","value_type":"0","units":"%","hostid":"10102","tags":[{"tag":"component","value":"cpu"}]},
			{"itemid":"1003","name":"Number of processes","key_":"proc.num","value_type":"3","units":"","hostid":"10101","tags":[{"tag":"component","value":"os"},{"tag":"Application","value":"OS"}]},
			{"itemid":"1004","name":"System name","key_":"system.uname","value_type":"1","units":"","hostid":"10101","tags":[]},
			{"itemid":"1005","name":"Memory used","key_":"vm.memory.size[used]","value_type":"3","units":"B","hostid":"10084","tags":[{"tag":"component","value":"memory"}]}]`),
		"history.get": func(p map[string]any) any {
			if p["history"] == 0.0 {
				return []any{
					map[string]any{"itemid": "1001", "clock": "1759316400", "value": "12.5", "ns": "250000000"},
					map[string]any{"itemid": "1002", "clock": "1759316400", "value": "40", "ns": "0"},
					map[string]any{"itemid": "1001", "clock": "1759316460", "value": "13.5", "ns": "0"},
				}
			}
			return []any{map[string]any{"itemid": "1003", "clock": "1759316400", "value": "212", "ns": "0"}}
		},
		"trend.get": fixed(`[{"itemid":"1001","clock":"1759312800","value_avg":"11.25"},{"itemid":"1003","clock":"1759312800","value_avg":"200.5"}]`),
	}
}

func open(t *testing.T, url string) sources.Source {
	return sourcetest.Open(t, sourcetest.Config("zabbix", url, nil, map[string]string{"apiToken": token}))
}

func TestHistoryWithRegexSelectors(t *testing.T) {
	f := &fake{t: t, reply: inventory()}
	srv := f.server("/zabbix/api_jsonrpc.php")
	defer srv.Close()
	s := open(t, srv.URL+"/zabbix/")
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{
		"group": "/^Linux/", "host": "/web-0[12]/", "item": "", "itemTag": "/^component: (cpu|os)$/",
	})))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.methods(), ","); got != "hostgroup.get,host.get,item.get,history.get,history.get" {
		t.Fatalf("method sequence %s", got)
	}
	for _, c := range f.calls {
		if c.auth != "Bearer "+token {
			t.Fatalf("%s without the bearer token: %q", c.Method, c.auth)
		}
	}
	if ids := f.find("host.get").Params["groupids"].([]any); len(ids) != 1 || ids[0] != "2" {
		t.Fatalf("groupids %v", ids)
	}
	it := f.find("item.get").Params
	if it["selectTags"] != "extend" || len(it["hostids"].([]any)) != 2 {
		t.Fatalf("item.get params %v", it)
	}
	h := f.calls[3].Params
	from, to := sourcetest.Range()
	if h["history"] != 0.0 || h["time_from"] != float64(from.Unix()) || h["time_till"] != float64(to.Unix()) || h["sortfield"] != "clock" || h["sortorder"] != "ASC" {
		t.Fatalf("history params %v", h)
	}
	if f.calls[4].Params["history"] != 3.0 {
		t.Fatal("unsigned items need their own history.get")
	}
	if len(frames) != 3 {
		t.Fatalf("want 3 frames, got %d", len(frames))
	}
	names := []string{}
	for _, fr := range frames {
		names = append(names, fr.Fields[1].Config["displayNameFromDS"].(string))
	}
	if strings.Join(names, "|") != "Web 01: CPU utilization|Web 01: Number of processes|Web 02: CPU utilization" {
		t.Fatal(names)
	}
	cpu := frames[0]
	if cpu.Meta.Type != "timeseries-multi" || cpu.Fields[0].Values[0] != int64(1759316400250) || cpu.Fields[1].Values[1] != 13.5 {
		t.Fatalf("frame %+v", cpu)
	}
	if cpu.Fields[1].Config["unit"] != "percent" || cpu.Fields[1].Labels["host"] != "Web 01" {
		t.Fatalf("field %+v", cpu.Fields[1])
	}
	if frames[1].Fields[1].Values[0] != 212.0 {
		t.Fatal(frames[1].Fields[1].Values)
	}
}

func TestTrendsByRangeAndPlainSelectors(t *testing.T) {
	f := &fake{t: t, reply: inventory()}
	srv := f.server("/api_jsonrpc.php")
	defer srv.Close()
	// The URL already names the endpoint.
	s := open(t, srv.URL+"/api_jsonrpc.php")
	to := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	req := sources.Request{From: to.Add(-30 * 24 * time.Hour), To: to, Queries: []sources.Query{sourcetest.Query("A", map[string]any{
		"group": "Linux servers", "host": "Web 01", "application": "OS", "item": "Number of processes", "useTrends": "auto"})}}
	frames, err := s.Query(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.methods(), ","); got != "hostgroup.get,host.get,item.get,trend.get" {
		t.Fatalf("method sequence %s", got)
	}
	tr := f.find("trend.get").Params
	if ids := tr["itemids"].([]any); len(ids) != 1 || ids[0] != "1003" {
		t.Fatalf("itemids %v", ids)
	}
	if len(frames) != 1 || frames[0].Fields[1].Values[0] != 200.5 || frames[0].Fields[0].Values[0] != int64(1759312800000) {
		t.Fatalf("frames %+v", frames)
	}
	if frames[0].Fields[1].Config["displayNameFromDS"] != "Web 01: Number of processes" {
		t.Fatal(frames[0].Fields[1].Config)
	}

	// A short range reads history unless trends are forced.
	f.calls = nil
	short := sourcetest.Request(sourcetest.Query("A", map[string]any{"host": "Web 01", "item": "CPU utilization", "useTrends": "always"}))
	if _, err := s.Query(context.Background(), short); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.methods(), ","); got != "host.get,item.get,trend.get" {
		t.Fatalf("method sequence %s", got)
	}
	f.calls = nil
	long := req
	long.Queries = []sources.Query{sourcetest.Query("A", map[string]any{"host": "Web 01", "item": "CPU utilization", "useTrends": "never"})}
	if _, err := s.Query(context.Background(), long); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.methods(), ","); got != "host.get,item.get,history.get" {
		t.Fatalf("method sequence %s", got)
	}
}

func TestNoMatchAndTooManyItems(t *testing.T) {
	reply := inventory()
	f := &fake{t: t, reply: reply}
	srv := f.server("/api_jsonrpc.php")
	defer srv.Close()
	s := open(t, srv.URL)
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"group": "Nope"})))
	if err != nil || len(frames) != 1 || len(frames[0].Fields) != 0 {
		t.Fatalf("%v %+v", err, frames)
	}
	if got := strings.Join(f.methods(), ","); got != "hostgroup.get" {
		t.Fatal(got)
	}
	many := make([]any, MaxItems+1)
	for i := range many {
		many[i] = map[string]any{"itemid": "9", "name": "x", "value_type": "0", "hostid": "10101"}
	}
	reply["item.get"] = func(map[string]any) any { return many }
	_, err = s.Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{})))
	if err == nil || !strings.Contains(err.Error(), "narrow") {
		t.Fatalf("want a narrowing error, got %v", err)
	}
}

func TestProblems(t *testing.T) {
	reply := inventory()
	reply["problem.get"] = fixed(`[
		{"eventid":"9002","source":"0","object":"0","objectid":"500","clock":"1759316000","ns":"0","r_eventid":"0","name":"High CPU on Web 01","acknowledged":"1","severity":"4","tags":[{"tag":"scope","value":"performance"},{"tag":"component","value":"cpu"}]},
		{"eventid":"9001","source":"0","object":"0","objectid":"501","clock":"1759315000","ns":"0","r_eventid":"9010","name":"Disk almost full","acknowledged":"0","severity":"2","tags":[]}]`)
	reply["trigger.get"] = fixed(`[{"triggerid":"500","description":"High CPU","hosts":[{"hostid":"10101","host":"web-01","name":"Web 01"}]},
		{"triggerid":"501","description":"Disk","hosts":[{"hostid":"10102","host":"web-02","name":"Web 02"}]}]`)
	f := &fake{t: t, reply: reply}
	srv := f.server("/api_jsonrpc.php")
	defer srv.Close()
	s := open(t, srv.URL)
	frames, err := s.Query(context.Background(), sourcetest.Request(sourcetest.Query("P", map[string]any{"mode": "problems", "group": "/servers$/"})))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.methods(), ","); got != "hostgroup.get,problem.get,trigger.get" {
		t.Fatal(got)
	}
	p := f.find("problem.get").Params
	if ids := p["groupids"].([]any); len(ids) != 2 || p["recent"] != true || p["limit"] != 1000.0 || p["sortorder"] != "DESC" || p["selectTags"] != "extend" {
		t.Fatalf("problem.get %v", p)
	}
	if tids := f.find("trigger.get").Params["triggerids"].([]any); len(tids) != 2 {
		t.Fatal(tids)
	}
	fr := frames[0]
	if fr.Meta.Type != "table" || strings.Join(sourcetest.Names(fr), ",") != "Time,Host,Problem,Severity,Status,Acknowledged,Tags,EventID" {
		t.Fatal(sourcetest.Names(fr))
	}
	row := func(i int) []any {
		out := []any{}
		for _, fd := range fr.Fields {
			out = append(out, fd.Values[i])
		}
		return out
	}
	r0, r1 := row(0), row(1)
	if r0[0] != int64(1759316000000) || r0[1] != "Web 01" || r0[3] != "High" || r0[4] != "problem" || r0[5] != true || r0[6] != "scope:performance, component:cpu" || r0[7] != "9002" {
		t.Fatalf("row 0 %v", r0)
	}
	if r1[3] != "Warning" || r1[4] != "resolved" || r1[5] != false || r1[1] != "Web 02" {
		t.Fatalf("row 1 %v", r1)
	}
	if sourcetest.Field(t, fr, "Acknowledged").Type != model.FieldBoolean {
		t.Fatal("acknowledged type")
	}
}

func TestRPCError(t *testing.T) {
	reply := inventory()
	delete(reply, "item.get")
	f := &fake{t: t, reply: reply}
	srv := f.server("/api_jsonrpc.php")
	defer srv.Close()
	_, err := open(t, srv.URL).Query(context.Background(), sourcetest.Request(sourcetest.Query("A", map[string]any{"host": "Web 01"})))
	if err == nil || !strings.Contains(err.Error(), `Invalid params.: No permissions to call "item.get".`) {
		t.Fatalf("got %v", err)
	}
}

func TestMetadata(t *testing.T) {
	f := &fake{t: t, reply: inventory()}
	srv := f.server("/api_jsonrpc.php")
	defer srv.Close()
	s := open(t, srv.URL)
	ctx := context.Background()
	groups, err := s.Metadata(ctx, sources.MetaRequest{What: "groups", Search: "servers"})
	if err != nil || strings.Join(groups, ",") != "Linux servers,Zabbix servers" {
		t.Fatal(groups, err)
	}
	hosts, err := s.Metadata(ctx, sources.MetaRequest{What: "hosts", Params: map[string]string{"group": "Linux servers"}})
	if err != nil || strings.Join(hosts, ",") != "Web 01,Web 02,Zabbix server" {
		t.Fatal(hosts, err)
	}
	items, err := s.Metadata(ctx, sources.MetaRequest{What: "items", Params: map[string]string{"host": "/^Web/"}})
	if err != nil || strings.Join(items, ",") != "CPU utilization,Number of processes" {
		t.Fatal(items, err)
	}
	tags, err := s.Metadata(ctx, sources.MetaRequest{What: "itemTags", Params: map[string]string{"host": "Web 01"}})
	if err != nil || strings.Join(tags, ",") != "Application: OS,component: cpu,component: os" {
		t.Fatal(tags, err)
	}
}

func TestHealth(t *testing.T) {
	reply := inventory()
	f := &fake{t: t, reply: reply}
	srv := f.server("/api_jsonrpc.php")
	defer srv.Close()
	s := open(t, srv.URL)
	if err := s.Health(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.methods(), ","); got != "apiinfo.version,hostgroup.get" {
		t.Fatal(got)
	}
	if f.calls[0].auth != "" {
		t.Fatal("apiinfo.version must not carry the Authorization header")
	}
	if f.calls[1].auth != "Bearer "+token || f.calls[1].Params["limit"] != 1.0 {
		t.Fatalf("%+v", f.calls[1])
	}
	reply["apiinfo.version"] = fixed(`"6.4.12"`)
	if err := s.Health(context.Background()); err == nil || !strings.Contains(err.Error(), "Zabbix 7.0 or later") {
		t.Fatalf("got %v", err)
	}
	reply["apiinfo.version"] = fixed(`"7.2.0"`)
	delete(reply, "hostgroup.get")
	if err := s.Health(context.Background()); err == nil || strings.Contains(err.Error(), token) {
		t.Fatalf("got %v", err)
	}
}

func TestMatcher(t *testing.T) {
	m, _ := NewMatcher("/^web-\\d+$/i")
	if !m.Match("WEB-12") || m.Match("db-1") {
		t.Fatal("regex")
	}
	m, _ = NewMatcher("Web 01")
	if !m.Match("Web 01") || m.Match("Web 011") {
		t.Fatal("exact")
	}
	if _, err := NewMatcher("/(/"); err == nil {
		t.Fatal("bad regex accepted")
	}
}

func TestRefusesPrivate(t *testing.T) {
	sourcetest.RefusesPrivate(t, sourcetest.Config("zabbix", "", nil, map[string]string{"apiToken": token}), func(ctx context.Context, s sources.Source) error {
		_, err := s.Query(ctx, sourcetest.Request(sourcetest.Query("A", map[string]any{"host": "x"})))
		return err
	})
}
