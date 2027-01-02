package agent

import (
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"wemanageit/internal/agentprotocol"
	"wemanageit/internal/platform"
)

// The Windows Event Log is read with wevtutil, which every Windows has
// (like the journal with journalctl: no cgo and no system library), from
// the last event kept of each channel.

const (
	eventBatch = 500
	// eventXML bounds one answer of wevtutil.
	eventXML = 32 << 20
	// eventCheck is how many empty rounds pass before a channel is asked
	// whether it was cleared, which starts its record numbers over.
	eventCheck = 6
)

// eventChannels are read when a source names none.
var eventChannels = []string{"System", "Application"}

// eventChannelRe is a channel's name, such as Security or
// Microsoft-Windows-TaskScheduler/Operational. It never starts with what
// wevtutil would read as an option.
var eventChannelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._()/-]{0,254}$`)

// eventTool runs wevtutil; tests replace it.
var eventTool = func(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "wevtutil", args...)
	platform.IsolateCommand(cmd)
	cmd.WaitDelay = 2 * time.Second
	out, errs := &capped{max: eventXML}, &capped{max: 4 << 10}
	cmd.Stdout, cmd.Stderr = out, errs
	if err := cmd.Run(); err != nil {
		if s := strings.TrimSpace(eventText(errs.buf.Bytes())); s != "" {
			return nil, errors.New(s)
		}
		return nil, err
	}
	return out.buf.Bytes(), nil
}

// eventLogs follows a source's channels.
func (o *observer) eventLogs(ctx context.Context, src observeSource, redact bool) {
	if _, err := exec.LookPath("wevtutil"); err != nil {
		slog.WarnContext(ctx, "Logs: this server has no Windows Event Log; it is not collected")
		return
	}
	channels := src.Channels
	if len(channels) == 0 {
		channels = eventChannels
	}
	failed, empty := map[string]string{}, map[string]int{}
	for ctx.Err() == nil {
		for _, ch := range channels {
			n, err := o.eventLog(ctx, ch, src.Mode, src.Kind == signInSource, redact, empty[ch]%eventCheck == eventCheck-1)
			if empty[ch]++; n > 0 {
				empty[ch] = 0
			}
			// A channel that is not there is said once, not every round.
			problem := ""
			if err != nil {
				problem = err.Error()
			}
			if problem != "" && problem != failed[ch] && ctx.Err() == nil {
				slog.ErrorContext(ctx, "Logs: a Windows Event Log channel could not be read", "channel", ch, "error", err)
			}
			failed[ch] = problem
		}
		select {
		case <-ctx.Done():
		case <-time.After(telemetryFlush):
		}
	}
}

// eventLog keeps a channel's events since the last one, and returns how
// many there were. A channel not read before starts from now.
func (o *observer) eventLog(ctx context.Context, channel, mode string, signIns, redact, check bool) (int, error) {
	o.pos.mu.Lock()
	last, known := o.pos.Events[channel]
	o.pos.mu.Unlock()
	set := func(id int64) {
		o.pos.update(func(p *positions) {
			if p.Events == nil {
				p.Events = map[string]int64{}
			}
			p.Events[channel] = id
		})
	}
	if !known || check {
		raw, err := eventTool(ctx, eventArgs(channel, "*", 1, true)...)
		if err != nil {
			return 0, err
		}
		newest, err := parseEvents(raw)
		if err != nil {
			return 0, err
		}
		id := int64(0)
		if len(newest) > 0 {
			id = newest[0].record
		}
		if !known {
			set(id)
			return 0, nil
		}
		if id < last { // cleared: everything in it is new
			last = 0
			set(0)
		}
	}
	total := 0
	for ctx.Err() == nil {
		query := eventQuery(last, mode)
		if signIns {
			query = signInQuery(last)
		}
		raw, err := eventTool(ctx, eventArgs(channel, query, eventBatch, false)...)
		if err != nil {
			return total, err
		}
		events, err := parseEvents(raw)
		for _, e := range events {
			if e.record <= last {
				continue
			}
			last = e.record
			total++
			if signIns {
				if e.signIn == "" {
					continue
				}
				e.entry.Body = e.signIn
			} else if e.signIn != "" {
				e.entry.Body = e.signIn + "\n" + e.entry.Body
			}
			e.entry.Labels["channel"] = channel
			o.keepLog(mode, redact, e.entry, "", e.priority)
		}
		if len(events) > 0 {
			set(last)
		}
		if err != nil || len(events) < eventBatch {
			return total, err
		}
	}
	return total, nil
}

func eventArgs(channel, query string, count int, newest bool) []string {
	return []string{"qe", channel, "/q:" + query, "/f:RenderedXml", "/uni:true", fmt.Sprintf("/c:%d", count), fmt.Sprintf("/rd:%t", newest)}
}

// eventQuery selects the events after a record: all, or critical ones,
// errors, warnings and failed audits.
func eventQuery(last int64, mode string) string {
	q := fmt.Sprintf("EventRecordID>%d", last)
	if mode == "errors" {
		q += fmt.Sprintf(" and (Level=1 or Level=2 or Level=3 or band(Keywords,%d))", int64(auditFailure))
	}
	return "*[System[" + q + "]]"
}

// auditFailure is the keyword of the Security log's failed audits, whose
// level says nothing.
const auditFailure = 0x10000000000000

// event is one event of the log. record numbers it in its channel.
type event struct {
	record   int64
	priority int
	entry    agentprotocol.LogEntry
	// signIn is the event as one line that is the same in every language of
	// Windows, for those about sign-ins and accounts (windowssignins.go).
	signIn string
}

// parseEvents reads wevtutil's rendered XML: Event elements one after
// another, without a root. The events before a broken one are returned too.
func parseEvents(raw []byte) ([]event, error) {
	type named struct {
		Name string `xml:"Name,attr"`
		Text string `xml:",chardata"`
	}
	type xmlEvent struct {
		System struct {
			Provider struct {
				Name string `xml:"Name,attr"`
			}
			EventID     string
			Level       int
			Keywords    string
			TimeCreated struct {
				SystemTime string `xml:"SystemTime,attr"`
			}
			EventRecordID int64
			Computer      string
			Execution     struct {
				ProcessID string `xml:"ProcessID,attr"`
			}
		}
		EventData struct {
			Data []named
		}
		UserData struct {
			LogFileCleared struct{ SubjectUserName, SubjectDomainName string }
		}
		RenderingInfo struct {
			Message string
		}
	}
	dec := xml.NewDecoder(strings.NewReader(eventText(raw)))
	dec.Strict = false
	out := []event{}
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, fmt.Errorf("the event log's answer could not be read: %w", err)
		}
		start, ok := tok.(xml.StartElement)
		if !ok || start.Name.Local != "Event" {
			continue
		}
		var x xmlEvent
		if err := dec.DecodeElement(&x, &start); err != nil {
			return out, fmt.Errorf("the event log's answer could not be read: %w", err)
		}
		s := x.System
		e := event{record: s.EventRecordID, entry: agentprotocol.LogEntry{T: time.Now().UnixNano(), Labels: map[string]string{"source": "eventlog"}, Attrs: map[string]string{}}}
		if t, err := time.Parse(time.RFC3339Nano, s.TimeCreated.SystemTime); err == nil {
			e.entry.T = t.UnixNano()
		}
		if s.Provider.Name != "" {
			e.entry.Labels["provider"] = s.Provider.Name
		}
		for k, v := range map[string]string{"event_id": strings.TrimSpace(s.EventID), "computer": s.Computer, "pid": s.Execution.ProcessID} {
			if v != "" && v != "0" {
				e.entry.Attrs[k] = v
			}
		}
		e.priority = eventPriority(s.Level, s.Keywords)
		e.entry.Body = strings.TrimSpace(strings.ReplaceAll(x.RenderingInfo.Message, "\r\n", "\n"))
		if e.entry.Body == "" {
			// The provider's texts are not installed: its values are what
			// there is.
			parts := []string{}
			for _, d := range x.EventData.Data {
				if v := strings.TrimSpace(d.Text); v != "" {
					if d.Name != "" {
						v = d.Name + "=" + v
					}
					parts = append(parts, v)
				}
			}
			e.entry.Body = strings.TrimSpace("Event " + strings.TrimSpace(s.EventID) + " " + strings.Join(parts, " "))
		}
		data := map[string]string{}
		for _, d := range x.EventData.Data {
			if v := strings.TrimSpace(d.Text); d.Name != "" && v != "" && v != "-" {
				data[d.Name] = v
			}
		}
		if c := x.UserData.LogFileCleared; c.SubjectUserName != "" {
			data["SubjectUserName"], data["SubjectDomainName"] = c.SubjectUserName, c.SubjectDomainName
		}
		e.signIn = signInLine(s.Provider.Name, strings.TrimSpace(s.EventID), data)
		out = append(out, e)
	}
}

// eventPriority is a level as a syslog priority, as the journal has.
func eventPriority(level int, keywords string) int {
	if k, err := strconv.ParseUint(strings.TrimPrefix(keywords, "0x"), 16, 64); err == nil && k&auditFailure != 0 {
		return 4
	}
	switch level {
	case 1:
		return 2
	case 2:
		return 3
	case 3:
		return 4
	case 5:
		return 7
	}
	return 6
}

// eventText is wevtutil's output as text: UTF-16, or what an older one
// writes.
func eventText(b []byte) string {
	if len(b) >= 2 && (b[0] == 0xff && b[1] == 0xfe || b[1] == 0) {
		u := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
		}
		b = []byte(string(utf16.Decode(u)))
	}
	return strings.ToValidUTF8(strings.TrimPrefix(string(b), "\ufeff"), "\uFFFD")
}
