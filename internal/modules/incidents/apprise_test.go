package incidents

import (
	"strings"
	"testing"
)

func TestTargetHost(t *testing.T) {
	for in, want := range map[string]string{
		"matrix://ada:pw@matrix.example/!room":  "matrix.example",
		"signal://signal.example:8080/+1555":    "signal.example",
		"tgram://123456789:AAHtoken-x/456":      "123456789:AAHtoken-x",
		"discord://1234567890123456789/token":   "1234567890123456789",
		"json://[::1]:9000/hook":                "::1",
		"xml://u:p:q@10.0.0.5?x=1":              "10.0.0.5",
		"mailto://user:pass@gmail.com":          "gmail.com",
		"no scheme":                             "",
		"gotify://gotify.example/token#comment": "gotify.example",
	} {
		if got := targetHost(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

func TestNumericHost(t *testing.T) {
	for in, want := range map[string]string{
		"127.0.0.1": "127.0.0.1", "2130706433": "127.0.0.1", "0x7f.1": "127.0.0.1", "0177.0.0.1": "127.0.0.1",
		"169.254.43518": "169.254.169.254", "10.1": "10.0.0.1", "::1": "::1",
	} {
		if ip, ok := numericHost(in); !ok || ip.String() != want {
			t.Errorf("%s: %v %v, want %s", in, ip, ok, want)
		}
	}
	for _, in := range []string{"1234567890123456789", "matrix.example", "1.2.3.4.5", "256.1.1.1", "1.2.3.256", "08", "", "1..2"} {
		if ip, ok := numericHost(in); ok {
			t.Errorf("%s read as %v", in, ip)
		}
	}
}

func TestAppriseContactHintAndScrub(t *testing.T) {
	f := map[string]string{"url": "http://wmi:hunter2@apprise.internal:8000/notify/alerts", "targets": "matrix://ada:pw@m.example/!r", "tag": "oncall"}
	if h := hintOf("apprise", f); h != "apprise.internal:8000/…" {
		t.Errorf("hint %q", h)
	}
	d := destinationOf("apprise", f)
	if d.URL != f["url"] || d.Targets != f["targets"] || d.Tag != "oncall" {
		t.Errorf("destination %+v", d)
	}
	s := scrub("HTTP 424 Failed: matrix://ada:pw@m.example/!r, signal://s.example/+15550001 at http://wmi:hunter2@apprise.internal")
	if strings.Contains(s, "pw@") || strings.Contains(s, "hunter2") || strings.Contains(s, "15550001") || !strings.HasPrefix(s, "HTTP 424 Failed: ") {
		t.Errorf("scrubbed %q", s)
	}
}
