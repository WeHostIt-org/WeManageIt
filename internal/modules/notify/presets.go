package notify

// Preset fills in a new source's verification and mapping for a kind of
// sender. Presets for GitLab and Authentik, and plugins' presets, follow.
type Preset struct {
	Key          string       `json:"key"`
	Name         string       `json:"name"`
	Description  string       `json:"description"`
	Verification Verification `json:"verification"`
	Mapping      Mapping      `json:"mapping"`
	// Payload documents what the sender posts, when the preset defines it.
	Payload string `json:"payload,omitempty"`
}

// Presets are the built-in presets.
var Presets = []Preset{
	{
		Key:          "generic",
		Name:         "Generic Webhook",
		Description:  "Any sender. Choose how it proves itself, then write the mapping from a captured sample.",
		Verification: Verification{Method: "hmac", Header: "X-Signature", Prefix: "sha256=", Encoding: "hex"},
		Mapping: Mapping{
			Type:     `{{.body.type | default "webhook.received"}}`,
			Title:    `{{.body.title}}`,
			Body:     `{{.body.message}}`,
			Severity: `{{.body.severity}}`,
			Link:     `{{.body.url}}`,
		},
	},
	{
		Key:  "wehostit-website",
		Name: "WeHostIt Website",
		Description: "Orders, contact forms and payment problems from the WeHostIt website, signed with a timestamped HMAC. " +
			"The event type is whatever the site sends, such as website.order.created.",
		Verification: Verification{Method: "hmac", Header: "X-WHI-Signature", Prefix: "sha256=", Encoding: "hex",
			TimestampHeader: "X-WHI-Timestamp", ToleranceSeconds: 300, DeliveryHeader: "X-WHI-Delivery"},
		Mapping: Mapping{
			Type:       `{{.body.type}}`,
			Title:      `{{.body.title}}`,
			Body:       `{{.body.message}}`,
			Severity:   `{{.body.severity}}`,
			Link:       `{{.body.url}}`,
			DedupKey:   `{{.body.key}}`,
			FieldsFrom: "body.fields",
		},
		Payload: `POST with Content-Type: application/json
X-WHI-Timestamp: <unix seconds>
X-WHI-Delivery: <an ID unique to the delivery>
X-WHI-Signature: sha256=<hex HMAC-SHA256 of timestamp "." body, with the source's secret>

{"type": "website.order.created", "title": "New order #1042", "message": "...", "severity": "info",
 "url": "https://...", "key": "optional deduplication key", "fields": {"order": "1042", "total": "49.00"}}`,
	},
}

func presetByKey(key string) (Preset, bool) {
	for _, p := range Presets {
		if p.Key == key {
			return p, true
		}
	}
	return Preset{}, false
}
