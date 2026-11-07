package pluginkit

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Credential auth (plugin API 7): how Core adds a plugin credential type's
// auth entries to a request. Core (connresources) and wmi plugin node both
// call ApplyCredential, so a plugin's local test sends what Core sends.
// Entries apply in order.

// ApplyCredential adds a credential's auth entries to req. values are the
// credential's fields, resolved.
func ApplyCredential(req *http.Request, auths []Auth, values map[string]string) error {
	x := func(s string) string { return Expand(s, values) }
	for _, a := range auths {
		switch a.Type {
		case "bearer":
			req.Header.Set("Authorization", "Bearer "+x(a.Token))
		case "header":
			req.Header.Set(a.Name, x(a.Value))
		case "basic":
			req.SetBasicAuth(x(a.Username), x(a.Password))
		case "query":
			q := req.URL.Query()
			q.Set(a.Name, x(a.Value))
			req.URL.RawQuery = q.Encode()
		case "body":
			if err := setBodyField(req, a.Name, x(a.Value)); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s is not a way to send a credential", a.Type)
		}
	}
	return nil
}

// ReadBody reads a request's body and puts it back, so it can be read
// again (by a retry, or a signature over it).
func ReadBody(req *http.Request) ([]byte, error) {
	if req.Body == nil || req.Body == http.NoBody {
		return nil, nil
	}
	b, err := io.ReadAll(io.LimitReader(req.Body, 64<<20))
	req.Body.Close()
	if err != nil {
		return nil, errors.New("could not read the request's body")
	}
	SetBody(req, b)
	return b, nil
}

// SetBody replaces a request's body.
func SetBody(req *http.Request, b []byte) {
	req.Body = io.NopCloser(bytes.NewReader(b))
	req.ContentLength = int64(len(b))
	req.GetBody = func() (io.ReadCloser, error) { return io.NopCloser(bytes.NewReader(b)), nil }
	if len(b) == 0 {
		req.Body = http.NoBody
	}
}

// setBodyField adds a field to a form or JSON object body; a request
// without a body gets a form body holding the field.
func setBodyField(req *http.Request, name, value string) error {
	body, err := ReadBody(req)
	if err != nil {
		return err
	}
	media, _, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
	switch {
	case len(bytes.TrimSpace(body)) == 0 && (media == "" || media == "application/x-www-form-urlencoded"):
		if req.Method == "GET" || req.Method == "HEAD" {
			return fmt.Errorf("the credential goes in the body, and a %s request has none", req.Method)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		SetBody(req, []byte(url.Values{name: {value}}.Encode()))
	case media == "application/x-www-form-urlencoded":
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return errors.New("the request's form body could not be read")
		}
		form.Set(name, value)
		SetBody(req, []byte(form.Encode()))
	case media == "application/json" || strings.HasSuffix(media, "+json"):
		obj := map[string]any{}
		if len(bytes.TrimSpace(body)) > 0 {
			d := json.NewDecoder(bytes.NewReader(body))
			d.UseNumber()
			if d.Decode(&obj) != nil {
				return errors.New("the credential goes in the body, which must then be a JSON object")
			}
		}
		obj[name] = value
		b, _ := json.Marshal(obj)
		SetBody(req, b)
	default:
		return fmt.Errorf("the credential goes in the body, which must be a form or a JSON object, not %s", strconv.Quote(media))
	}
	return nil
}
