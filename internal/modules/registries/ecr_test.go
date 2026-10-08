package registries

import (
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestSignV4MatchesAWSExample reproduces the IAM ListUsers example from the
// AWS Signature Version 4 documentation.
func TestSignV4MatchesAWSExample(t *testing.T) {
	r, _ := http.NewRequest("GET", "https://iam.amazonaws.com/?Action=ListUsers&Version=2010-05-08", nil)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded; charset=utf-8")
	signV4(r, nil, "AKIDEXAMPLE", "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "us-east-1", "iam", time.Date(2015, 8, 30, 12, 36, 0, 0, time.UTC))
	want := "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/20150830/us-east-1/iam/aws4_request, SignedHeaders=content-type;host;x-amz-date, Signature=5d672d79c15b13162d9279b0855cfba6789a8edb4c82c400e06b5924a6f2b5d7"
	if got := r.Header.Get("Authorization"); got != want {
		t.Fatalf("signature\n got %s\nwant %s", got, want)
	}
	if !strings.HasPrefix(r.Header.Get("X-Amz-Date"), "20150830T123600Z") {
		t.Fatal(r.Header.Get("X-Amz-Date"))
	}
}
