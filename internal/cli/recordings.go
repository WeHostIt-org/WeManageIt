package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// remoteSessions lists Remote Access sessions (docs/REMOTE-ACCESS.md,
// "Sessions"): administrators see all, anyone else their own and those
// they hold Watch access to.
func (c *CLI) remoteSessions(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("sessions", flag.ContinueOnError)
	live := fs.Bool("live", false, "only live sessions")
	asJSON := fs.Bool("json", false, "print JSON")
	if _, err := parse(fs, args); err != nil {
		return err
	}
	path := "/api/remote/sessions"
	if *live {
		path += "?state=live"
	}
	var list []struct {
		ID          string     `json:"id"`
		Name        string     `json:"name"`
		Target      string     `json:"target"`
		Username    string     `json:"username"`
		StartedAt   time.Time  `json:"startedAt"`
		EndedAt     *time.Time `json:"endedAt"`
		EndReason   string     `json:"endReason"`
		Live        bool       `json:"live"`
		Recorded    bool       `json:"recorded"`
		RecordingID string     `json:"recordingId"`
	}
	if err := c.api(ctx, "GET", path, nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, s := range list {
		state := "ended"
		if s.Live {
			state = "live"
		}
		rec := ""
		if s.Recorded {
			rec = "yes"
		}
		rows = append(rows, []string{s.Name, s.Username, state, s.StartedAt.Local().Format("2006-01-02 15:04"), rec, s.RecordingID, s.ID})
	}
	c.table("NAME\tUSER\tSTATE\tSTARTED\tRECORDED\tRECORDING\tID", rows)
	return nil
}

// recordings lists, checks and exports session recordings. Replays and
// exports are audited by Core like any other.
func (c *CLI) recordings(ctx context.Context, args []string) error {
	if len(args) > 0 {
		switch args[0] {
		case "verify":
			return c.verifyRecording(ctx, args[1:])
		case "export":
			return c.exportRecording(ctx, args[1:])
		}
	}
	fs := flag.NewFlagSet("recordings", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	path := "/api/remote/recordings"
	if len(rest) > 0 {
		path += "?q=" + url.QueryEscape(strings.Join(rest, " "))
	}
	var list []struct {
		ID         string    `json:"id"`
		Name       string    `json:"name"`
		Username   string    `json:"username"`
		State      string    `json:"state"`
		Bytes      int64     `json:"bytes"`
		DurationMs int64     `json:"durationMs"`
		LegalHold  bool      `json:"legalHold"`
		CreatedAt  time.Time `json:"createdAt"`
	}
	if err := c.api(ctx, "GET", path, nil, &list); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(list)
	}
	rows := [][]string{}
	for _, r := range list {
		hold := ""
		if r.LegalHold {
			hold = "yes"
		}
		rows = append(rows, []string{r.Name, r.Username, r.State, r.CreatedAt.Local().Format("2006-01-02 15:04"),
			(time.Duration(r.DurationMs) * time.Millisecond).Round(time.Second).String(), fmt.Sprintf("%d KiB", (r.Bytes+1023)/1024), hold, r.ID})
	}
	c.table("NAME\tUSER\tSTATE\tSTARTED\tLENGTH\tSIZE\tHOLD\tID", rows)
	return nil
}

func (c *CLI) verifyRecording(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("recordings verify", flag.ContinueOnError)
	asJSON := fs.Bool("json", false, "print JSON")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi recordings verify <recording> [--json]")
	}
	var in struct {
		OK      bool   `json:"ok"`
		Status  string `json:"status"`
		Chunks  int    `json:"chunks"`
		Problem string `json:"problem"`
		Audited bool   `json:"audited"`
	}
	if err := c.api(ctx, "GET", "/api/remote/recordings/"+url.PathEscape(rest[0])+"/verify", nil, &in); err != nil {
		return err
	}
	if *asJSON {
		return c.printJSON(in)
	}
	switch in.Status {
	case "verified":
		fmt.Fprintf(c.Stdout, "Verified: %d chunks, matching the audit trail\n", in.Chunks)
		return nil
	case "unverified":
		note := in.Problem
		if note == "" {
			note = "the session is still open"
		}
		fmt.Fprintf(c.Stdout, "Not yet verified: %d chunks so far; %s\n", in.Chunks, note)
		return nil
	}
	return fmt.Errorf("recording does not match: %s", in.Problem)
}

// exportRecording saves a recording as asciicast v2. The file holds
// terminal output from a host: open it in a player, not a browser.
func (c *CLI) exportRecording(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("recordings export", flag.ContinueOnError)
	out := fs.String("o", "", "output file (default <recording>.cast)")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usageError("usage: wmi recordings export <recording> [-o FILE]")
	}
	cfg, err := c.target()
	if err != nil {
		return err
	}
	client, err := c.client()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", cfg.URL+"/api/remote/recordings/"+url.PathEscape(rest[0])+"/export", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Key)
	req.Header.Set("User-Agent", "wmi-cli")
	download := *client
	download.Timeout = 0
	res, err := download.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		b, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return &APIError{Status: res.StatusCode, Message: strings.TrimSpace(string(b))}
	}
	name := *out
	if name == "" {
		name = rest[0] + ".cast"
	}
	tmp := name + ".part"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	n, err := io.Copy(f, res.Body)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	// Core checks the recording as it streams and aborts on a problem;
	// a whole export ends with its trailers. Without them it is not kept.
	if err == nil && res.Trailer.Get("X-WMI-Recording-Chunks") == "" {
		err = errors.New("the export ended early; the recording may be damaged, so nothing was saved")
	}
	if err == nil && res.Trailer.Get("X-WMI-Recording-Status") == "mismatch" {
		err = errors.New("the recording does not match its audit trail, so nothing was saved")
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, name); err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "Saved %s (%d bytes, %s chunks, %s)\n", name, n, res.Trailer.Get("X-WMI-Recording-Chunks"), res.Trailer.Get("X-WMI-Recording-Status"))
	return nil
}
