package alerts

import (
	"context"
	"crypto/hmac"
	"crypto/sha1"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"wemanageit/internal/platform"
)

// Providers a single templated request cannot reach: Alibaba Cloud SMS
// signs every request, and Teltonika routers need a login first.

// aliyunSMSAPI is the Alibaba Cloud SMS endpoint; tests replace it.
var aliyunSMSAPI = "https://dysmsapi.aliyuncs.com/"

// aliyunEscape is the percent-encoding Alibaba Cloud signs (RFC 3986).
func aliyunEscape(s string) string {
	return strings.NewReplacer("+", "%20", "*", "%2A", "%7E", "~").Replace(url.QueryEscape(s))
}

// aliyunSign signs parameters with the RPC signature, version 1.0.
func aliyunSign(method string, params url.Values, secret string) string {
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	pairs := make([]string, 0, len(keys))
	for _, k := range keys {
		pairs = append(pairs, aliyunEscape(k)+"="+aliyunEscape(params.Get(k)))
	}
	mac := hmac.New(sha1.New, []byte(secret+"&"))
	mac.Write([]byte(method + "&" + aliyunEscape("/") + "&" + aliyunEscape(strings.Join(pairs, "&"))))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

func aliyunSend(ctx context.Context, m *Module, f map[string]string, n Notification) error {
	status := map[string]string{"open": "DOWN", "resolve": "UP", "test": "TEST"}[n.Event]
	name := n.Alert.ResourceName
	if name == "" {
		name = n.Alert.Title
	}
	at := n.Alert.StartedAt
	if n.Event == "resolve" && n.Alert.ResolvedAt != nil {
		at = *n.Alert.ResolvedAt
	}
	vars := map[string]string{"name": tmplTruncate(35, name), "time": at.UTC().Format("2006-01-02 15:04:05"), "status": status}
	if f["includeMessage"] == "true" {
		msg := n.Alert.Message
		if msg == "" {
			msg = n.Alert.Title
		}
		vars["msg"] = tmplTruncate(35, msg)
	}
	param, _ := json.Marshal(vars)
	now := m.now().UTC()
	params := url.Values{
		"AccessKeyId": {f["accessKeyId"]}, "Action": {"SendSms"}, "Format": {"JSON"}, "PhoneNumbers": {f["phoneNumbers"]},
		"SignName": {f["signName"]}, "SignatureMethod": {"HMAC-SHA1"}, "SignatureNonce": {platform.ID()}, "SignatureVersion": {"1.0"},
		"TemplateCode": {f["templateCode"]}, "TemplateParam": {string(param)}, "Timestamp": {now.Format("2006-01-02T15:04:05Z")}, "Version": {"2017-05-25"},
	}
	params.Set("Signature", aliyunSign("POST", params, f["accessKeySecret"]))
	code, body, err := tmplDo(ctx, m, tmplRequest{method: "POST", url: aliyunSMSAPI, contentType: "application/x-www-form-urlencoded", body: []byte(params.Encode())})
	if err != nil {
		return err
	}
	if code < 200 || code > 299 {
		return httpFailure(code, body)
	}
	return (&presetSuccess{Field: "Code", Equals: []string{"OK"}, Message: "Message"}).check(body)
}

// teltonikaSend logs in to a Teltonika router's API and sends an SMS.
func teltonikaSend(ctx context.Context, m *Module, f map[string]string, n Notification) error {
	u, err := url.Parse(f["url"])
	if err != nil {
		return errors.New("The router address is not valid")
	}
	base := u.Scheme + "://" + u.Host
	login, _ := json.Marshal(map[string]string{"username": f["username"], "password": f["password"]})
	code, body, err := tmplDo(ctx, m, tmplRequest{method: "POST", url: base + "/api/login", contentType: "application/json", body: login})
	if err != nil {
		return err
	}
	if code < 200 || code > 299 {
		return httpFailure(code, body)
	}
	if err = (&presetSuccess{Field: "success", Equals: []string{"true"}, Message: "errors.0.error"}).check(body); err != nil {
		return errors.New("The router refused the login")
	}
	token := jsonPath(body, "data.token")
	if token == "" {
		return errors.New("The router did not return a session token")
	}
	text := strings.Map(func(r rune) rune {
		if r > 127 {
			return -1
		}
		return r
	}, n.title()+"\n"+n.body())
	msg, _ := json.Marshal(map[string]any{"data": map[string]string{"modem": f["modem"], "number": f["phoneNumber"], "message": tmplTruncate(159, strings.TrimSpace(text))}})
	code, body, err = tmplDo(ctx, m, tmplRequest{method: "POST", url: base + "/api/messages/actions/send", contentType: "application/json",
		headers: map[string]string{"Authorization": "Bearer " + token}, body: msg})
	if err != nil {
		return err
	}
	if code < 200 || code > 299 {
		return httpFailure(code, body)
	}
	return (&presetSuccess{Field: "success", Equals: []string{"true"}, Message: "errors.0.error"}).check(body)
}

func init() {
	RegisterKind(&Kind{
		Name: "aliyun-sms", Label: "Alibaba Cloud SMS (Aliyun)", Group: "sms",
		Docs: "https://help.aliyun.com/zh/sms/developer-reference/api-dysmsapi-2017-05-25-sendsms",
		Fields: []KindField{
			{Key: "accessKeyId", Label: "AccessKey ID", Type: "text", Required: true},
			{Key: "accessKeySecret", Label: "AccessKey secret", Type: "secret", Required: true},
			{Key: "phoneNumbers", Label: "Phone numbers", Type: "text", Required: true, Placeholder: "13800000000", Hint: "Separated by commas, up to 1000"},
			{Key: "signName", Label: "Signature name", Type: "text", Required: true},
			{Key: "templateCode", Label: "Template code", Type: "text", Required: true, Placeholder: "SMS_123456789",
				Hint: "An approved template using ${name}, ${time} and ${status} (DOWN, UP or TEST), and ${msg} if you include the message"},
			{Key: "includeMessage", Label: "Include the message as ${msg}", Type: "bool", Default: "false"},
		},
		Validate: func(f map[string]string) error {
			if strings.ContainsAny(f["phoneNumbers"], " ;") {
				return errors.New("Separate phone numbers with commas")
			}
			return nil
		},
		Send: aliyunSend,
	})
	RegisterKind(&Kind{
		Name: "teltonika", Label: "Teltonika router SMS", Group: "sms",
		Docs: "https://developers.teltonika-networks.com/reference/rutx11/7.4.2/v1.0/messages",
		Fields: []KindField{
			{Key: "url", Label: "Router address", Type: "url", Required: true, Placeholder: "https://192.168.1.1",
				Hint: "Its web interface; WeManageIt checks its certificate, so use a trusted one or plain http on a private network"},
			{Key: "username", Label: "User name", Type: "text", Required: true, Default: "admin"},
			{Key: "password", Label: "Password", Type: "secret", Required: true},
			{Key: "modem", Label: "Modem ID", Type: "text", Required: true, Default: "1-1", Hint: "As shown under Network → Mobile, such as 1-1 or 2-1"},
			{Key: "phoneNumber", Label: "Phone number", Type: "text", Required: true, Placeholder: "+37060000000"},
		},
		Validate: func(f map[string]string) error {
			if _, err := strconv.Atoi(strings.TrimPrefix(f["phoneNumber"], "+")); err != nil {
				return errors.New("The phone number must be digits, optionally starting with +")
			}
			return nil
		},
		Send: teltonikaSend,
	})
}
