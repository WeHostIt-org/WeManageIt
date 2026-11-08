package flows

import (
	"bytes"
	"io"
	"net/http"
	"testing"

	"wemanageit/internal/pluginkit"
)

// A cursor sent in the body keeps a JSON Content-Type the request set
// (DynamoDB's application/x-amz-json-1.0); any other becomes JSON.
func TestSendValueBodyKeepsJSONType(t *testing.T) {
	for set, want := range map[string]string{
		"application/x-amz-json-1.0": "application/x-amz-json-1.0",
		"":                           "application/json",
		"text/plain; charset=utf-8":  "application/json",
	} {
		body := []byte(`{"TableName":"t"}`)
		req, _ := http.NewRequest("POST", "https://dynamodb.us-east-1.amazonaws.com/", bytes.NewReader(body))
		req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(body)), nil }
		if set != "" {
			req.Header.Set("Content-Type", set)
		}
		if err := sendValue(req, &pluginkit.Send{In: "body", Name: "ExclusiveStartKey"}, "k1"); err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(req.Body)
		if req.Header.Get("Content-Type") != want || string(got) != `{"ExclusiveStartKey":"k1","TableName":"t"}` {
			t.Errorf("%q: sent %s as %q", set, got, req.Header.Get("Content-Type"))
		}
	}
}
