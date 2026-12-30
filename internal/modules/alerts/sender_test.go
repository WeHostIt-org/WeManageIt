package alerts

import (
	"encoding/base64"
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

// TestSenderMail reads a tenant's email the way a mail program does: its
// text, the same as HTML with the logo inside, and nothing remote.
func TestSenderMail(t *testing.T) {
	s := &Sender{Name: "Alpha & Co", Subject: "{tenant}: {title}", Opening: "Hi {who},", Words: map[string]string{"who": "Ann <x>"},
		Footer: "Sent by Alpha.", Accent: "#123456", Logo: []byte("png bytes")}
	subject, body := s.words("Disk\r\nfull", `See https://core.example/a?b=1&c="x" now`)
	if subject != "Alpha & Co: Disk full" {
		t.Errorf("subject %q", subject)
	}
	kind, raw := s.mime(body)
	m, err := mail.ReadMessage(strings.NewReader("Content-Type: " + kind + "\r\n\r\n" + raw))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	var walk func(kind string, r io.Reader)
	walk = func(kind string, r io.Reader) {
		media, params, err := mime.ParseMediaType(kind)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(media, "multipart/") {
			b, _ := io.ReadAll(r)
			seen[media] = string(b)
			return
		}
		parts := multipart.NewReader(r, params["boundary"])
		for {
			p, err := parts.NextRawPart()
			if err == io.EOF {
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if id := p.Header.Get("Content-Id"); id != "" {
				seen["cid"] = strings.Trim(id, "<>")
			}
			var content io.Reader = p
			if p.Header.Get("Content-Transfer-Encoding") == "base64" {
				content = base64.NewDecoder(base64.StdEncoding, p)
			}
			walk(p.Header.Get("Content-Type"), content)
		}
	}
	walk(m.Header.Get("Content-Type"), m.Body)
	if text := seen["text/plain"]; !strings.HasPrefix(text, "Hi Ann <x>,\r\n") || !strings.HasSuffix(text, "Sent by Alpha.") {
		t.Errorf("text %q", text)
	}
	page := seen["text/html"]
	for _, want := range []string{"Hi Ann &lt;x&gt;,", "#123456", `alt="Alpha &amp; Co"`, `src="cid:` + seen["cid"] + `"`, `href="https://core.example/a?b=1&amp;c="`} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %s:\n%s", want, page)
		}
	}
	if strings.Contains(page, "<x>") || strings.Contains(page, `src="http`) || seen["image/png"] != "png bytes" {
		t.Errorf("page %s, logo %q", page, seen["image/png"])
	}
}
