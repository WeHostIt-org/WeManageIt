package chatops

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Event is something a person did in chat, from a request that was
// verified. UserID and ChannelID are the platform's own IDs.
type Event struct {
	// ID names the delivery; each is taken once.
	ID        string
	UserID    string
	UserName  string
	ChannelID string
	// Text is a typed command without its prefix; Value a pressed button's.
	Text  string
	Value string
	// Words are the command and its arguments where the platform sends them
	// apart (Discord's subcommands); Text is empty then.
	Words []string
	// Slash is the name of a slash command of its own, without the slash,
	// and Named its inputs where the platform sends them by name.
	Slash string
	Named map[string]string
	// Outdated says the platform still offers the commands as an earlier
	// version of Core registered them.
	Outdated bool
	// MessageID is the message a button was on.
	MessageID string
	// Token answers the event where the platform gives one (Discord).
	Token string
	// Place is the conversation an answer goes to, where the channel's ID
	// does not say all of it (Microsoft Teams, Google Chat).
	Place string
	// Trigger opens a form where the platform needs one for it (Slack,
	// Mattermost), and Form is the ID of the form that was sent; Named are
	// then its fields.
	Trigger string
	Form    string
	// Quote is the message an action from its menu was used on.
	Quote *Quote
	// Roles are the person's roles on the server, where a platform has them
	// (Discord).
	Roles []string
}

// Quote is a message in chat. It is anyone's text, and only fills in a form.
type Quote struct{ Text, Author, Link string }

// Inbound is a verified request from a platform.
type Inbound struct {
	Events []Event
	// Answer is the whole answer to a request that carries no event, such as
	// a platform's address check.
	Answer any
	// Ack is what acknowledges the events; answers follow through the
	// platform's API.
	Ack any
	// Ask is a person typing a command who wants suggestions.
	Ask *Ask
}

// Button is an action under a message. Platforms without buttons show
// Command, the text that does the same.
type Button struct {
	Label   string
	Value   string
	Command string
	Danger  bool
}

// Link is an address under a message.
type Link struct{ Label, URL string }

// Message is what the bot says; each provider writes it its own way.
type Message struct {
	Title   string
	Lines   []string
	Buttons []Button
	Links   []Link
	// Code shows the lines in a fixed-width font (charts and tables).
	Code bool
	// Color is a bar or an accent beside the message (0 for none), Fields
	// facts under its text, and Compact puts those on one line.
	Color   int
	Fields  []Field
	Compact bool
	// Picture is an image under the text.
	Picture *Picture
	// follow is the execution the message reports, when it started one.
	follow *followed
}

// errUnverified refuses a request whose signature, secret or time is
// wrong. Which of them it was is not said.
var errUnverified = errors.New("the request could not be verified")

// Provider is one chat platform.
type Provider struct {
	Name  string
	Label string
	// Settings and Secrets are the connection's fields, all required.
	Settings []string
	Secrets  []string
	// AppOnly marks a platform whose requests do not prove who sent them:
	// changes are always confirmed in the app.
	AppOnly bool
	// Private marks a platform where Reply reaches only the person who asked.
	Private bool
	// DialSettings and DialSecrets are the fields of a connection that Core
	// makes itself, and Dial makes it: it reports when the connection stands
	// and hands over what arrives, until it breaks or ctx ends. Platforms
	// without it can only post to Core.
	DialSettings []string
	DialSecrets  []string
	Dial         func(ctx context.Context, m *Module, c Connection, d *dialed) error
	// Check validates the settings beyond their presence.
	Check func(c Connection) error
	// Verify proves a request came from the platform and reads it.
	Verify func(m *Module, c Connection, r *http.Request, body []byte) (Inbound, error)
	// Reply answers the person who caused e, only to them where the platform
	// can. The ID is that of a message Edit can change, "" where there is none.
	Reply func(ctx context.Context, m *Module, c Connection, e Event, msg Message) (string, error)
	// Post sends to a channel (in the thread of a message when it names one)
	// and returns the message's ID.
	Post func(ctx context.Context, m *Module, c Connection, channel, thread string, msg Message) (string, error)
	// Edit replaces a message the bot sent.
	Edit func(ctx context.Context, m *Module, c Connection, channel, message string, msg Message) error
	// Pin keeps a message at hand in its channel, where a platform can.
	Pin func(ctx context.Context, m *Module, c Connection, channel, message string) error
	// Direct is the private chat of the bot and one person.
	Direct func(ctx context.Context, m *Module, c Connection, user string) (string, error)
	// Thread opens the thread under a message for an incident, where that is
	// more than answering the message, and Room makes a channel of its own
	// beside a channel, for the people who see that one.
	Thread func(ctx context.Context, m *Module, c Connection, channel, message, name string) (place, error)
	Room   func(ctx context.Context, m *Module, c Connection, channel, name string) (place, error)
	// Close ends a thread or a room, which stays readable.
	Close func(ctx context.Context, m *Module, c Connection, p place, own bool) error
	// Register tells the platform where to post, or checks the token where
	// that is done on the platform; the answer is a sentence for the page.
	Register func(ctx context.Context, m *Module, c Connection, endpoint string) (string, error)
	// Announce tells the platform which commands there are, where a bot can.
	Announce func(ctx context.Context, m *Module, c Connection) error
	// Suggested writes suggestions as the answer to an Ask.
	Suggested func(list []Choice) any
	// Open shows a form to the person who caused e. Modal is for a platform
	// that takes the form only as the answer to the request itself.
	Open  func(ctx context.Context, m *Module, c Connection, e Event, f Form) error
	Modal func(f Form) any
	// MaxFields is how many fields a form has at most.
	MaxFields int
}

// place is where an incident is talked about: a channel, or a message in it
// to answer. Link opens it.
type place struct{ Channel, Thread, Link string }

// fields are what a connection needs, by who makes it.
func (p *Provider) fields(out bool) (settings, secrets []string) {
	if out {
		return p.DialSettings, p.DialSecrets
	}
	return p.Settings, p.Secrets
}

var providers = map[string]*Provider{}

func provider(p *Provider) *Provider {
	providers[p.Name] = p
	return p
}

// fresh says whether t is within the replay window of now.
func (m *Module) fresh(t time.Time) bool {
	d := m.now().Sub(t)
	return d < window && d > -window
}

func unix(s string) (time.Time, bool) {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}, false
	}
	return time.Unix(n, 0), true
}

// digest shortens an ID of any length to one the database keeps.
func digest(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(h[:])
}

// address is a provider's API address: the hosted one, or the connection's
// own server.
func (m *Module) address(c Connection, hosted string) string {
	if h := m.Hosts[c.Provider]; h != "" {
		return h
	}
	if hosted != "" {
		return hosted
	}
	return strings.TrimRight(c.Settings["server"], "/")
}

// checkServer validates a self-hosted platform's address.
func checkServer(c Connection) error {
	u, err := url.Parse(c.Settings["server"])
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && !(u.Scheme == "http" && c.AllowPrivate)) {
		return refuse(400, "The server address is an https address, such as https://chat.example.com (http only for a private address)")
	}
	return nil
}

// call sends JSON to a platform's API and reads the answer into out.
func (m *Module) call(ctx context.Context, c Connection, method, address string, headers map[string]string, in, out any) error {
	var b []byte
	kind := ""
	if in != nil {
		var err error
		if b, err = json.Marshal(in); err != nil {
			return err
		}
		kind = "application/json; charset=utf-8"
	}
	return m.send(ctx, c, method, address, headers, kind, b, out)
}

// send sends a body of any kind. Errors never carry the address or a secret:
// some platforms put the token in it.
func (m *Module) send(ctx context.Context, c Connection, method, address string, headers map[string]string, kind string, b []byte, out any) error {
	var body io.Reader
	if kind != "" {
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, address, body)
	if err != nil {
		return errors.New("the chat server's address is not valid")
	}
	req.Header.Set("User-Agent", "WeManageIt")
	if kind != "" {
		req.Header.Set("Content-Type", kind)
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if err := m.allowed(ctx, c, req.URL.Hostname()); err != nil {
		return err
	}
	res, err := m.client(c).Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) {
			err = u.Err
		}
		return errors.New(c.scrub(err.Error()))
	}
	defer res.Body.Close()
	b, err = io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return errors.New("the chat server's answer could not be read")
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return fmt.Errorf("the chat server answered %d: %s", res.StatusCode, clip(c.scrub(oneLine(string(b))), 200))
	}
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			return errors.New("the chat server's answer was not understood")
		}
	}
	return nil
}

// secretShapes are values that look like credentials, whoever's they are:
// Core's own keys, bearer tokens, private keys, and name=value pairs whose
// name says secret.
var secretShapes = []*regexp.Regexp{
	regexp.MustCompile(`\bwmi[a-z]{0,3}_[A-Za-z0-9_-]{8,}`),
	regexp.MustCompile(`\b(xox[a-z]-|glpat-|gh[pousr]_|sk-)[A-Za-z0-9_-]{8,}`),
	regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]{8,}`),
	regexp.MustCompile(`(?s)-----BEGIN [A-Z ]*PRIVATE KEY-----.*?(-----END [A-Z ]*PRIVATE KEY-----|$)`),
	regexp.MustCompile(`://[^/\s:@]+:[^/\s@]+@`),
}

var secretPair = regexp.MustCompile(`(?i)\b([A-Za-z0-9_.-]*(?:password|passwd|secret|token|api[_-]?key|private[_-]?key)[A-Za-z0-9_.-]*)(\s*[=:]\s*)("[^"]*"|'[^']*'|\S+)`)

// Scrub removes values that look like secrets from text for chat.
func Scrub(s string) string {
	for i, re := range secretShapes {
		with := "[hidden]"
		if i == len(secretShapes)-1 {
			with = "://[hidden]@"
		}
		s = re.ReplaceAllString(s, with)
	}
	return secretPair.ReplaceAllString(s, "$1$2[hidden]")
}

// scrub is Scrub plus the connection's own secrets.
func (c Connection) scrub(s string) string {
	for _, v := range c.secrets {
		if len(v) >= 6 {
			s = strings.ReplaceAll(s, v, "[hidden]")
			s = strings.ReplaceAll(s, url.PathEscape(v), "[hidden]")
		}
	}
	return Scrub(s)
}

func (c Connection) clean(msg Message) Message {
	msg.Title = c.scrub(oneLine(msg.Title))
	msg.Lines = slices.Clone(msg.Lines)
	for i, l := range msg.Lines {
		msg.Lines[i] = c.scrub(l)
	}
	msg.Fields = slices.Clone(msg.Fields)
	for i, f := range msg.Fields {
		msg.Fields[i].Value = c.scrub(oneLine(f.Value))
	}
	return msg
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// clip shortens s to n characters.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n-1]) + "…"
}

// www is what platforms link without a scheme.
var www = regexp.MustCompile(`(?i)\bwww\.`)

// inert breaks up markup with a character that does not show: a mention of
// one person or of everyone (@here, @channel, @all, @everyone, @room, and
// Discord's <@…>), a link or image under another name ([a](b), [a][b] and
// the [b]: that defines it), a bare address, and a code block's end.
var inert = strings.NewReplacer("@", "@\u200b", "](", "]\u200b(", "][", "]\u200b[", "]:", "]\u200b:", "://", ":\u200b//", "`", "'")

// plain makes text from Core safe in a platform's markup. Slack's own
// markup (<!here>, <address|name>) is escaped in slackMessage.
func plain(s string) string {
	return inert.Replace(www.ReplaceAllString(s, "www\u200b."))
}

// markdown writes a message for the platforms that read Markdown; bold is
// the platform's mark for it.
func markdown(msg Message, bold string, max int) string {
	msg = msg.flat()
	var b strings.Builder
	if msg.Title != "" {
		b.WriteString(bold + strings.ReplaceAll(plain(msg.Title), "*", "\u2217") + bold + "\n")
	}
	body := plain(strings.Join(msg.Lines, "\n"))
	if msg.Code && body != "" {
		body = "```\n" + clip(body, max-200) + "\n```"
	}
	b.WriteString(body)
	return clip(strings.TrimSpace(b.String()), max)
}

func bearer(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

// command strips a command prefix (/wmi, !wmi) from text; ok is false for
// any other message.
func command(text, prefix string) (string, bool) {
	text = strings.TrimSpace(text)
	first, rest, _ := strings.Cut(text, " ")
	// Telegram adds the bot's name in groups: /wmi@examplebot.
	name, _, _ := strings.Cut(first, "@")
	if !strings.EqualFold(name, prefix) {
		return "", false
	}
	return strings.TrimSpace(rest), true
}
