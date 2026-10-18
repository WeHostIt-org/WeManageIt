package probe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func fakeRabbit(t *testing.T, status int, body string) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/health/checks/alarms/" {
			http.NotFound(w, r)
			return
		}
		if u, p, _ := r.BasicAuth(); u != "guest" || p != "pw-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			w.Write([]byte(`{"error":"not_authorized","reason":"Login failed"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestRabbitMQ(t *testing.T) {
	healthy := fakeRabbit(t, 200, `{"status":"ok"}`)
	alarmed := fakeRabbit(t, 503, `{"status":"failed","reason":"resource alarm(s) in effect: memory"}`)
	cases := []struct {
		name  string
		nodes []string
		pass  string
		up    bool
		msg   string
	}{
		{"first healthy", []string{healthy}, "pw-secret", true, healthy + ": OK"},
		{"second healthy", []string{alarmed, healthy + "/"}, "pw-secret", true, healthy + ": OK"},
		{"all alarmed", []string{alarmed}, "pw-secret", false, alarmed + ": HTTP 503: resource alarm(s) in effect: memory"},
		{"wrong password", []string{healthy}, "nope", false, healthy + ": HTTP 401: wrong username or password"},
		{"credentials in URL", []string{strings.Replace(healthy, "http://", "http://guest:pw-secret@", 1)}, "", true, healthy + ": OK"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := &Spec{Type: "rabbitmq", RabbitMQ: &RabbitMQ{Nodes: c.nodes, Username: "guest", Password: c.pass}, TimeoutMs: 3000}
			if c.pass == "" {
				s.RabbitMQ.Username = ""
			}
			if err := Validate(s); err != nil {
				t.Fatalf("Validate: %v", err)
			}
			r := Run(context.Background(), s, nil)
			if r.Up != c.up || r.Message != c.msg {
				t.Fatalf("got up=%v %q, want up=%v %q", r.Up, r.Message, c.up, c.msg)
			}
		})
	}
}

func TestRabbitMQValidate(t *testing.T) {
	for _, c := range []struct {
		rq   *RabbitMQ
		want string
	}{
		{nil, "at least one node"},
		{&RabbitMQ{Nodes: []string{"amqp://host"}}, "not an http(s) management API URL"},
		{&RabbitMQ{Nodes: []string{"https://host:15671"}}, ""},
	} {
		err := Validate(&Spec{Type: "rabbitmq", RabbitMQ: c.rq})
		if (err == nil) != (c.want == "") || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("Validate(%+v) = %v, want %q", c.rq, err, c.want)
		}
	}
}
