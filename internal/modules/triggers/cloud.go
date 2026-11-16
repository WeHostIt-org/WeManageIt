package triggers

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/google"
)

var client = &http.Client{Timeout: 70 * time.Second}

// call sends a JSON request and decodes a JSON answer into out.
func call(ctx context.Context, c *http.Client, method, address string, body any, header http.Header, out any) (int, error) {
	var r io.Reader
	if body != nil {
		raw, _ := json.Marshal(body)
		r = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, r)
	if err != nil {
		return 0, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	if body != nil && req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(io.LimitReader(res.Body, 32<<20))
	if res.StatusCode >= 300 {
		msg := strings.TrimSpace(string(data))
		if len(msg) > 300 {
			msg = msg[:300]
		}
		return res.StatusCode, fmt.Errorf("%s answered %d: %s", req.URL.Host, res.StatusCode, msg)
	}
	if out != nil && len(data) > 0 {
		return res.StatusCode, json.Unmarshal(data, out)
	}
	return res.StatusCode, nil
}

// SignV4 signs an AWS request (Signature Version 4) for a service and
// region with the body's SHA-256.
func SignV4(req *http.Request, body []byte, service, region, key, secret string, now time.Time) {
	stamp := now.UTC().Format("20060102T150405Z")
	day := stamp[:8]
	sum := sha256.Sum256(body)
	req.Header.Set("X-Amz-Date", stamp)
	if req.Header.Get("Host") == "" {
		req.Header.Set("Host", req.URL.Host)
	}
	names := []string{}
	for k := range req.Header {
		if lk := strings.ToLower(k); lk == "host" || lk == "content-type" || strings.HasPrefix(lk, "x-amz-") {
			names = append(names, lk)
		}
	}
	sort.Strings(names)
	var canonical strings.Builder
	for _, n := range names {
		canonical.WriteString(n + ":" + strings.Join(strings.Fields(req.Header.Get(n)), " ") + "\n")
	}
	path := req.URL.EscapedPath()
	if path == "" {
		path = "/"
	}
	query := req.URL.Query()
	keys := make([]string, 0, len(query))
	for k := range query {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var q []string
	for _, k := range keys {
		vs := append([]string(nil), query[k]...)
		sort.Strings(vs)
		for _, v := range vs {
			q = append(q, awsEscape(k)+"="+awsEscape(v))
		}
	}
	signed := strings.Join(names, ";")
	request := strings.Join([]string{req.Method, path, strings.Join(q, "&"), canonical.String(), signed, hex.EncodeToString(sum[:])}, "\n")
	scope := day + "/" + region + "/" + service + "/aws4_request"
	rs := sha256.Sum256([]byte(request))
	toSign := "AWS4-HMAC-SHA256\n" + stamp + "\n" + scope + "\n" + hex.EncodeToString(rs[:])
	mac := func(k []byte, s string) []byte {
		h := hmac.New(sha256.New, k)
		h.Write([]byte(s))
		return h.Sum(nil)
	}
	k := mac(mac(mac(mac([]byte("AWS4"+secret), day), region), service), "aws4_request")
	req.Header.Set("Authorization", "AWS4-HMAC-SHA256 Credential="+key+"/"+scope+", SignedHeaders="+signed+", Signature="+hex.EncodeToString(mac(k, toSign)))
}

func awsEscape(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// sqsListener long-polls an SQS queue and deletes each message once its
// run is queued. The secret holds the access key ID and secret key
// (id:secret or two lines).
func sqsListener(m *Module, ctx context.Context, t Trigger) error {
	secret, err := m.secret(ctx, t)
	if err != nil {
		return err
	}
	key, secretKey := credentials(secret)
	region, queue := str(t.Config, "region"), str(t.Config, "queueUrl")
	endpoint := str(t.Config, "endpoint")
	if endpoint == "" {
		endpoint = "https://sqs." + region + ".amazonaws.com/"
	}
	send := func(action string, body map[string]any, out any) error {
		raw, _ := json.Marshal(body)
		req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(raw))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/x-amz-json-1.0")
		req.Header.Set("X-Amz-Target", "AmazonSQS."+action)
		SignV4(req, raw, "sqs", region, key, secretKey, time.Now())
		res, err := client.Do(req)
		if err != nil {
			return err
		}
		defer res.Body.Close()
		data, _ := io.ReadAll(io.LimitReader(res.Body, 32<<20))
		if res.StatusCode != 200 {
			return fmt.Errorf("SQS %s answered %d: %.300s", action, res.StatusCode, data)
		}
		return json.Unmarshal(data, out)
	}
	for {
		var got struct {
			Messages []struct {
				MessageID         string            `json:"MessageId"`
				ReceiptHandle     string            `json:"ReceiptHandle"`
				Body              string            `json:"Body"`
				Attributes        map[string]string `json:"Attributes"`
				MessageAttributes map[string]struct {
					StringValue string `json:"StringValue"`
				} `json:"MessageAttributes"`
			} `json:"Messages"`
		}
		err := send("ReceiveMessage", map[string]any{"QueueUrl": queue, "MaxNumberOfMessages": 10, "WaitTimeSeconds": 20,
			"MessageAttributeNames": []string{"All"}, "MessageSystemAttributeNames": []string{"All"}}, &got)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		for _, msg := range got.Messages {
			attrs := map[string]string{}
			for k, v := range msg.MessageAttributes {
				attrs[k] = v.StringValue
			}
			event := map[string]any{"messageId": msg.MessageID, "body": decode([]byte(msg.Body)), "attributes": msg.Attributes, "messageAttributes": attrs}
			if err := m.emit(ctx, t, event); err != nil {
				// Not deleted, the message returns after its visibility timeout.
				return fmt.Errorf("could not start a run: %w", err)
			}
			var none struct{}
			if err := send("DeleteMessage", map[string]any{"QueueUrl": queue, "ReceiptHandle": msg.ReceiptHandle}, &none); err != nil {
				return err
			}
		}
	}
}

// googleClient authenticates Google API calls with the secret: a service
// account key or authorized user JSON, or an access token.
func googleClient(ctx context.Context, secret string, scopes ...string) (*http.Client, error) {
	secret = strings.TrimSpace(secret)
	if !strings.HasPrefix(secret, "{") {
		return oauth2.NewClient(context.WithValue(ctx, oauth2.HTTPClient, client), oauth2.StaticTokenSource(&oauth2.Token{AccessToken: secret})), nil
	}
	creds, err := google.CredentialsFromJSON(context.WithValue(ctx, oauth2.HTTPClient, client), []byte(secret), scopes...)
	if err != nil {
		return nil, errors.New("the secret is not a Google service account key, authorized user or access token")
	}
	c := oauth2.NewClient(context.WithValue(ctx, oauth2.HTTPClient, client), creds.TokenSource)
	c.Timeout = client.Timeout
	return c, nil
}

func googleBase(t Trigger, def string) string {
	if e := str(t.Config, "endpoint"); e != "" {
		return strings.TrimRight(e, "/")
	}
	return def
}

// pubsubListener pulls a Google Pub/Sub subscription and acknowledges
// messages once their runs are queued.
func pubsubListener(m *Module, ctx context.Context, t Trigger) error {
	secret, err := m.secret(ctx, t)
	if err != nil {
		return err
	}
	c, err := googleClient(ctx, secret, "https://www.googleapis.com/auth/pubsub")
	if err != nil {
		return err
	}
	sub := googleBase(t, "https://pubsub.googleapis.com") + "/v1/projects/" + url.PathEscape(str(t.Config, "project")) + "/subscriptions/" + url.PathEscape(str(t.Config, "subscription"))
	for {
		var got struct {
			ReceivedMessages []struct {
				AckID   string `json:"ackId"`
				Message struct {
					Data        string            `json:"data"`
					Attributes  map[string]string `json:"attributes"`
					MessageID   string            `json:"messageId"`
					PublishTime string            `json:"publishTime"`
					OrderingKey string            `json:"orderingKey"`
				} `json:"message"`
				DeliveryAttempt int `json:"deliveryAttempt"`
			} `json:"receivedMessages"`
		}
		_, err := call(ctx, c, "POST", sub+":pull", map[string]any{"maxMessages": 10}, nil, &got)
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			return err
		}
		for _, r := range got.ReceivedMessages {
			data, _ := base64.StdEncoding.DecodeString(r.Message.Data)
			event := map[string]any{"messageId": r.Message.MessageID, "data": decode(data), "attributes": r.Message.Attributes,
				"publishTime": r.Message.PublishTime, "orderingKey": r.Message.OrderingKey}
			if err := m.emit(ctx, t, event); err != nil {
				return fmt.Errorf("could not start a run: %w", err)
			}
			if _, err := call(ctx, c, "POST", sub+":acknowledge", map[string]any{"ackIds": []string{r.AckID}}, nil, nil); err != nil {
				return err
			}
		}
		if len(got.ReceivedMessages) == 0 && !sleep(ctx, 2*time.Second) {
			return nil
		}
	}
}

// gdriveListener polls Google Drive's changes: the first poll records the
// current position, later ones run each change since.
func gdriveListener(m *Module, ctx context.Context, t Trigger) error {
	secret, err := m.secret(ctx, t)
	if err != nil {
		return err
	}
	c, err := googleClient(ctx, secret, "https://www.googleapis.com/auth/drive.readonly")
	if err != nil {
		return err
	}
	base := googleBase(t, "https://www.googleapis.com") + "/drive/v3"
	extra := url.Values{"supportsAllDrives": {"true"}, "includeItemsFromAllDrives": {"true"}}
	if d := str(t.Config, "driveId"); d != "" {
		extra.Set("driveId", d)
	}
	for {
		state := m.loadState(ctx, t)
		token, _ := state["pageToken"].(string)
		if token == "" {
			var start struct {
				StartPageToken string `json:"startPageToken"`
			}
			if _, err := call(ctx, c, "GET", base+"/changes/startPageToken?"+extra.Encode(), nil, nil, &start); err != nil {
				return err
			}
			m.saveState(ctx, t, map[string]any{"pageToken": start.StartPageToken})
		}
		for token != "" {
			var page struct {
				Changes           []map[string]any `json:"changes"`
				NextPageToken     string           `json:"nextPageToken"`
				NewStartPageToken string           `json:"newStartPageToken"`
			}
			q := url.Values{"pageToken": {token}, "fields": {"*"}, "pageSize": {"100"}}
			for k, v := range extra {
				q[k] = v
			}
			if _, err := call(ctx, c, "GET", base+"/changes?"+q.Encode(), nil, nil, &page); err != nil {
				return err
			}
			for _, ch := range page.Changes {
				if err := m.emit(ctx, t, ch); err != nil {
					return fmt.Errorf("could not start a run: %w", err)
				}
			}
			if page.NextPageToken != "" {
				token = page.NextPageToken
			} else {
				token = ""
				if page.NewStartPageToken != "" {
					m.saveState(ctx, t, map[string]any{"pageToken": page.NewStartPageToken})
				}
			}
		}
		if !sleep(ctx, m.interval(t)) {
			return nil
		}
	}
}

// gcalendarListener polls a Google calendar's changed events with a sync
// token: the first poll reads up to now, later ones run each event
// created, changed or cancelled since.
func gcalendarListener(m *Module, ctx context.Context, t Trigger) error {
	secret, err := m.secret(ctx, t)
	if err != nil {
		return err
	}
	c, err := googleClient(ctx, secret, "https://www.googleapis.com/auth/calendar.readonly")
	if err != nil {
		return err
	}
	base := googleBase(t, "https://www.googleapis.com") + "/calendar/v3/calendars/" + url.PathEscape(str(t.Config, "calendar")) + "/events"
	for {
		state := m.loadState(ctx, t)
		sync, _ := state["syncToken"].(string)
		initial := sync == ""
		page := ""
		for {
			q := url.Values{"showDeleted": {"true"}, "maxResults": {"250"}}
			if sync != "" {
				q.Set("syncToken", sync)
			}
			if page != "" {
				q.Set("pageToken", page)
			}
			var got struct {
				Items         []map[string]any `json:"items"`
				NextPageToken string           `json:"nextPageToken"`
				NextSyncToken string           `json:"nextSyncToken"`
			}
			status, err := call(ctx, c, "GET", base+"?"+q.Encode(), nil, nil, &got)
			if status == http.StatusGone {
				// The sync token expired: start over from now.
				m.saveState(ctx, t, map[string]any{})
				break
			}
			if err != nil {
				return err
			}
			if !initial {
				for _, ev := range got.Items {
					if err := m.emit(ctx, t, ev); err != nil {
						return fmt.Errorf("could not start a run: %w", err)
					}
				}
			}
			if page = got.NextPageToken; page == "" {
				m.saveState(ctx, t, map[string]any{"syncToken": got.NextSyncToken})
				break
			}
		}
		if !sleep(ctx, m.interval(t)) {
			return nil
		}
	}
}

// nextcloudListener polls a Nextcloud server's activity stream with an app
// password (user:password), running each activity since the first poll,
// optionally only of the given types (file_created, file_changed, …).
func nextcloudListener(m *Module, ctx context.Context, t Trigger) error {
	secret, err := m.secret(ctx, t)
	if err != nil {
		return err
	}
	user, password := credentials(secret)
	auth := "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+password))
	header := http.Header{"Ocs-Apirequest": {"true"}, "Authorization": {auth}, "Accept": {"application/json"}}
	base := strings.TrimRight(str(t.Config, "url"), "/") + "/ocs/v2.php/apps/activity/api/v2/activity/all?format=json"
	types := list(t.Config, "types")
	type page struct {
		OCS struct {
			Data []map[string]any `json:"data"`
		} `json:"ocs"`
	}
	id := func(a map[string]any) int64 {
		v, _ := a["activity_id"].(float64)
		return int64(v)
	}
	for {
		state := m.loadState(ctx, t)
		since, ok := state["since"].(float64)
		if !ok {
			var newest page
			status, err := call(ctx, client, "GET", base+"&limit=1&sort=desc", nil, header, &newest)
			if err != nil && status != http.StatusNotModified {
				return err
			}
			var last int64
			if len(newest.OCS.Data) > 0 {
				last = id(newest.OCS.Data[0])
			}
			m.saveState(ctx, t, map[string]any{"since": last})
		} else {
			for {
				var got page
				status, err := call(ctx, client, "GET", base+"&limit=100&sort=asc&since="+strconv.FormatInt(int64(since), 10), nil, header, &got)
				if status == http.StatusNotModified || (err == nil && len(got.OCS.Data) == 0) {
					break
				}
				if err != nil {
					return err
				}
				for _, a := range got.OCS.Data {
					kind, _ := a["type"].(string)
					if len(types) == 0 || containsFold(types, kind) {
						if err := m.emit(ctx, t, a); err != nil {
							return fmt.Errorf("could not start a run: %w", err)
						}
					}
					since = float64(id(a))
					m.saveState(ctx, t, map[string]any{"since": int64(since)})
				}
			}
		}
		if !sleep(ctx, m.interval(t)) {
			return nil
		}
	}
}

func containsFold(list []string, s string) bool {
	for _, v := range list {
		if strings.EqualFold(v, s) {
			return true
		}
	}
	return false
}

// push receives Azure Event Grid deliveries (Event Grid and CloudEvents
// schemas), answering subscription validation handshakes. The token comes
// from a header (Authorization: Bearer or X-WMI-Token) or, failing that,
// ?token=. An event whose id was received within a day starts no second
// run.
func (m *Module) push(w http.ResponseWriter, r *http.Request) {
	t, err := m.load(r.Context(), r.PathValue("id"))
	if err != nil || t.Kind != "eventgrid" || !validToken(pushToken(r), m.tokenOf(t)) {
		http.Error(w, "Not found", http.StatusNotFound)
		return
	}
	if r.Method == http.MethodOptions {
		// CloudEvents webhook validation.
		if origin := r.Header.Get("WebHook-Request-Origin"); origin != "" {
			w.Header().Set("WebHook-Allowed-Origin", origin)
			w.Header().Set("WebHook-Allowed-Rate", "120")
		}
		w.WriteHeader(http.StatusOK)
		return
	}
	if !t.Enabled {
		http.Error(w, "Trigger disabled", http.StatusServiceUnavailable)
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20+1))
	if err != nil || len(raw) > 1<<20 {
		http.Error(w, "Event too large", http.StatusRequestEntityTooLarge)
		return
	}
	var events []map[string]any
	if json.Unmarshal(raw, &events) != nil {
		var one map[string]any
		if json.Unmarshal(raw, &one) != nil {
			http.Error(w, "Send Event Grid or CloudEvents JSON", http.StatusBadRequest)
			return
		}
		events = []map[string]any{one}
	}
	if r.Header.Get("Aeg-Event-Type") == "SubscriptionValidation" {
		for _, ev := range events {
			if data, ok := ev["data"].(map[string]any); ok && data["validationCode"] != nil {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(map[string]any{"validationResponse": data["validationCode"]})
				return
			}
		}
		http.Error(w, "No validation code", http.StatusBadRequest)
		return
	}
	_, _ = m.DB.Exec(r.Context(), `DELETE FROM event_trigger_events WHERE trigger_id=$1 AND received_at < now() - make_interval(secs => $2)`, t.ID, eventWindow.Seconds())
	for _, ev := range events {
		if err := m.emitOnce(r.Context(), t, ev, eventKey(ev)); err != nil {
			if errors.Is(err, errDuplicateEvent) {
				// Already run: acknowledge so Event Grid stops retrying.
				continue
			}
			m.status(r.Context(), t.ID, "error", "Could not start a run: "+err.Error())
			// Event Grid retries deliveries that fail.
			http.Error(w, "Could not start the run", http.StatusServiceUnavailable)
			return
		}
	}
	w.WriteHeader(http.StatusOK)
}

func init() {
	listeners["sqs"] = sqsListener
	listeners["pubsub"] = pubsubListener
	listeners["gdrive"] = gdriveListener
	listeners["gcalendar"] = gcalendarListener
	listeners["nextcloud"] = nextcloudListener
}
