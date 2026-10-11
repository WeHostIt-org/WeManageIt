package triggers

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestSignV4 checks the signer against AWS's get-vanilla test vector.
func TestSignV4(t *testing.T) {
	req, _ := http.NewRequest("GET", "https://example.amazonaws.com/", nil)
	at, _ := time.Parse("20060102T150405Z", "20150830T123600Z")
	SignV4(req, nil, "service", "us-east-1", "AKIDEXAMPLE", "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", at)
	want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, Signature=5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"
	if got := req.Header.Get("Authorization"); got != want {
		t.Fatalf("got %s", got)
	}
}

func TestParseEmail(t *testing.T) {
	raw := strings.ReplaceAll(`From: "Ana" <ana@example.com>
To: orders@example.com
Subject: =?UTF-8?B?w5NyZGVy?= 42
Content-Type: multipart/mixed; boundary="b1"

--b1
Content-Type: multipart/alternative; boundary="b2"

--b2
Content-Type: text/plain; charset=utf-8
Content-Transfer-Encoding: quoted-printable

Hello =C3=A9t=C3=A9
--b2
Content-Type: text/html

<p>Hello</p>
--b2--
--b1
Content-Type: text/csv; name="items.csv"
Content-Disposition: attachment; filename="items.csv"
Content-Transfer-Encoding: base64

YSxiCjEs
Mgo=
--b1--
`, "\n", "\r\n")
	ev, err := parseEmail([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	att := ev["attachments"].([]any)
	if ev["subject"] != "Órder 42" || ev["text"] != "Hello été" || ev["html"] != "<p>Hello</p>" || len(att) != 1 {
		t.Fatalf("%+v", ev)
	}
	if a := att[0].(map[string]any); a["filename"] != "items.csv" || a["base64"] != "YSxiCjEsMgo=" || a["size"] != 8 {
		t.Fatalf("attachment %+v", a)
	}
}
