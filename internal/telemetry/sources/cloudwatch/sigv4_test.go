package cloudwatch

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// Vectors from AWS's published Signature Version 4 test suite.
func TestSignTestSuite(t *testing.T) {
	creds := Credentials{AccessKeyID: "AKIDEXAMPLE", SecretAccessKey: "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"}
	now := time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC)
	for _, tc := range []struct {
		name, url, sig string
	}{
		{"get-vanilla", "https://example.amazonaws.com/", "5fa00fa31553b73ebf1942676e86291e8372ff2a2260956d9b8aae1d763fbf31"},
		{"get-vanilla-query-order-key-case", "https://example.amazonaws.com/?Param2=value2&Param1=value1", "b97d918cfa904a5beff61c982a1b6f458b799221646efd99d3219ec94cdf2500"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, tc.url, nil)
			if err != nil {
				t.Fatal(err)
			}
			Sign(req, nil, creds, "us-east-1", "service", now)
			want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/service/aws4_request, SignedHeaders=host;x-amz-date, Signature=" + tc.sig
			if got := req.Header.Get("Authorization"); got != want {
				t.Fatalf("authorization\n got %s\nwant %s", got, want)
			}
			if req.Header.Get("X-Amz-Date") != "20150830T123600Z" {
				t.Fatal("X-Amz-Date not set")
			}
		})
	}
}

func TestSignSessionToken(t *testing.T) {
	req, _ := http.NewRequest(http.MethodPost, "https://monitoring.us-east-1.amazonaws.com/", strings.NewReader("{}"))
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	req.Header.Set("X-Amz-Target", "GraniteServiceVersion20100801.ListMetrics")
	req.Header.Set("Accept", "application/json")
	Sign(req, []byte("{}"), Credentials{AccessKeyID: "ASIA", SecretAccessKey: "s", SessionToken: "tok"}, "us-east-1", "monitoring", time.Now())
	if req.Header.Get("X-Amz-Security-Token") != "tok" {
		t.Fatal("session token header missing")
	}
	auth := req.Header.Get("Authorization")
	if !strings.Contains(auth, "SignedHeaders=content-type;host;x-amz-date;x-amz-security-token;x-amz-target,") {
		t.Fatalf("signed headers: %s", auth)
	}
}

func TestCanonicalQueryEncoding(t *testing.T) {
	got := canonicalQuery("b=a+b&a=%2F~x&a=1")
	if got != "a=%2F~x&a=1&b=a%20b" {
		t.Fatal(got)
	}
}
