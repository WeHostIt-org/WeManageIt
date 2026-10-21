package alerts

import (
	"slices"
	"testing"
)

func TestKeptAcrossHosts(t *testing.T) {
	webhook := Destination{URL: "https://hooks.example.com/a", Secret: "s", Headers: map[string]string{"Authorization": "Bearer x"}}
	ntfy := Destination{URL: "https://ntfy.example.com/topic", Token: "tok"}
	telegram := Destination{Token: "123:abc", ChatID: "42"}
	email := Destination{Host: "smtp.example.com", Port: 587, Username: "u", Password: "pw"}
	matrix := Destination{Fields: map[string]string{"homeserverUrl": "https://matrix.example.org", "accessToken": "tok", "roomId": "!a"}}
	for _, c := range []struct {
		name     string
		kind     string
		old, in  Destination
		wantKept []string
	}{
		{"webhook same host", "webhook", webhook, Destination{URL: "https://hooks.example.com/b"}, nil},
		{"webhook url kept", "webhook", webhook, Destination{}, nil},
		{"webhook new host", "webhook", webhook, Destination{URL: "https://evil.example.net/"}, []string{"secret", "headers"}},
		{"webhook new host, secrets entered", "webhook", webhook, Destination{URL: "https://evil.example.net/", Secret: "n", Headers: map[string]string{"A": "b"}}, nil},
		{"ntfy new host", "ntfy", ntfy, Destination{URL: "https://evil.example.net/topic"}, []string{"token"}},
		{"ntfy same host", "ntfy", ntfy, Destination{URL: "https://ntfy.example.com/other"}, nil},
		{"telegram custom api", "telegram", telegram, Destination{ChatID: "42", URL: "https://evil.example.net"}, []string{"token"}},
		{"telegram unchanged", "telegram", telegram, Destination{ChatID: "43"}, nil},
		{"email new host", "email", email, Destination{Host: "smtp.evil.net", Port: 587, Username: "u"}, []string{"password"}},
		{"email same host", "email", email, Destination{Host: "SMTP.example.com", Port: 465, Username: "u"}, nil},
		{"matrix new homeserver", "matrix", matrix, Destination{Fields: map[string]string{"homeserverUrl": "https://evil.example.net", "roomId": "!a"}}, []string{"accessToken"}},
		{"matrix same homeserver", "matrix", matrix, Destination{Fields: map[string]string{"homeserverUrl": "https://matrix.example.org/", "roomId": "!b"}}, nil},
	} {
		if got := keptAcrossHosts(c.kind, c.old, c.in); !slices.Equal(got, c.wantKept) {
			t.Errorf("%s: kept %v, want %v", c.name, got, c.wantKept)
		}
	}
}
