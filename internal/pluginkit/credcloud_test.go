package pluginkit

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"
)

func TestAWSScope(t *testing.T) {
	for host, want := range map[string][2]string{
		"dynamodb.eu-west-1.amazonaws.com":              {"dynamodb", "eu-west-1"},
		"my-bucket.s3.us-east-2.amazonaws.com":          {"s3", "us-east-2"},
		"s3.dualstack.ap-south-1.amazonaws.com":         {"s3", "ap-south-1"},
		"iam.amazonaws.com":                             {"iam", "us-east-1"},
		"sqs.us-gov-west-1.amazonaws.com:443":           {"sqs", "us-gov-west-1"},
		"abc123.execute-api.eu-central-1.amazonaws.com": {"execute-api", "eu-central-1"},
	} {
		if s, r := AWSScope(host); s != want[0] || r != want[1] {
			t.Errorf("%s: %s %s", host, s, r)
		}
	}
}

func TestAWSSigningKey(t *testing.T) {
	// AWS's documented derivation example (Signature Version 4, "Examples
	// of how to derive a signing key").
	got := hex.EncodeToString(awsSigningKey("wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY", "20150830", "us-east-1", "iam"))
	if got != "c4afb1cc5771d871763a393e44b703571b55cc28424d1a5e86da6ed3c154a4b9" {
		t.Fatalf("signing key %s", got)
	}
}

// awsWant is the Authorization a canonical request signs to.
func awsWant(canonical, scope, signed string, key []byte) string {
	toSign := "AWS4-HMAC-SHA256\n20270115T080910Z\n" + scope + "\n" + sha256Hex([]byte(canonical))
	return "AWS4-HMAC-SHA256 Credential=AKIDEXAMPLE/" + scope + ", SignedHeaders=" + signed + ", Signature=" + hex.EncodeToString(hmacSHA256(key, toSign))
}

func TestApplyCredentialAWS(t *testing.T) {
	now := time.Date(2027, 1, 15, 8, 9, 10, 0, time.UTC)
	secret := "wJalrXUtnFEMI/K7MDENG+bPxRfiCYEXAMPLEKEY"
	values := map[string]string{"keyId": "AKIDEXAMPLE", "secret": secret, "token": "session-token-value", "region": ""}
	auth := []Auth{{Type: "aws-sigv4", Sign: &Signing{AccessKeyID: "{keyId}", Key: "{secret}", Region: "{region}"}}}

	// DynamoDB: region and service from the host, a JSON body.
	body := `{"TableName":"t"}`
	req, _ := http.NewRequest("POST", "https://dynamodb.eu-west-1.amazonaws.com/", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/x-amz-json-1.0")
	req.Header.Set("X-Amz-Target", "DynamoDB_20120810.ListTables")
	if err := ApplyCredential(req, auth, values, Held{Now: now}); err != nil {
		t.Fatal(err)
	}
	hash := sha256Hex([]byte(body))
	canonical := "POST\n/\n\ncontent-type:application/x-amz-json-1.0\nhost:dynamodb.eu-west-1.amazonaws.com\nx-amz-content-sha256:" + hash +
		"\nx-amz-date:20270115T080910Z\nx-amz-target:DynamoDB_20120810.ListTables\n\ncontent-type;host;x-amz-content-sha256;x-amz-date;x-amz-target\n" + hash
	want := awsWant(canonical, "20270115/eu-west-1/dynamodb/aws4_request", "content-type;host;x-amz-content-sha256;x-amz-date;x-amz-target",
		awsSigningKey(secret, "20270115", "eu-west-1", "dynamodb"))
	if req.Header.Get("Authorization") != want {
		t.Fatalf("dynamodb:\n got %s\nwant %s", req.Header.Get("Authorization"), want)
	}

	// S3: a key with spaces and symbols is encoded once, the query in AWS's
	// encoding and order, with a session token; what is sent is what is
	// signed.
	values["token"] = "session-token-value"
	auth[0].Sign.SessionToken = "{token}"
	req, _ = http.NewRequest("GET", "https://my-bucket.s3.us-east-2.amazonaws.com/a%20key+(1).txt?prefix=a+b&list-type=2", nil)
	if err := ApplyCredential(req, auth, values, Held{Now: now}); err != nil {
		t.Fatal(err)
	}
	empty := sha256Hex(nil)
	if req.URL.EscapedPath() != "/a%20key%2B%281%29.txt" || req.URL.RawQuery != "list-type=2&prefix=a%20b" || req.Header.Get("X-Amz-Security-Token") != "session-token-value" {
		t.Fatalf("s3 request: %s %s", req.URL.EscapedPath(), req.URL.RawQuery)
	}
	canonical = "GET\n/a%20key%2B%281%29.txt\nlist-type=2&prefix=a%20b\nhost:my-bucket.s3.us-east-2.amazonaws.com\nx-amz-content-sha256:" + empty +
		"\nx-amz-date:20270115T080910Z\nx-amz-security-token:session-token-value\n\nhost;x-amz-content-sha256;x-amz-date;x-amz-security-token\n" + empty
	want = awsWant(canonical, "20270115/us-east-2/s3/aws4_request", "host;x-amz-content-sha256;x-amz-date;x-amz-security-token",
		awsSigningKey(secret, "20270115", "us-east-2", "s3"))
	if req.Header.Get("Authorization") != want {
		t.Fatalf("s3:\n got %s\nwant %s", req.Header.Get("Authorization"), want)
	}

	// Other services encode the path twice; a region from the Credential
	// wins over the host's.
	values["region"] = "ap-southeast-2"
	auth[0].Sign.SessionToken = ""
	auth[0].Sign.Service = "execute-api"
	req, _ = http.NewRequest("GET", "https://abc.example.com/a b", nil)
	if err := ApplyCredential(req, auth, values, Held{Now: now}); err != nil {
		t.Fatal(err)
	}
	canonical = "GET\n/a%2520b\n\nhost:abc.example.com\nx-amz-content-sha256:" + empty + "\nx-amz-date:20270115T080910Z\n\nhost;x-amz-content-sha256;x-amz-date\n" + empty
	want = awsWant(canonical, "20270115/ap-southeast-2/execute-api/aws4_request", "host;x-amz-content-sha256;x-amz-date",
		awsSigningKey(secret, "20270115", "ap-southeast-2", "execute-api"))
	if req.Header.Get("Authorization") != want {
		t.Fatalf("execute-api:\n got %s\nwant %s", req.Header.Get("Authorization"), want)
	}
	auth[0].Sign.Service, values["region"] = "", ""
	req, _ = http.NewRequest("GET", "https://abc.example.com/", nil)
	if err := ApplyCredential(req, auth, values, Held{Now: now}); err == nil || strings.Contains(err.Error(), secret) {
		t.Fatalf("no region or service: %v", err)
	}
}

func TestApplyCredentialAzure(t *testing.T) {
	now := time.Date(2027, 1, 15, 8, 9, 10, 0, time.UTC)
	date := "Fri, 15 Jan 2027 08:09:10 GMT"
	key := base64.StdEncoding.EncodeToString([]byte("azure-account-key"))
	values := map[string]string{"account": "acme", "key": key}
	sig := func(s string) string {
		return base64.StdEncoding.EncodeToString(hmacSHA256([]byte("azure-account-key"), s))
	}

	// Blob storage: Shared Key over the headers, x-ms-* and the resource.
	req, _ := http.NewRequest("PUT", "https://acme.blob.core.windows.net/box/a%20b.txt?comp=metadata&Timeout=30", strings.NewReader("hello"))
	req.Header.Set("Content-Type", "text/plain")
	req.Header.Set("x-ms-meta-Owner", "  kyle  ")
	if err := ApplyCredential(req, []Auth{{Type: "azure-shared-key", Sign: &Signing{Account: "{account}", Key: "{key}"}}}, values, Held{Now: now}); err != nil {
		t.Fatal(err)
	}
	toSign := "PUT\n\n\n5\n\ntext/plain\n\n\n\n\n\n\nx-ms-date:" + date + "\nx-ms-meta-owner:kyle\nx-ms-version:2023-11-03\n/acme/box/a%20b.txt\ncomp:metadata\ntimeout:30"
	if req.Header.Get("Authorization") != "SharedKey acme:"+sig(toSign) || req.Header.Get("x-ms-date") != date {
		t.Fatalf("storage: %s", req.Header.Get("Authorization"))
	}

	// Tables: the short form, with comp only.
	req, _ = http.NewRequest("GET", "https://acme.table.core.windows.net/Tables?comp=list&$top=5", nil)
	if err := ApplyCredential(req, []Auth{{Type: "azure-shared-key", Sign: &Signing{Account: "{account}", Key: "{key}", Variant: "table"}}}, values, Held{Now: now}); err != nil {
		t.Fatal(err)
	}
	if want := "SharedKey acme:" + sig("GET\n\n\n"+date+"\n/acme/Tables?comp=list"); req.Header.Get("Authorization") != want || req.Header.Get("x-ms-version") != "2019-02-02" {
		t.Fatalf("table: %s", req.Header.Get("Authorization"))
	}

	// Cosmos DB: Microsoft's documented example (GET dbs/ToDoList).
	cosmosKey := "dsZQi3KtZmCv1ljt3VNWNm7sQUF1y5rJfC6kv5JiwvW0EndXdDku/dkKBp8/ufDToSxLzR4y+O/0H/t4bQtVNw=="
	req, _ = http.NewRequest("GET", "https://acme.documents.azure.com/dbs/ToDoList", nil)
	when := time.Date(2017, 4, 27, 0, 51, 12, 0, time.UTC)
	if err := ApplyCredential(req, []Auth{{Type: "azure-shared-key", Sign: &Signing{Key: "{key}", Variant: "cosmos"}}}, map[string]string{"key": cosmosKey}, Held{Now: when}); err != nil {
		t.Fatal(err)
	}
	if got, _ := url.QueryUnescape(req.Header.Get("Authorization")); got != "type=master&ver=1.0&sig=c09PEVJrgp2uQRkr934kFbTqhByc7TVr3OHyqlu+c+c=" {
		t.Fatalf("cosmos: %s", got)
	}
	if ApplyCredential(req, []Auth{{Type: "azure-shared-key", Sign: &Signing{Account: "{account}", Key: "{bad}"}}}, map[string]string{"account": "acme", "bad": "not base64!"}, Held{}) == nil {
		t.Fatal("a key that is not base64")
	}
}

func TestApplyCredentialSnowflake(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	rk, _ := rsa.GenerateKey(rand.Reader, 2048)
	der, _ := x509.MarshalPKCS8PrivateKey(rk)
	keyPEM := string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
	req, _ := http.NewRequest("POST", "https://xy12345.us-east-1.snowflakecomputing.com/api/v2/statements", strings.NewReader("{}"))
	err := ApplyCredential(req, []Auth{{Type: "snowflake-jwt", Sign: &Signing{Account: "{account}", User: "{user}", Key: "{key}"}}},
		map[string]string{"account": "xy12345.us-east-1", "user": "etl_user", "key": keyPEM}, Held{Now: now})
	if err != nil || req.Header.Get("X-Snowflake-Authorization-Token-Type") != "KEYPAIR_JWT" {
		t.Fatalf("snowflake: %v", err)
	}
	token, _ := strings.CutPrefix(req.Header.Get("Authorization"), "Bearer ")
	_, claims := verifyJWT(t, token, jose.RS256, &rk.PublicKey)
	pub, _ := x509.MarshalPKIXPublicKey(&rk.PublicKey)
	sum := sha256.Sum256(pub)
	if claims["iss"] != "XY12345.ETL_USER.SHA256:"+base64.StdEncoding.EncodeToString(sum[:]) || claims["sub"] != "XY12345.ETL_USER" || claims["exp"] != float64(now.Unix()+300) {
		t.Fatalf("claims %v", claims)
	}
}

func TestCloudSigningProblems(t *testing.T) {
	fields := []any{textField("keyId"), secretField("secret"), textField("region"), textField("account"), secretField("key")}
	with := func(auth ...any) func(map[string]any) { return credWith(fields, nil, auth) }
	for name, a := range map[string]map[string]any{
		"aws":       {"type": "aws-sigv4", "sign": map[string]any{"accessKeyId": "{keyId}", "key": "{secret}", "region": "{region}"}},
		"azure":     {"type": "azure-shared-key", "sign": map[string]any{"account": "{account}", "key": "{key}"}},
		"cosmos":    {"type": "azure-shared-key", "sign": map[string]any{"variant": "cosmos", "key": "{key}"}},
		"snowflake": {"type": "snowflake-jwt", "sign": map[string]any{"account": "{account}", "user": "{keyId}", "key": "{key}"}},
	} {
		if p := credProblems(t, with(a)); p != "" {
			t.Errorf("%s: %s", name, p)
		}
	}
	for want, a := range map[string]map[string]any{
		"sign.accessKeyId names the field":       {"type": "aws-sigv4", "sign": map[string]any{"key": "{secret}"}},
		"sets Authorization itself":              {"type": "aws-sigv4", "name": "X-Sig", "sign": map[string]any{"accessKeyId": "{keyId}", "key": "{secret}"}},
		"sign.region names \"key\", a secret":    {"type": "aws-sigv4", "sign": map[string]any{"accessKeyId": "{keyId}", "key": "{secret}", "region": "{key}"}},
		"sign.variant is storage, table, cosmos": {"type": "azure-shared-key", "sign": map[string]any{"account": "{account}", "key": "{key}", "variant": "files"}},
		"sign.account names the storage account": {"type": "azure-shared-key", "sign": map[string]any{"key": "{key}"}},
		"sign.version is an x-ms-version date":   {"type": "azure-shared-key", "sign": map[string]any{"account": "{account}", "key": "{key}", "version": "latest"}},
		"sign.account and sign.user name":        {"type": "snowflake-jwt", "sign": map[string]any{"key": "{key}"}},
		"signs as its cloud does":                {"type": "snowflake-jwt", "sign": map[string]any{"account": "{account}", "user": "{keyId}", "key": "{key}", "algorithm": "HS256"}},
		"are for aws-sigv4, azure-shared-key":    {"type": "hmac", "name": "X-Sig", "sign": map[string]any{"key": "{key}", "message": "x", "region": "eu"}},
	} {
		if p := credProblems(t, with(a)); !strings.Contains(p, want) {
			t.Errorf("%s: %s", want, p)
		}
	}
}
