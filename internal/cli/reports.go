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
)

// reports prints or saves a vulnerability report, or sends one to the
// Alerters.
func (c *CLI) reports(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("report", flag.ContinueOnError)
	fs.SetOutput(c.Stderr)
	format := fs.String("format", "md", "md, csv or json")
	out := fs.String("out", "", "save to FILE instead of printing")
	rest, err := parse(fs, args)
	if err != nil {
		return err
	}
	kinds := "summary, vulnerabilities, sboms, backups or remediation"
	if len(rest) == 2 && rest[0] == "send" {
		var sent struct{ Sent string }
		if err = c.api(ctx, "POST", "/api/vulnerabilities/reports/"+url.PathEscape(rest[1])+"/send", nil, &sent); err != nil {
			return err
		}
		fmt.Fprintf(c.Stdout, "Sent %s to the Alerters.\n", sent.Sent)
		return nil
	}
	if len(rest) != 1 {
		return errors.New("usage: wmi report <" + strings.ReplaceAll(kinds, ", ", "|") + "> [--format md|csv|json] [--out FILE] | wmi report send <kind>")
	}
	cfg, err := c.target()
	if err != nil {
		return err
	}
	client, err := c.client()
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "GET", cfg.URL+"/api/vulnerabilities/reports/"+url.PathEscape(rest[0])+"?format="+url.QueryEscape(*format), nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+cfg.Key)
	req.Header.Set("User-Agent", "wmi-cli")
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 256<<20))
	if err != nil {
		return err
	}
	if res.StatusCode != 200 {
		return &APIError{Status: res.StatusCode, Message: strings.TrimSpace(string(body))}
	}
	if *out == "" {
		_, err = c.Stdout.Write(body)
		return err
	}
	if err = os.WriteFile(*out, body, 0o600); err != nil {
		return err
	}
	fmt.Fprintf(c.Stdout, "Saved %s.\n", *out)
	return nil
}
